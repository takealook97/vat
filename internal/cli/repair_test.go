package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/takealook97/vat/internal/repair"
)

// fileState is one file's bytes and modification time.
type fileState struct {
	content string
	mtime   time.Time
}

// snapshot records every file in the workspace outside .git directories, so a
// test can assert that a run wrote nothing at all, not only nothing it meant to.
func snapshot(t *testing.T, root string) map[string]fileState {
	t.Helper()
	files := map[string]fileState{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if entry.IsDir() {
			files[path+string(filepath.Separator)] = fileState{}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[path] = fileState{content: string(content), mtime: info.ModTime()}
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	return files
}

func assertUnchanged(t *testing.T, before, after map[string]fileState) {
	t.Helper()
	for path, state := range after {
		previous, ok := before[path]
		switch {
		case !ok:
			t.Errorf("%s was created", path)
		case previous.content != state.content:
			t.Errorf("%s changed", path)
		case !previous.mtime.Equal(state.mtime):
			t.Errorf("%s was rewritten (mtime %v → %v)", path, previous.mtime, state.mtime)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			t.Errorf("%s was removed", path)
		}
	}
}

// driftedWorkspace has work for every step but requires: a stale .gitignore
// region, harness drift, an expired claim, a terminal record and, following
// from those, stale projections.
func driftedWorkspace(t *testing.T) *workspaceFixture {
	t.Helper()
	h := brainFixture(t, "payments")
	h.mustRun("repair")
	gitignore := readFile(t, h.path(".gitignore"))
	writeFile(t, h.path(".gitignore"), strings.Replace(gitignore, "payments/", "", 1))
	agents := readFile(t, h.path("AGENTS.md"))
	writeFile(t, h.path("AGENTS.md"), strings.Replace(agents, "payments", "paymentz", 1))
	if err := os.Remove(h.path("CLAUDE.md")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	writeFile(t, h.path("brain/decisions/D-0001-old.md"), fmt.Sprintf(
		"---\nid: D-0001\nstatus: active\nclaim_kind: current-state\nobserved_at: %s\n---\n\n# Retrying orders\n",
		testNow.AddDate(0, 0, -400).Format("2006-01-02")))
	writeFile(t, h.path("brain/gaps/G-0001-done.md"), "---\nid: G-0001\nstatus: resolved\n---\n\n# Done\n")
	return h
}

func repairJSON(t *testing.T, h *workspaceFixture, args ...string) (repair.Result, int) {
	t.Helper()
	var result repair.Result
	code := h.runJSON(&result, append([]string{"repair"}, args...)...)
	return result, code
}

func stepByName(result repair.Result, name string) repair.StepResult {
	for _, step := range result.Steps {
		if step.Name == name {
			return step
		}
	}
	return repair.StepResult{}
}

func TestRepairSecondRunChangesNothing(t *testing.T) {
	// Arrange
	h := driftedWorkspace(t)

	// Act
	first, code := repairJSON(t, h)
	if code != ExitOK {
		t.Fatalf("first repair exited %d: %+v", code, first)
	}
	after := snapshot(t, h.root)
	second, code := repairJSON(t, h)

	// Assert
	for _, name := range []string{"brain-expiry", "brain-archive", "gitignore", "harness", "brain-projections"} {
		if len(stepByName(first, name).Changed) == 0 {
			t.Errorf("first run: step %s changed nothing: %+v", name, first.Steps)
		}
	}
	if code != ExitOK {
		t.Errorf("second repair exited %d", code)
	}
	for _, step := range second.Steps {
		if len(step.Changed) > 0 || len(step.Errors) > 0 {
			t.Errorf("second run: step %s changed %v, errors %v", step.Name, step.Changed, step.Errors)
		}
	}
	assertUnchanged(t, after, snapshot(t, h.root))
}

// requiresBlock is a manifest header pinned to the 0.8 line, with the comments
// a team writes around a pin it reviews.
const requiresBlock = "# pinned by the team\nrequires:\n  # admitted minor lines\n  vat: '%s' # reviewed in PR\n"

func pinned(t *testing.T, constraint string) *workspaceFixture {
	t.Helper()
	h := adoptedFixture(t, "payments")
	content := readFile(t, h.path("vat.yaml"))
	writeFile(t, h.path("vat.yaml"), fmt.Sprintf(requiresBlock, constraint)+content)
	return h
}

func TestRepairWidensRequiresUpperBound(t *testing.T) {
	t.Run("widens the line before", func(t *testing.T) {
		// Arrange
		h := pinned(t, ">=0.8.0 <0.9.0")
		before := readFile(t, h.path("vat.yaml"))

		// Act
		code, output := h.runAs("0.9.0", "repair")

		// Assert
		if code != ExitOK {
			t.Fatalf("exit = %d:\n%s", code, output)
		}
		want := strings.Replace(before, "'>=0.8.0 <0.9.0'", "'>=0.8.0 <0.10.0'", 1)
		if got := readFile(t, h.path("vat.yaml")); got != want {
			t.Errorf("vat.yaml =\n%s\nwant\n%s", got, want)
		}
		if code, output := h.runAs("0.9.0", "status"); code != ExitOK {
			t.Errorf("status after repair exited %d:\n%s", code, output)
		}
	})

	t.Run("keep-requires writes nothing", func(t *testing.T) {
		// Arrange
		h := pinned(t, ">=0.8.0 <0.9.0")
		if err := os.Remove(h.path("CLAUDE.md")); err != nil {
			t.Fatalf("remove: %v", err)
		}
		before := snapshot(t, h.root)

		// Act
		code, output := h.runAs("0.9.0", "repair", "--keep-requires")

		// Assert
		if code == ExitOK {
			t.Errorf("exit = 0 for a vat the workspace does not admit:\n%s", output)
		}
		if !strings.Contains(output, "--keep-requires") {
			t.Errorf("the refusal does not say why:\n%s", output)
		}
		assertUnchanged(t, before, snapshot(t, h.root))
	})

	for _, c := range []struct{ name, constraint, version string }{
		{"older minor line", ">=0.7.0 <0.8.0", "0.9.0"},
		{"exact pin", "=0.8.2", "0.9.0"},
		{"dev version", ">=0.8.0 <0.9.0", "dev"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			h := pinned(t, c.constraint)
			before := snapshot(t, h.root)

			// Act
			code, output := h.runAs(c.version, "repair")

			// Assert
			if c.version != "dev" && code == ExitOK {
				t.Errorf("exit = 0 for a range repair may not widen:\n%s", output)
			}
			assertUnchanged(t, before, snapshot(t, h.root))
		})
	}

	t.Run("no requires gains none", func(t *testing.T) {
		// Arrange
		h := adoptedFixture(t, "payments")
		before := readFile(t, h.path("vat.yaml"))

		// Act
		code, output := h.runAs("0.9.0", "repair")

		// Assert
		if code != ExitOK {
			t.Errorf("exit = %d:\n%s", code, output)
		}
		if got := readFile(t, h.path("vat.yaml")); got != before {
			t.Errorf("vat.yaml changed:\n%s", got)
		}
	})
}

func TestTooNewBinaryRefusesEverythingButRepair(t *testing.T) {
	// Arrange
	h := pinned(t, ">=0.8.0 <0.9.0")
	before := snapshot(t, h.root)

	for _, args := range [][]string{
		{"status"}, {"lint"}, {"doctor"}, {"sync"},
		{"brain", "check"}, {"harness", "check"}, {"changeset", "list"},
	} {
		// Act
		code, output := h.runAs("0.9.0", args...)

		// Assert
		if code == ExitOK {
			t.Errorf("vat %s ran on a workspace that does not admit it:\n%s", strings.Join(args, " "), output)
		}
		for _, want := range []string{">=0.8.0 <0.9.0", "0.9.0", "vat repair"} {
			if !strings.Contains(output, want) {
				t.Errorf("vat %s: output is missing %q:\n%s", strings.Join(args, " "), want, output)
			}
		}
	}

	// Act
	code, output := h.runAs("0.9.0", "repair", "--check")

	// Assert
	if code != ExitFindings || !strings.Contains(output, "requires") {
		t.Errorf("repair --check exit = %d, want %d naming the requires step:\n%s", code, ExitFindings, output)
	}
	assertUnchanged(t, before, snapshot(t, h.root))

	// Arrange: a vat too old for the range is refused by repair too.
	old := pinned(t, ">=9.0.0")
	oldBefore := snapshot(t, old.root)

	// Act
	code, output = old.runAs("0.9.0", "repair")

	// Assert
	if code == ExitOK || !strings.Contains(output, "Upgrade vat") {
		t.Errorf("repair under a too-old vat exit = %d:\n%s", code, output)
	}
	assertUnchanged(t, oldBefore, snapshot(t, old.root))
}
