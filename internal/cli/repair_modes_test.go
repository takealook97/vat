package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/repair"
	"github.com/takealook97/vat/internal/ui"
)

func TestRepairCheckWritesNothingAndExitsWithFindings(t *testing.T) {
	// Arrange
	h := driftedWorkspace(t)
	if err := os.RemoveAll(h.path(".vat")); err != nil {
		t.Fatalf("remove state: %v", err)
	}
	before := snapshot(t, h.root)

	// Act
	result, code := repairJSON(t, h, "--check")

	// Assert
	if code != ExitFindings {
		t.Errorf("exit = %d, want %d", code, ExitFindings)
	}
	assertUnchanged(t, before, snapshot(t, h.root))
	if _, err := os.Stat(h.path(".vat")); !os.IsNotExist(err) {
		t.Errorf("--check created .vat/: %v", err)
	}
	projections := stepByName(result, "brain-projections").Pending
	if len(projections) != 1 || !strings.Contains(projections[0], "rebuilt after the record changes") {
		t.Errorf("projection step pending = %v", projections)
	}
	for _, name := range []string{"brain-expiry", "brain-archive", "gitignore", "harness"} {
		if len(stepByName(result, name).Pending) == 0 {
			t.Errorf("step %s reports nothing pending", name)
		}
	}
}

func TestRepairJSONHasEmptyArraysNotNull(t *testing.T) {
	// Arrange
	h := adoptedFixture(t, "payments")
	var out, errOut bytes.Buffer
	env := &Env{Printer: ui.NewWith(&out, &errOut, false), Now: testNow, Cwd: h.root, Root: h.root, JSON: true}

	// Act
	code := dispatch(context.Background(), env, Root(), []string{"repair"}, nil)

	// Assert
	if code != ExitOK {
		t.Fatalf("exit = %d: %s", code, errOut.String())
	}
	if strings.Contains(out.String(), "null") {
		t.Errorf("JSON holds a null:\n%s", out.String())
	}
	var result repair.Result
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("decode: %v", err)
	}
	names := make([]string, 0, len(result.Steps))
	for _, step := range result.Steps {
		names = append(names, step.Name)
	}
	want := "requires brain-expiry brain-archive gitignore harness brain-projections"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("steps = %s, want %s", got, want)
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr under --json: %s", errOut.String())
	}
}

func TestRepairAFailedStepDoesNotStopTheOthers(t *testing.T) {
	// Arrange: an archive destination that leads outside the brain is refused.
	h := driftedWorkspace(t)
	if err := os.Symlink(t.TempDir(), h.path("brain/archive/gaps")); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}

	// Act
	result, code := repairJSON(t, h)

	// Assert
	if code == ExitOK {
		t.Error("exit = 0 with a failed step")
	}
	if len(stepByName(result, "brain-archive").Errors) == 0 {
		t.Errorf("archive step reported no error: %+v", result.Steps)
	}
	for _, name := range []string{"gitignore", "harness"} {
		if len(stepByName(result, name).Changed) == 0 {
			t.Errorf("independent step %s did not run", name)
		}
	}
}

func TestRepairWithoutABrainRunsTheOtherSteps(t *testing.T) {
	// Arrange
	h := adoptedFixture(t, "payments")
	if err := os.Remove(h.path("CLAUDE.md")); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Act
	result, code := repairJSON(t, h)

	// Assert
	if code != ExitOK {
		t.Errorf("exit = %d: %+v", code, result)
	}
	if got := stepByName(result, "harness").Changed; len(got) != 1 || got[0] != "CLAUDE.md" {
		t.Errorf("harness changed %v, want CLAUDE.md", got)
	}
}

func TestRepairSkipsTheBrainStepsOnANewerSchema(t *testing.T) {
	// Arrange
	h := driftedWorkspace(t)
	writeFile(t, h.path("brain/.brain"), "schema: 99\n")
	record := readFile(t, h.path("brain/gaps/G-0001-done.md"))

	// Act
	result, code := repairJSON(t, h)

	// Assert
	if code == ExitOK {
		t.Error("exit = 0 with the brain steps skipped")
	}
	if errs := stepByName(result, "brain-expiry").Errors; len(errs) != 1 || !strings.Contains(errs[0], "schema 99") {
		t.Errorf("brain-expiry errors = %v", errs)
	}
	if len(stepByName(result, "brain-projections").Skipped) == 0 {
		t.Error("projection step not marked skipped")
	}
	if readFile(t, h.path("brain/gaps/G-0001-done.md")) != record {
		t.Error("a brain record was touched under a newer schema")
	}
	if len(stepByName(result, "gitignore").Changed) == 0 {
		t.Error("the gitignore step did not run")
	}
}

func TestRepairFindingsMatchLintAndBrainCheck(t *testing.T) {
	// Arrange
	h := driftedWorkspace(t)
	writeFile(t, h.path("brain/decisions/D-0002-unreviewed.md"),
		"---\nid: D-0002\nstatus: active\n---\n\n# No reviewer\n")
	writeFile(t, h.path("brain/.brain"), "schema: 1\npolicy:\n  promotion_gate: manual\n")
	result, _ := repairJSON(t, h, "--check")

	// Act
	want := map[string]int{}
	for _, finding := range h.lint(t).Findings {
		want[finding.Rule]++
	}
	var brainFindings []struct {
		Rule string `json:"rule"`
	}
	h.runJSON(&brainFindings, "brain", "check")
	for _, finding := range brainFindings {
		want[finding.Rule]++
	}

	// Assert
	got := map[string]int{}
	for _, count := range result.Findings {
		got[count.Rule] = count.Count
	}
	if len(got) != len(want) {
		t.Errorf("rules = %v, want %v", got, want)
	}
	for rule, count := range want {
		if got[rule] != count {
			t.Errorf("%s = %d, want %d", rule, got[rule], count)
		}
	}
}

func TestRepairAndLintFixReachTheSameFixedPoint(t *testing.T) {
	// Arrange
	h := driftedWorkspace(t)

	// Act
	h.run("lint", "--fix")
	h.mustRun("repair")
	h.run("lint", "--fix")
	settled := snapshot(t, h.root)
	h.mustRun("repair")
	h.run("lint", "--fix")

	// Assert
	assertUnchanged(t, settled, snapshot(t, h.root))
}

func TestRepairNamesEachChangedRepositoryEvenWhenQuiet(t *testing.T) {
	// Arrange
	h := driftedWorkspace(t)
	writeFile(t, h.path("payments/AGENTS.md"), "# payments\n")
	var out, errOut bytes.Buffer
	env := &Env{Printer: ui.NewWith(&out, &errOut, false).WithQuiet(true), Now: testNow, Cwd: h.root, Root: h.root}

	// Act
	code := dispatch(context.Background(), env, Root(), []string{"repair"}, nil)

	// Assert
	if code != ExitOK {
		t.Fatalf("exit = %d: %s%s", code, out.String(), errOut.String())
	}
	for _, want := range []string{"in .;", "in payments;", "in brain;", "review and commit them"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr is missing %q:\n%s", want, errOut.String())
		}
	}
}
