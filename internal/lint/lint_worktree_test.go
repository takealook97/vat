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
	report := run(t, ws)
	var linked, independent bool
	for _, f := range report.Findings {
		if f.Rule == "brain/unreferenced" {
			if f.Subject == "linked" {
				linked = true
			}
			if f.Subject == "independent" {
				independent = true
			}
		}
	}
	if linked || !independent {
		t.Fatalf("linked=%v independent=%v findings=%+v", linked, independent, report.Findings)
	}
}
