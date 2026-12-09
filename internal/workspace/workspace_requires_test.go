package workspace_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/workspace"
)

const requiresManifest = "# comment kept\nversion: 1\nworkspace:\n  name: acme\n" +
	"requires:\n  vat: '>=0.8.0 <0.9.0' # pinned\n"

func openRequiresWorkspace(t *testing.T) (*workspace.Workspace, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, manifest.FileName)
	if err := os.WriteFile(path, []byte(requiresManifest), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	ws, err := workspace.OpenAt(root)
	if err != nil {
		t.Fatalf("OpenAt: %v", err)
	}
	return ws, path
}

func TestSaveRequiresRewritesOnlyTheScalar(t *testing.T) {
	// Arrange
	ws, path := openRequiresWorkspace(t)
	next := manifest.Requires{Vat: ">=0.8.0 <0.10.0"}

	// Act
	err := ws.SaveRequires(next)

	// Assert
	if err != nil {
		t.Fatalf("SaveRequires: %v", err)
	}
	got, _ := os.ReadFile(path)
	if want := strings.Replace(requiresManifest, "<0.9.0", "<0.10.0", 1); string(got) != want {
		t.Errorf("file = %q, want %q", got, want)
	}
	if ws.Manifest.Requires != next {
		t.Errorf("snapshot not refreshed: %v", ws.Manifest.Requires)
	}
}

func TestSaveRequiresRefusesAManifestChangedSinceItWasRead(t *testing.T) {
	// Arrange
	ws, path := openRequiresWorkspace(t)
	changed := requiresManifest + "# edited elsewhere\n"
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatalf("concurrent edit: %v", err)
	}

	// Act
	err := ws.SaveRequires(manifest.Requires{Vat: ">=0.8.0 <0.10.0"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("err = %v, want a refusal naming the change", err)
	}
	if got, _ := os.ReadFile(path); string(got) != changed {
		t.Errorf("the other edit was overwritten: %q", got)
	}
}
