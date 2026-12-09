package clean_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/clean"
	"github.com/takealook97/vat/internal/dockerx"
	"github.com/takealook97/vat/internal/manifest"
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

func TestARefspecThatWritesOutsideTheTrackingRefsStopsTheFetch(t *testing.T) {
	f := newFixture(t)
	unpublished := f.topic("topic")
	git(t, f.root, "config", "--add", "remote.origin.fetch", "+refs/heads/main:refs/heads/topic")

	for _, opts := range []clean.Options{{}, {Apply: true}} {
		report := f.run(opts, nil)
		got := item(report, clean.KindBranch, "topic")
		if got.State == clean.StateRemoved || got.State == clean.StateRemovable {
			t.Errorf("apply=%v: %+v", opts.Apply, got)
		}
		if strings.Contains(strings.Join(report.Coverage, "\n")+got.Reason, "refs/heads/main:") {
			t.Errorf("a reason printed the refspec value: %+v", report)
		}
	}
	if tip := git(t, f.root, "rev-parse", "refs/heads/topic"); tip != unpublished {
		t.Errorf("the fetch moved topic from %s to %s", unpublished, tip)
	}
}

// deleteRemoteMain points the remote's HEAD at fallback and deletes main there.
func (f *fixture) deleteRemoteMain() {
	f.t.Helper()
	git(f.t, f.bare, "update-ref", "refs/heads/fallback", "refs/heads/main")
	git(f.t, f.bare, "symbolic-ref", "HEAD", "refs/heads/fallback")
	git(f.t, f.bare, "update-ref", "-d", "refs/heads/main")
}

func TestALandingTargetGoneFromTheRemoteBlocksTheRepository(t *testing.T) {
	f := newFixture(t)
	f.topic("topic")
	f.land("topic")
	tree := f.worktree("tree", "", "main")
	f.deleteRemoteMain()

	report := f.run(clean.Options{Apply: true}, nil)

	if got := item(report, clean.KindBranch, "topic"); got.State != clean.StateBlocked ||
		!strings.Contains(got.Reason, "origin/main is not on the remote") {
		t.Errorf("topic: %+v", got)
	}
	if got := state(report, clean.KindWorktree, "../tree"); got != clean.StateBlocked {
		t.Errorf("tree = %s", got)
	}
	if !hasRef(f.root, "refs/heads/topic") {
		t.Error("topic was removed against a deleted target")
	}
	if _, err := os.Stat(tree); err != nil {
		t.Errorf("the worktree was removed: %v", err)
	}
}

