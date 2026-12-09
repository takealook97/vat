package clean_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/takealook97/vat/internal/clean"
)

// GIT_GRAFT_FILE moves the grafts file out of the repository, where the check
// for info/grafts cannot see it, and would let unpublished work look landed.
func TestAnInheritedGraftFileDoesNotMakeWorkLookLanded(t *testing.T) {
	f := newFixture(t)
	mine := f.topic("mine")
	main := git(t, f.root, "rev-parse", "main")
	grafts := filepath.Join(t.TempDir(), "grafts")
	if err := os.WriteFile(grafts, []byte(main+" "+mine+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_GRAFT_FILE", grafts)

	report := f.run(clean.Options{Apply: true}, nil)

	if got := state(report, clean.KindBranch, "mine"); got != clean.StateUnlanded {
		t.Errorf("mine = %s, want unlanded: %+v", got, report)
	}
	if !hasRef(f.root, "refs/heads/mine") {
		t.Error("an unpublished branch was removed through an inherited grafts file")
	}
}
