package clean_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/clean"
)

func TestAnIndexThatHidesPathsFromStatusBlocksTheWorktree(t *testing.T) {
	f := newFixture(t)
	assumed := f.worktree("assumed", "", "main")
	git(t, assumed, "update-index", "--assume-unchanged", "README.md")
	if err := os.WriteFile(filepath.Join(assumed, "README.md"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skipped := f.worktree("skipped", "", "main")
	git(t, skipped, "update-index", "--skip-worktree", "CHANGES.md")
	if err := os.WriteFile(filepath.Join(skipped, "CHANGES.md"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sparse := f.worktree("sparse", "", "main")
	git(t, sparse, "update-index", "--skip-worktree", "CHANGES.md")
	if err := os.Remove(filepath.Join(sparse, "CHANGES.md")); err != nil {
		t.Fatal(err)
	}

	report := f.run(clean.Options{Apply: true}, nil)

	for _, name := range []string{"assumed", "skipped"} {
		got := item(report, clean.KindWorktree, "../"+name)
		if got.State != clean.StateBlocked || !strings.Contains(got.Reason, "hides 1 paths") {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if b, err := os.ReadFile(filepath.Join(assumed, "README.md")); err != nil || string(b) != "edited\n" {
		t.Errorf("the hidden edit was lost: %v", err)
	}
	if got := state(report, clean.KindWorktree, "../sparse"); got != clean.StateRemoved {
		t.Errorf("a sparse worktree whose skipped paths are absent = %s", got)
	}
}
