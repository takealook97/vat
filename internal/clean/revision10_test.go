package clean_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/clean"
	"github.com/takealook97/vat/internal/dockerx"
)

// An anonymous volume is placed through the containers that use it. Once
// this run removed the last of them, the engine lists it with no user at
// all, and that is the state the run expects, not a change.
func TestAnAnonymousVolumeIsRemovedOnceThisRunRemovedItsLastUser(t *testing.T) {
	t.Run("unchanged, it is removed", func(t *testing.T) {
		f := newFixture(t)
		d := newFakeDocker(f.root)

		report := f.run(clean.Options{Apply: true, Data: true}, d)

		if got := item(report, "volume", "app/anon1"); got.State != clean.StateRemoved {
			t.Errorf("anon1: %+v; calls %v", got, d.calls)
		}
	})
	t.Run("a new user blocks it", func(t *testing.T) {
		f := newFixture(t)
		d := newFakeDocker(f.root)
		d.onInventory = func(n int) {
			if n < 3 {
				return
			}
			for i, r := range d.resources {
				if r.ID == "anon1" {
					d.resources[i].UsedBy = []string{"newcomer"}
				}
			}
		}

		report := f.run(clean.Options{Apply: true, Data: true}, d)

		for _, call := range d.calls {
			if call == "rm volume anon1" {
				t.Fatalf("a volume with a new user was removed: %v", d.calls)
			}
		}
		if got := item(report, "volume", "app/anon1"); got.State != clean.StateBlocked {
			t.Errorf("anon1: %+v", got)
		}
	})
}

// Once one container of a project is blocked, nothing else of that project
// is removed: the absence of its containers no longer says the run removed
// them.
func TestAProjectStopsOnceOneOfItsContainersIsBlocked(t *testing.T) {
	f := newFixture(t)
	d := newFakeDocker(f.root)
	d.resources = append(d.resources,
		dockerx.Resource{Kind: "container", ID: "c2", Name: "app-2", Project: "app", WorkingDir: f.root},
		dockerx.Resource{Kind: "container", ID: "o1", Name: "other-1", Project: "other", WorkingDir: f.root},
		dockerx.Resource{Kind: "network", ID: "on1", Name: "other_default", Project: "other", UsedBy: []string{"o1"}},
	)
	d.onInventory = func(n int) {
		switch n {
		case 3:
			// c2 is replaced by a container of the same project outside.
			for i, r := range d.resources {
				if r.ID == "c2" {
					d.resources[i] = dockerx.Resource{Kind: "container", ID: "c3", Name: "outside-app",
						Project: "app", WorkingDir: f.base + "/outside"}
				}
			}
		case 4:
			// And then it disappears, leaving the project with no container.
			kept := d.resources[:0:0]
			for _, r := range d.resources {
				if r.ID != "c3" {
					kept = append(kept, r)
				}
			}
			d.resources = kept
		}
	}

	report := f.run(clean.Options{Apply: true, Data: true}, d)

	for _, call := range d.calls {
		for _, id := range []string{"n1", "i1", "app_data", "anon1"} {
			if strings.HasPrefix(call, "rm ") && strings.HasSuffix(call, " "+id) {
				t.Errorf("%q ran after the project was blocked: %v", call, d.calls)
			}
		}
	}
	for _, name := range []string{"network/app/app_default", "image/app/app-web", "volume/app/app_data", "volume/app/anon1"} {
		kind, label, _ := strings.Cut(name, "/")
		got := item(report, kind, label)
		if got.State != clean.StateBlocked || !strings.Contains(got.Reason, "could not be removed completely") {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for _, name := range []string{"container/other/other-1", "network/other/other_default"} {
		kind, label, _ := strings.Cut(name, "/")
		if got := item(report, kind, label); got.State != clean.StateRemoved {
			t.Errorf("%s in the other project: %+v", name, got)
		}
	}
}

// A linked worktree moved by hand leaves its registration pointing nowhere,
// but its configuration file stays in the common directory and the moved
// checkout still follows it.
func TestAWorktreeConfigurationFileOfAMovedWorktreeBlocksTheRepository(t *testing.T) {
	f := newFixture(t)
	f.topic("done")
	f.land("done")
	tree := f.worktree("tree", "", "main")
	git(t, f.root, "config", "extensions.worktreeConfig", "true")
	git(t, tree, "config", "--worktree", "remote.origin.promisor", "true")
	if err := os.Rename(tree, tree+"-moved"); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, f.root)

	report := f.run(clean.Options{Apply: true}, nil)

	if !hasRef(f.root, "refs/heads/done") {
		t.Fatal("a landed branch was removed in a repository a worktree configuration makes partial")
	}
	if got := item(report, clean.KindBranch, "done"); got.State != clean.StateBlocked {
		t.Errorf("done: %+v", got)
	}
	if after := snapshot(t, f.root); after != before {
		t.Errorf("apply fetched or removed something:\n%s\n---\n%s", before, after)
	}
}

// A common directory whose name holds glob metacharacters must still have its
// worktree configuration read.
func TestAWorktreeConfigurationIsReadUnderARootNamedWithBrackets(t *testing.T) {
	f := newFixture(t)
	bracketed := filepath.Join(f.base, "work[1]space")
	if err := os.Rename(f.root, bracketed); err != nil {
		t.Fatal(err)
	}
	f.root = bracketed
	f.ws.Root = bracketed
	f.topic("done")
	f.land("done")
	tree := f.worktree("tree", "", "main")
	git(t, f.root, "config", "extensions.worktreeConfig", "true")
	git(t, tree, "config", "--worktree", "remote.origin.promisor", "true")
	if err := os.Rename(tree, tree+"-moved"); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, f.root)

	plan := f.run(clean.Options{}, nil)
	if got := item(plan, clean.KindBranch, "done"); got.State != clean.StateBlocked {
		t.Errorf("plan: done: %+v", got)
	}
	report := f.run(clean.Options{Apply: true}, nil)

	if !hasRef(f.root, "refs/heads/done") {
		t.Fatal("a landed branch was removed in a repository its worktree configuration makes partial")
	}
	if got := item(report, clean.KindBranch, "done"); got.State != clean.StateBlocked {
		t.Errorf("done: %+v", got)
	}
	if after := snapshot(t, f.root); after != before {
		t.Errorf("apply fetched or removed something:\n%s\n---\n%s", before, after)
	}
}

