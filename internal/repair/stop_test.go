package repair

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/workspace"
)

// editsFirst changes the manifest on disk after the preflight and before the
// requires step writes, which SaveRequires refuses as a concurrent edit.
type editsFirst struct{ requiresStep }

func (s editsFirst) Apply(ctx context.Context, in Input) ([]string, error) {
	path := in.Workspace.ManifestPath()
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, append(content, "# edited meanwhile\n"...), 0o644); err != nil {
		return nil, err
	}
	return s.requiresStep.Apply(ctx, in)
}

func TestAFailedWideningStopsEveryLaterStep(t *testing.T) {
	root := t.TempDir()
	body, err := manifest.Marshal(manifest.Default("acme"))
	if err != nil {
		t.Fatal(err)
	}
	header := []byte("requires:\n  vat: '>=0.8.0 <0.9.0'\n")
	if err := os.WriteFile(filepath.Join(root, manifest.FileName), append(header, body...), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.OpenAt(root)
	if err != nil {
		t.Fatal(err)
	}
	in := Input{Workspace: ws, Now: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC), Version: "0.9.0"}
	steps := Steps(Options{})
	steps[0] = editsFirst{}

	result, err := runSteps(context.Background(), in, Options{}, steps, true)

	if !errors.Is(err, ErrRequiresBlocked) {
		t.Fatalf("err = %v, want ErrRequiresBlocked", err)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Error("a later step rendered the harness after the widening failed")
	}
	if len(result.Steps) != len(steps) {
		t.Fatalf("steps reported %d, want %d", len(result.Steps), len(steps))
	}
	for _, outcome := range result.Steps[1:] {
		if len(outcome.Changed) > 0 || len(outcome.Skipped) != 1 {
			t.Errorf("%s: changed %v, skipped %v", outcome.Name, outcome.Changed, outcome.Skipped)
		}
	}
}
