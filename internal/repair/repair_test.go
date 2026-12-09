package repair_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/repair"
	"github.com/takealook97/vat/internal/workspace"
)

var now = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func newWorkspace(t *testing.T, header string) *workspace.Workspace {
	t.Helper()
	root := t.TempDir()
	body, err := manifest.Marshal(manifest.Default("acme"))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, manifest.FileName), append([]byte(header), body...), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	ws, err := workspace.OpenAt(root)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return ws
}

func step(result repair.Result, name string) repair.StepResult {
	for _, s := range result.Steps {
		if s.Name == name {
			return s
		}
	}
	return repair.StepResult{}
}

func TestCheckPlansWhatApplyWritesAndApplyReachesAFixedPoint(t *testing.T) {
	// Arrange
	ws := newWorkspace(t, "")
	in := repair.Input{Workspace: ws, Now: now, Version: "dev"}

	// Act
	planned, err := repair.Check(context.Background(), in, repair.Options{})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	applied, err := repair.Apply(context.Background(), in, repair.Options{})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	again, err := repair.Apply(context.Background(), in, repair.Options{})
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}

	// Assert
	for _, name := range []string{"gitignore", "harness"} {
		want := step(planned, name).Pending
		got := step(applied, name).Changed
		if len(want) == 0 || len(want) != len(got) {
			t.Errorf("%s planned %v, changed %v", name, want, got)
		}
		if len(step(again, name).Changed) != 0 {
			t.Errorf("%s changed again: %v", name, step(again, name).Changed)
		}
	}
	if _, err := os.Stat(filepath.Join(ws.Root, ".vat")); !os.IsNotExist(err) {
		t.Errorf("a run with nothing to widen created .vat/: %v", err)
	}
}

func TestATooNewVatThatMayNotWidenWritesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		header string
		opts   repair.Options
	}{
		"keep-requires": {"requires:\n  vat: '>=0.8.0 <0.9.0'\n", repair.Options{KeepRequires: true}},
		"older line":    {"requires:\n  vat: '>=0.7.0 <0.8.0'\n", repair.Options{}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			ws := newWorkspace(t, c.header)
			in := repair.Input{Workspace: ws, Now: now, Version: "0.9.0"}

			// Act
			result, err := repair.Apply(context.Background(), in, c.opts)

			// Assert
			if !errors.Is(err, repair.ErrRequiresBlocked) {
				t.Fatalf("err = %v, want ErrRequiresBlocked", err)
			}
			if len(step(result, "requires").Errors) != 1 {
				t.Errorf("requires step errors = %v", step(result, "requires").Errors)
			}
			if _, err := os.Stat(filepath.Join(ws.Root, "AGENTS.md")); !os.IsNotExist(err) {
				t.Error("a blocked run rendered the harness")
			}
		})
	}
}

func TestApplyWidensTheRangeAndCheckOnlyPlansIt(t *testing.T) {
	// Arrange
	ws := newWorkspace(t, "requires:\n  vat: '>=0.8.0 <0.9.0'\n")
	in := repair.Input{Workspace: ws, Now: now, Version: "0.9.0"}

	// Act
	planned, err := repair.Check(context.Background(), in, repair.Options{})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	applied, err := repair.Apply(context.Background(), in, repair.Options{})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	// Assert
	if got := step(planned, "requires").Pending; len(got) != 1 || got[0] != manifest.FileName {
		t.Errorf("planned %v", got)
	}
	if got := step(applied, "requires").Changed; len(got) != 1 {
		t.Errorf("changed %v", got)
	}
	if ws.Manifest.Requires.Vat != ">=0.8.0 <0.10.0" {
		t.Errorf("requires = %q", ws.Manifest.Requires.Vat)
	}
}
