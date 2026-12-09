package clean_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/clean"
	"github.com/takealook97/vat/internal/dockerx"
)

// replacingDocker recreates app_data under another project while the first
// container is being removed, after the batch has begun.
type replacingDocker struct {
	*fakeDocker
}

func (d replacingDocker) Remove(ctx context.Context, kind, id string) error {
	if err := d.fakeDocker.Remove(ctx, kind, id); err != nil {
		return err
	}
	if id != "c1" {
		return nil
	}
	for i, r := range d.resources {
		if r.ID == "app_data" {
			d.resources[i] = dockerx.Resource{Kind: "volume", ID: "app_data", Name: "app_data", Project: "other"}
		}
	}
	return nil
}

func TestTheInventoryIsReadAgainBeforeEachRemoval(t *testing.T) {
	t.Run("a volume replaced during an earlier removal survives", func(t *testing.T) {
		f := newFixture(t)
		d := replacingDocker{newFakeDocker(f.root)}

		report := f.run(clean.Options{Apply: true, Data: true}, d)

		for _, call := range d.calls {
			if call == "rm volume app_data" {
				t.Fatalf("the replaced volume was removed: %v", d.calls)
			}
		}
		got := item(report, "volume", "app/app_data")
		if got.State != clean.StateBlocked || !strings.Contains(got.Reason, "changed since it was inspected") {
			t.Errorf("app_data: %+v", got)
		}
		assertInventoryBeforeEachRemoval(t, d.calls)
	})
	t.Run("an unchanged project is still removed completely", func(t *testing.T) {
		f := newFixture(t)
		d := newFakeDocker(f.root)

		report := f.run(clean.Options{Apply: true, Data: true}, d)

		for _, name := range []string{"app-1", "app_data", "anon1", "app_default", "app-web"} {
			for _, it := range report.Items {
				if strings.HasSuffix(it.Name, "/"+name) && it.State != clean.StateRemoved {
					t.Errorf("%s: %+v", name, it)
				}
			}
		}
		if len(d.removed) != 5 {
			t.Errorf("removed %v, want all five", d.removed)
		}
		assertInventoryBeforeEachRemoval(t, d.calls)
	})
}

func assertInventoryBeforeEachRemoval(t *testing.T, calls []string) {
	t.Helper()
	previous := ""
	for _, call := range calls {
		if strings.HasPrefix(call, "stop ") && previous != "inventory" {
			t.Errorf("%q without an inventory right before it: %v", call, calls)
		}
		if strings.HasPrefix(call, "rm ") && previous != "inventory" && !strings.HasPrefix(previous, "stop ") {
			t.Errorf("%q without an inventory right before it: %v", call, calls)
		}
		previous = call
	}
}

// With extensions.worktreeConfig a linked worktree carries its own settings,
// and one of them can make the repository a partial clone there alone.
func TestAPromisorSetInOneLinkedWorktreeBlocksTheRepositoryBeforeAnyFetch(t *testing.T) {
	f := newFixture(t)
	tree := f.worktree("tree", "", "main")
	git(t, f.root, "config", "extensions.worktreeConfig", "true")
	git(t, tree, "config", "--worktree", "remote.origin.promisor", "true")
	f.publish()
	before := snapshot(t, f.root)

	plan := f.run(clean.Options{}, nil)
	seen := false
	for _, it := range plan.Items {
		if it.Kind != clean.KindWorktree {
			continue
		}
		seen = true
		if it.State != clean.StateBlocked || !strings.Contains(it.Reason, "partial clone") {
			t.Errorf("plan: %+v", it)
		}
	}
	if !seen {
		t.Errorf("the linked worktree is not in the plan: %+v", plan.Items)
	}

	f.run(clean.Options{Apply: true}, nil)

	if _, err := os.Stat(tree); err != nil {
		t.Errorf("the linked worktree was removed: %v", err)
	}
	if after := snapshot(t, f.root); after != before {
		t.Errorf("clean fetched or changed refs:\n%s\n--\n%s", before, after)
	}
}

// A key that is present counts, its value empty or not.
func TestAnEmptyPartialCloneKeyStillCounts(t *testing.T) {
	for _, key := range []string{"extensions.partialclone", "remote.origin.partialclonefilter"} {
		t.Run(key, func(t *testing.T) {
			f := newFixture(t)
			f.topic("done")
			f.land("done")
			git(t, f.root, "config", key, "")
			f.publish()

			plan := f.run(clean.Options{}, nil)
			if got := item(plan, clean.KindBranch, "done"); got.State != clean.StateBlocked ||
				!strings.Contains(got.Reason, "partial clone") {
				t.Errorf("plan: done %+v", got)
			}
			f.run(clean.Options{Apply: true}, nil)
			if !hasRef(f.root, "refs/heads/done") {
				t.Error("the branch was removed")
			}
			if _, err := os.Stat(filepath.Join(f.root, ".git", "FETCH_HEAD")); err == nil {
				t.Error("clean fetched")
			}
		})
	}
}

func TestAStashInABlockedRepositoryIsStillListed(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.root, "README.md"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, f.root, "stash", "push", "--quiet")
	git(t, f.root, "config", "remote.origin.promisor", "true")

	report := f.run(clean.Options{}, nil)

	got := item(report, clean.KindStash, "stash")
	if got.State != clean.StateBlocked || !strings.Contains(got.Reason, "partial clone") {
		t.Errorf("stash: %+v in %+v", got, report.Items)
	}
}

// A file-system monitor is a program git starts on a status read. A plan
// promises to write nothing, so no git command of clean may start one.
func TestThePlanStartsNoFileSystemMonitor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the monitor here is a shell script")
	}
	f := newFixture(t)
	f.worktree("tree", "", "main")
	marker := filepath.Join(f.base, "monitor-ran")
	script := filepath.Join(f.base, "monitor.sh")
	body := "#!/bin/sh\necho written > '" + marker + "'\nprintf 'token\\0'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, f.root, "config", "core.fsmonitor", script)

	f.run(clean.Options{}, nil)

	if _, err := os.Stat(marker); err == nil {
		t.Error("clean started the configured file-system monitor")
	}
}