func TestApplyJudgesAgainstWhatTheRemoteAnswersNotTheCachedRef(t *testing.T) {
	f := newFixture(t)
	f.topic("topic")
	f.land("topic")
	// The remote's main is rewritten to unrelated history, and the clone only
	// fetches another branch, so the cached origin/main still holds topic.
	other := filepath.Join(f.base, "other")
	git(t, f.base, "clone", "--quiet", f.bare, other)
	unrelated := git(t, other, "commit-tree", git(t, other, "rev-parse", "HEAD^{tree}"), "-m", "unrelated")
	git(t, other, "push", "--quiet", "--force", "origin", unrelated+":refs/heads/main", unrelated+":refs/heads/other")
	git(t, f.root, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/other:refs/remotes/origin/other")

	report := f.run(clean.Options{Apply: true}, nil)

	if got := state(report, clean.KindBranch, "topic"); got != clean.StateUnlanded {
		t.Errorf("topic = %s: %+v", got, report)
	}
	if !hasRef(f.root, "refs/heads/topic") {
		t.Error("topic was removed against a stale tracking ref")
	}
}

func TestATargetCommitTheFetchDidNotBringBlocks(t *testing.T) {
	f := newFixture(t)
	f.topic("topic")
	f.land("topic")
	other := filepath.Join(f.base, "other")
	git(t, f.base, "clone", "--quiet", f.bare, other)
	commit(t, other, "news.txt")
	git(t, other, "push", "--quiet", "origin", "main")
	git(t, f.root, "config", "--add", "remote.origin.fetch", "^refs/heads/main")

	report := f.run(clean.Options{Apply: true}, nil)

	if got := item(report, clean.KindBranch, "topic"); got.State != clean.StateBlocked ||
		!strings.Contains(got.Reason, "is not here after the fetch") {
		t.Errorf("topic: %+v", got)
	}
}

func TestASingleBranchCloneAndAPullRequestRefspecStillWork(t *testing.T) {
	f := newFixture(t)
	f.topic("topic")
	f.land("topic")
	git(t, f.root, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/main:refs/remotes/origin/main")
	git(t, f.root, "config", "--add", "remote.origin.fetch", "+refs/pull/*/head:refs/remotes/origin/pr/*")

	report := f.run(clean.Options{Apply: true}, nil)

	if got := state(report, clean.KindBranch, "topic"); got != clean.StateRemoved {
		t.Errorf("topic = %s: %+v", got, report)
	}
}

func TestReplacementObjectsDoNotMakeWorkLookLanded(t *testing.T) {
	f := newFixture(t)
	topic := f.topic("topic")
	head := git(t, f.root, "rev-parse", "main")
	fake := git(t, f.root, "commit-tree", head+"^{tree}", "-p", topic, "-m", "replacement")
	git(t, f.root, "replace", head, fake)

	for _, opts := range []clean.Options{{}, {Apply: true}} {
		if got := state(f.run(opts, nil), clean.KindBranch, "topic"); got != clean.StateUnlanded {
			t.Errorf("apply=%v: topic = %s", opts.Apply, got)
		}
	}
	if !hasRef(f.root, "refs/heads/topic") {
		t.Error("topic was removed through a replaced history")
	}
}

func TestAGraftsFileBlocksTheRepository(t *testing.T) {
	f := newFixture(t)
	f.topic("topic")
	f.land("topic")
	grafts := filepath.Join(f.root, ".git", "info", "grafts")
	if err := os.MkdirAll(filepath.Dir(grafts), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(grafts, []byte(git(t, f.root, "rev-list", "--parents", "-n", "1", "main")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	report := f.run(clean.Options{Apply: true}, nil)

	if got := item(report, clean.KindBranch, "topic"); got.State != clean.StateBlocked || !strings.Contains(got.Reason, "grafts") {
		t.Errorf("topic: %+v", got)
	}
	if !hasRef(f.root, "refs/heads/topic") {
		t.Error("a branch was removed under a grafts file")
	}
}

func TestAWorktreeWhoseHeadMovedAfterThePlanSurvives(t *testing.T) {
	f := newFixture(t)
	unpublished := f.topic("topic")
	tree := f.worktree("tree", "", "main")
	d := &fakeDocker{endpoint: dockerx.Endpoint{Local: true}}
	d.onInventory = func(n int) {
		if n == 1 {
			git(t, tree, "checkout", "--quiet", "--detach", unpublished)
		}
	}

	report := f.run(clean.Options{Apply: true}, d)

	if got := item(report, clean.KindWorktree, "../tree"); got.State != clean.StateBlocked ||
		!strings.Contains(got.Reason, "HEAD changed") {
		t.Errorf("tree: %+v", got)
	}
	if _, err := os.Stat(tree); err != nil {
		t.Errorf("the worktree was removed: %v", err)
	}
}

func TestALockedWorktreeIsStillInspected(t *testing.T) {
	f := newFixture(t)
	dirty := f.worktree("dirty", "", "main")
	commit(t, dirty, "mine.txt")
	if err := os.WriteFile(filepath.Join(dirty, "draft.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, f.root, "worktree", "lock", dirty)
	unlanded := f.worktree("unlanded", "", "main")
	commit(t, unlanded, "only-here.txt")
	git(t, f.root, "worktree", "lock", unlanded)

	report := f.run(clean.Options{Apply: true}, nil)

	for _, name := range []string{"../dirty", "../unlanded"} {
		if got := state(report, clean.KindWorktree, name); got != clean.StateUnlanded {
			t.Errorf("%s = %s", name, got)
		}
	}
	if report.Clean() {
		t.Error("unfinished work in a locked worktree left the report clean")
	}

	git(t, f.root, "worktree", "unlock", dirty)
	git(t, f.root, "worktree", "remove", "--force", dirty)
	git(t, f.root, "worktree", "unlock", unlanded)
	git(t, f.root, "worktree", "remove", "--force", unlanded)
	finished := f.worktree("finished", "", "main")
	git(t, f.root, "worktree", "lock", finished)
	report = f.run(clean.Options{Apply: true}, nil)
	if got := item(report, clean.KindWorktree, "../finished"); got.State != clean.StateRetained || got.Reason != "it is locked" {
		t.Errorf("finished: %+v", got)
	}
	if !report.Clean() {
		t.Errorf("a locked finished worktree failed the run: %+v", report)
	}
}

func TestARepositoryUnderAnIgnoredPathIsNeverDeleted(t *testing.T) {
	f := newFixture(t)
	tree := f.worktree("tree", "", "main")
	nested := filepath.Join(tree, "cache.db", "deep", "subrepo")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, nested, "init", "--quiet")
	commit(t, nested, "only-local.txt")
	plain := f.worktree("plain", "", "main")
	if err := os.WriteFile(filepath.Join(plain, "data.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	report := f.run(clean.Options{Apply: true, Data: true}, nil)

	if got := item(report, clean.KindWorktree, "../tree"); got.State != clean.StateHeld ||
		!strings.Contains(got.Reason, "another repository") {
		t.Errorf("tree: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(nested, ".git")); err != nil {
		t.Errorf("the nested repository was deleted: %v", err)
	}
	if got := state(report, clean.KindWorktree, "../plain"); got != clean.StateRemoved {
		t.Errorf("plain ignored content without a repository = %s", got)
	}
}

func TestProtectedNamesIgnoreCaseAndCoverEveryReleaseDepth(t *testing.T) {
	f := newFixture(t)
	names := []string{"Main", "RELEASE/1.0", "release/2026/q1"}
	packBranches(t, f.root, git(t, f.root, "rev-parse", "main~1"), names...)

	for _, opts := range []clean.Options{{}, {Apply: true}} {
		report := f.run(opts, nil)
		for _, name := range names {
			if got := item(report, clean.KindBranch, name); got.State != clean.StateRetained || got.Reason != "it is protected" {
				t.Errorf("apply=%v: %s = %+v", opts.Apply, name, got)
			}
		}
	}
	for _, name := range names {
		if !hasRef(f.root, "refs/heads/"+name) {
			t.Errorf("%s was removed", name)
		}
	}
}

func TestRepositoriesSharingAGitDirectoryKeepEveryProtectedBranch(t *testing.T) {
	f := newFixture(t)
	landedAt := git(t, f.root, "rev-parse", "main~1")
	git(t, f.root, "push", "--quiet", "origin", landedAt+":refs/heads/integration")
	git(t, f.root, "branch", "integration", landedAt)
	git(t, f.root, "worktree", "add", "--quiet", "--detach", filepath.Join(f.root, "api"), landedAt)
	f.ws.Manifest.Repos = []manifest.Repo{
		{Name: "api", Origin: "https://example.invalid/api.git", Role: manifest.RoleProduct, DefaultBranch: "integration"},
	}
	// Landed on main but not on integration: the sharers disagree.
	git(t, f.root, "branch", "only-main", "main")
	git(t, f.root, "branch", "-f", "only-main", "main")

	report := f.run(clean.Options{Apply: true}, nil)

	if got := item(report, clean.KindBranch, "integration"); got.State != clean.StateRetained {
		t.Errorf("integration: %+v", got)
	}
	if !hasRef(f.root, "refs/heads/integration") {
		t.Error("a protected branch of a sharing repository was removed")
	}
	if got := state(report, clean.KindBranch, "only-main"); got != clean.StateUnlanded {
		t.Errorf("only-main = %s: %+v", got, report)
	}
}

// packBranches writes branches straight into packed-refs, so names that differ
// from existing ones only by case exist on a case-insensitive file system too.
func packBranches(t *testing.T, dir, oid string, names ...string) {
	t.Helper()
	git(t, dir, "pack-refs", "--all")
	path := filepath.Join(dir, ".git", "packed-refs")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var header string
	var lines []string
	for _, line := range strings.Split(strings.TrimRight(string(content), "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			header = line
			continue
		}
		lines = append(lines, line)
	}
	for _, name := range names {
		lines = append(lines, oid+" refs/heads/"+name)
	}
	sort.Slice(lines, func(a, b int) bool { return strings.Fields(lines[a])[1] < strings.Fields(lines[b])[1] })
	out := header + "\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyVolumesThatSayWhoseTheyAreAreRemoved(t *testing.T) {
	f := newFixture(t)
	d := newFakeDocker(f.root)
	d.resources = append(d.resources, dockerx.Resource{Kind: "volume", ID: "user-mistake-db", Name: "user-mistake-db", UsedBy: []string{"c1"}})
	d.resources[0].Volumes = append(d.resources[0].Volumes, "user-mistake-db")

	report := f.run(clean.Options{Apply: true, Data: true}, d)

	if got := item(report, "volume", "app/user-mistake-db"); got.State != clean.StateRetained ||
		!strings.Contains(got.Reason, "cannot tell whose") {
		t.Errorf("unlabeled named volume: %+v", got)
	}
	for _, call := range d.calls {
		if call == "rm volume user-mistake-db" {
			t.Error("an unlabeled named volume was removed")
		}
	}
	for _, id := range []string{"app_data", "anon1"} {
		found := false
		for _, removed := range d.removed {
			found = found || removed == id
		}
		if !found {
			t.Errorf("%s was not removed with --data: %v", id, d.removed)
		}
	}

	held := newFakeDocker(f.root)
	report = f.run(clean.Options{Apply: true}, held)
	for _, name := range []string{"app/app_data", "app/anon1"} {
		if got := state(report, "volume", name); got != clean.StateHeld {
			t.Errorf("%s without --data = %s", name, got)
		}
	}
}

func TestAProjectThatLeftTheWorkspaceBeforeRemovalIsBlocked(t *testing.T) {
	f := newFixture(t)
	d := newFakeDocker(f.root)
	later := append([]dockerx.Resource{}, d.resources...)
	later = append(later, dockerx.Resource{Kind: "container", ID: "outside-ct", Project: "app",
		WorkingDir: filepath.Join(f.base, "elsewhere")})
	d.later = later

	report := f.run(clean.Options{Apply: true, Data: true}, d)

	for _, call := range d.calls {
		if strings.HasPrefix(call, "stop ") || strings.HasPrefix(call, "rm ") {
			t.Errorf("a removal ran for a project no longer in scope: %q", call)
		}
	}
	if got := item(report, "container", "app/app-1"); got.State != clean.StateBlocked {
		t.Errorf("app-1: %+v", got)
	}
}