// git config --file does not follow includes by itself, so a key a worktree
// configuration reaches through include.path would otherwise go unseen.
func TestAWorktreeConfigurationIncludingAPromisorBlocksTheRepository(t *testing.T) {
	f := newFixture(t)
	f.topic("done")
	f.land("done")
	tree := f.worktree("tree", "", "main")
	included := filepath.Join(f.base, "promisor.conf")
	git(t, f.root, "config", "--file", included, "remote.origin.promisor", "true")
	git(t, f.root, "config", "extensions.worktreeConfig", "true")
	git(t, tree, "config", "--worktree", "include.path", included)
	if err := os.Rename(tree, tree+"-moved"); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, f.root)

	plan := f.run(clean.Options{}, nil)
	if got := item(plan, clean.KindBranch, "done"); got.State != clean.StateBlocked {
		t.Errorf("plan: done: %+v", got)
	}
	report := f.run(clean.Options{Apply: true}, nil)

	if !hasRef(f.root, "refs/heads/done") {
		t.Fatal("a landed branch was removed in a repository its worktree configuration makes partial")
	}
	if got := item(report, clean.KindBranch, "done"); got.State != clean.StateBlocked {
		t.Errorf("done: %+v", got)
	}
	if after := snapshot(t, f.root); after != before {
		t.Errorf("apply fetched or removed something:\n%s\n---\n%s", before, after)
	}
}

// Only the ref named refs/stash is a stash.
func TestARefBelowTheStashIsNotAStash(t *testing.T) {
	f := newFixture(t)
	git(t, f.root, "update-ref", "refs/stash/backup", "HEAD")
	git(t, f.root, "config", "remote.origin.promisor", "true")

	report := f.run(clean.Options{}, nil)

	if got := item(report, clean.KindStash, "stash"); got.State != "" {
		t.Errorf("a ref below refs/stash reported as a stash: %+v", got)
	}
}
