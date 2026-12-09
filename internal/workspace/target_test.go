package workspace_test

import (
	"path/filepath"
	"testing"

	"github.com/takealook97/vat/internal/changeset"
	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/workspace"
)

func TestLandingTargetResolvesTheRootAndEachRepository(t *testing.T) {
	root := t.TempDir()
	m := manifest.Default("acme")
	m.Workspace.DefaultBranch = "trunk"
	m.Repos = []manifest.Repo{
		{Name: "api", Origin: "https://example.invalid/api.git", Role: manifest.RoleProduct, DefaultBranch: "develop"},
		{Name: "web", Origin: "https://example.invalid/web.git", Role: manifest.RoleProduct},
	}
	ws := &workspace.Workspace{Root: root, Manifest: m}

	cases := []struct {
		name, dir, branch string
	}{
		{changeset.WorkspaceParticipant, root, "trunk"},
		{"api", filepath.Join(root, "api"), "develop"},
		{"web", filepath.Join(root, "web"), "trunk"},
	}
	for _, c := range cases {
		got, ok := ws.LandingTarget(c.name)
		if !ok {
			t.Fatalf("LandingTarget(%q) did not resolve", c.name)
		}
		if got.Dir != c.dir || got.Branch != c.branch {
			t.Errorf("LandingTarget(%q) = %+v, want dir %s branch %s", c.name, got, c.dir, c.branch)
		}
	}
	if _, ok := ws.LandingTarget("missing"); ok {
		t.Error("an unknown name resolved")
	}
}
