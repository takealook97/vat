package lint

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/brain"
	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/workspace"
)

func TestSourceRefAcceptsTheWorkspaceRootName(t *testing.T) {
	root := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(root, "init", "-q")
	git(root, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "initial")
	revision := git(root, "rev-parse", "HEAD")
	ws := &workspace.Workspace{Root: root, Manifest: manifest.Default("rootname")}
	check := func(owner, rev string) []Finding {
		return checkSourceRevisions(context.Background(), ws, &brain.Store{Records: []brain.Record{{Metadata: brain.Metadata{ID: "G-0001", Status: brain.StatusActive, ClaimKind: brain.ClaimCurrentState, SourceRef: owner + "@" + rev}, Kind: brain.KindGap}}})
	}
	has := func(findings []Finding, rule string) bool {
		for _, f := range findings {
			if f.Rule == rule {
				return true
			}
		}
		return false
	}
	if f := check("rootname", revision); has(f, "brain/source-repo-unknown") || has(f, RuleSourceRevisionDrift) {
		t.Fatalf("root revision: %+v", f)
	}
	if f := check("rootname", "abcdef0123456789"); !has(f, RuleSourceRevisionDrift) {
		t.Fatalf("missing revision: %+v", f)
	}
	if f := check("unknown", revision); !has(f, "brain/source-repo-unknown") {
		t.Fatalf("unknown owner: %+v", f)
	}
	repo := manifest.Repo{Name: "rootname", Path: "child"}
	ws.Manifest = manifest.WithRepo(ws.Manifest, repo)
	child := filepath.Join(root, repo.Dir())
	if err := os.MkdirAll(child, 0755); err != nil {
		t.Fatal(err)
	}
	git(child, "init", "-q")
	if f := check("rootname", revision); !has(f, RuleSourceRevisionDrift) {
		t.Fatalf("repository must win: %+v", f)
	}
}

func TestExternalRecordNamingTheWorkspaceStaysFreeOfFindings(t *testing.T) {
	root := t.TempDir()
	ws := &workspace.Workspace{Root: root, Manifest: manifest.Default("rootname")}
	check := func(name string) []Finding {
		record := brain.Record{Metadata: brain.Metadata{ID: "G-0001", Status: brain.StatusActive, ClaimKind: brain.ClaimCurrentState,
			SourceRef: name + "@abcdef0123456789", SourceExternal: true}, Kind: brain.KindGap}
		return checkSourceRevisions(context.Background(), ws, &brain.Store{Records: []brain.Record{record}})
	}
	if findings := check("rootname"); len(findings) != 0 {
		t.Fatalf("an external record naming the workspace was reported, as it was not in v0.8.2: %+v", findings)
	}
	ws.Manifest = manifest.WithRepo(ws.Manifest, manifest.Repo{Name: "governed", Path: "governed"})
	findings := check("governed")
	if len(findings) != 1 || findings[0].Rule != "brain/source-external-governed" || findings[0].Severity != SeverityError {
		t.Fatalf("a governed repository cited as external: %+v", findings)
	}
}
