package clean_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/clean"
	"github.com/takealook97/vat/internal/dockerx"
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

// objectFiles lists every file under the repository's object directory.
func objectFiles(t *testing.T, dir string) string {
	t.Helper()
	var files []string
	root := filepath.Join(dir, ".git", "objects")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return strings.Join(files, "\n")
}

// promisor makes the fixture a partial clone of a remote that serves any
// object it is asked for, the way a lazy fetch asks.
func (f *fixture) promisor() {
	f.t.Helper()
	git(f.t, f.bare, "config", "uploadpack.allowFilter", "true")
	git(f.t, f.bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	git(f.t, f.root, "config", "remote.origin.promisor", "true")
	git(f.t, f.root, "config", "remote.origin.partialclonefilter", "blob:none")
}

// publish pushes a new main from a second clone, so the fixture's own
// tracking ref does not move.
func (f *fixture) publish() string {
	f.t.Helper()
	other := filepath.Join(f.base, "other")
	git(f.t, f.base, "clone", "--quiet", f.bare, other)
	tip := commit(f.t, other, "news.txt")
	git(f.t, other, "push", "--quiet", "origin", "main")
	return tip
}

func TestThePlanInAPartialCloneFetchesNothingAndBlocks(t *testing.T) {
	f := newFixture(t)
	f.topic("done")
	f.land("done")
	tip := f.publish()
	git(t, f.root, "fetch", "--quiet", "origin")
	loose := filepath.Join(f.root, ".git", "objects", tip[:2], tip[2:])
	if err := os.Remove(loose); err != nil {
		t.Fatalf("the published tip is not a loose object: %v", err)
	}
	f.promisor()
	refs, objects := snapshot(t, f.root), objectFiles(t, f.root)

	report := f.run(clean.Options{}, nil)

	if got := item(report, clean.KindBranch, "done"); got.State != clean.StateBlocked ||
		!strings.Contains(got.Reason, "partial clone") {
		t.Errorf("done: %+v", got)
	}
	if after := snapshot(t, f.root); after != refs {
		t.Errorf("the plan changed refs:\n%s\n--\n%s", refs, after)
	}
	if after := objectFiles(t, f.root); after != objects {
		t.Errorf("the plan wrote objects:\n%s\n--\n%s", objects, after)
	}
}

func TestApplyInAPartialCloneBlocksBeforeAnyFetch(t *testing.T) {
	f := newFixture(t)
	f.topic("topic")
	f.land("topic")
	f.publish()
	git(t, f.root, "config", "--add", "remote.origin.fetch", "^refs/heads/main")
	f.promisor()

	report := f.run(clean.Options{Apply: true}, nil)

	if got := item(report, clean.KindBranch, "topic"); got.State != clean.StateBlocked ||
		!strings.Contains(got.Reason, "partial clone") {
		t.Errorf("topic: %+v", got)
	}
	if !hasRef(f.root, "refs/heads/topic") {
		t.Error("a branch was removed on the word of a lookup that could fetch")
	}
}

// On a case-insensitive file system git finds `.GIT` when it looks for
// `.git`, so that marker holds a repository as surely as the lower-case one.
func TestANestedRepositoryMarkerInAnotherCaseIsStillARepository(t *testing.T) {
	f := newFixture(t)
	tree := f.worktree("tree", "", "main")
	nested := filepath.Join(tree, "data.db", "project")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, nested, "init", "--quiet")
	commit(t, nested, "only-here.txt")
	if err := os.Rename(filepath.Join(nested, ".git"), filepath.Join(nested, ".GIT")); err != nil {
		t.Fatal(err)
	}

	report := f.run(clean.Options{Apply: true, Data: true}, nil)

	if got := item(report, clean.KindWorktree, "../tree"); got.State != clean.StateHeld ||
		!strings.Contains(got.Reason, "another repository") {
		t.Errorf("tree: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(nested, ".GIT")); err != nil {
		t.Errorf("the nested repository was deleted: %v", err)
	}
}

// A volume is keyed by its name, so the fresh inventory can hold a different
// volume under the key the plan judged. Ownership is judged again on it.
func TestAVolumeThatChangedSinceItWasInspectedIsNotRemoved(t *testing.T) {
	cases := []struct {
		name    string
		project string
		removed bool
	}{
		{"recreated without the label", "", false},
		{"recreated by another project", "other", false},
		{"unchanged", "app", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			d := newFakeDocker(f.root)
			d.resources = append(d.resources, dockerx.Resource{Kind: "volume", ID: "spare", Name: "spare", Project: "app"})
			later := append([]dockerx.Resource{}, d.resources[:len(d.resources)-1]...)
			later = append(later, dockerx.Resource{Kind: "volume", ID: "spare", Name: "spare", Project: tc.project})
			d.later = later

			report := f.run(clean.Options{Apply: true, Data: true}, d)

			removed := false
			for _, call := range d.calls {
				removed = removed || call == "rm volume spare"
			}
			if removed != tc.removed {
				t.Errorf("spare removed = %v, want %v: %v", removed, tc.removed, d.calls)
			}
			got := item(report, "volume", "app/spare")
			if !tc.removed && (got.State != clean.StateBlocked || !strings.Contains(got.Reason, "changed since it was inspected")) {
				t.Errorf("spare: %+v", got)
			}
		})
	}
}
