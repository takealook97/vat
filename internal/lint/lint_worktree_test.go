package lint_test

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrainLinkedWorktreeIsNotUnreferenced(t *testing.T) {
	ws, root := withBrain(t)
	if err := os.WriteFile(filepath.Join(root, ".brain"), []byte("schema: 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", ".brain")
	git(t, root, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "-qm", "brain")
	git(t, root, "worktree", "add", "-qb", "linked", filepath.Join(ws.Root, "linked"))
	git(t, ws.Root, "clone", "-q", root, "independent")
	// The same remote URL on both is the case a URL comparison would get wrong:
	// a clone of the brain's remote is a second brain, not the declared one.
	const remote = "https://example.invalid/acme/knowledge.git"
	git(t, root, "remote", "set-url", "origin", remote)
	git(t, filepath.Join(ws.Root, "independent"), "remote", "set-url", "origin", remote)
	if err := os.MkdirAll(filepath.Join(ws.Root, "plain"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Root, "plain", ".brain"), []byte("schema: 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	report := run(t, ws)
	var linked, independent, plain bool
	for _, f := range report.Findings {
		if f.Rule == "brain/unreferenced" {
			if f.Subject == "linked" {
				linked = true
			}
			if f.Subject == "independent" {
				independent = true
			}
			if f.Subject == "plain" {
				plain = true
			}
		}
	}
	if linked || !independent || !plain {
		t.Fatalf("linked=%v independent=%v plain=%v findings=%+v", linked, independent, plain, report.Findings)
	}
}
