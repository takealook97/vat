package repair_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/takealook97/vat/internal/brain"
	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/repair"
	"github.com/takealook97/vat/internal/workspace"
)

// brainWorkspace has a brain holding an expired claim and a finished record.
func brainWorkspace(t *testing.T) *workspace.Workspace {
	t.Helper()
	root := t.TempDir()
	m := manifest.WithRepo(manifest.Default("acme"), manifest.Repo{
		Name: "brain", Origin: "https://example.invalid/acme/brain.git", Role: manifest.RoleBrain,
	})
	if err := manifest.Save(filepath.Join(root, manifest.FileName), m); err != nil {
		t.Fatalf("save: %v", err)
	}
	brainRoot := filepath.Join(root, "brain")
	if _, err := brain.Init(brainRoot, now); err != nil {
		t.Fatalf("init brain: %v", err)
	}
	write := func(rel, content string) {
		path := filepath.Join(brainRoot, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("decisions/D-0001-old.md", "---\nid: D-0001\nstatus: active\nclaim_kind: current-state\nobserved_at: 2024-01-01\n---\n\n# Old\n")
	write("gaps/G-0001-done.md", "---\nid: G-0001\nstatus: resolved\n---\n\n# Done\n")
	ws, err := workspace.OpenAt(root)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return ws
}

func TestTheBrainStepsTransitionThenRebuild(t *testing.T) {
	// Arrange
	ws := brainWorkspace(t)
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
	if got := step(planned, "brain-expiry").Pending; len(got) != 1 || got[0] != "brain/decisions/D-0001-old.md" {
		t.Errorf("expiry planned %v", got)
	}
	if got := step(applied, "brain-archive").Changed; len(got) != 2 {
		t.Errorf("archive changed %v, want the source and the destination", got)
	}
	if len(step(applied, "brain-projections").Changed) == 0 {
		t.Error("projections were not rebuilt")
	}
	for _, s := range again.Steps {
		if len(s.Changed) != 0 || len(s.Errors) != 0 {
			t.Errorf("second run: %s changed %v errors %v", s.Name, s.Changed, s.Errors)
		}
	}
}

func TestANewerBrainSchemaSkipsEveryBrainStep(t *testing.T) {
	// Arrange
	ws := brainWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws.Root, "brain", brain.MarkerFile), []byte("schema: 99\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := repair.Input{Workspace: ws, Now: now, Version: "dev"}

	// Act
	result, err := repair.Apply(context.Background(), in, repair.Options{})

	// Assert
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(step(result, "brain-expiry").Errors) != 1 {
		t.Errorf("expiry errors = %v", step(result, "brain-expiry").Errors)
	}
	for _, name := range []string{"brain-archive", "brain-projections"} {
		if len(step(result, name).Skipped) != 1 || len(step(result, name).Changed) != 0 {
			t.Errorf("%s = %+v", name, step(result, name))
		}
	}
	if _, err := os.Stat(filepath.Join(ws.Root, "brain", "gaps", "G-0001-done.md")); err != nil {
		t.Errorf("a record moved under a newer schema: %v", err)
	}
}
