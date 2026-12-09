package gitx_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/gitx"
)

// clonedPair returns a clone with a bare remote named origin, both holding main.
func clonedPair(t *testing.T) (clone, bare string) {
	t.Helper()
	seed := newRepo(t)
	bare = filepath.Join(t.TempDir(), "remote.git")
	run(t, seed, "clone", "--quiet", "--bare", seed, bare)
	clone = filepath.Join(t.TempDir(), "clone")
	run(t, filepath.Dir(clone), "clone", "--quiet", bare, clone)
	return clone, bare
}

func commitFile(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "--quiet", "-m", name)
	return strings.TrimSpace(run(t, dir, "rev-parse", "HEAD"))
}

func TestWorktreesReadsEveryStateAndAWhitespacePath(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	parent := t.TempDir()
	// Windows refuses a newline in a file name; a space is still tested there.
	spacedName := "with space\nand newline"
	if runtime.GOOS == "windows" {
		spacedName = "with space"
	}
	spaced := filepath.Join(parent, spacedName)
	run(t, repo, "worktree", "add", "--quiet", "-b", "topic", spaced)
	locked := filepath.Join(parent, "locked")
	run(t, repo, "worktree", "add", "--quiet", "--lock", "-b", "held", locked)
	detached := filepath.Join(parent, "detached")
	run(t, repo, "worktree", "add", "--quiet", "--detach", detached)
	gone := filepath.Join(parent, "gone")
	run(t, repo, "worktree", "add", "--quiet", "-b", "gone", gone)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}

	trees, err := gitx.Worktrees(ctx, repo)
	if err != nil {
		t.Fatalf("Worktrees: %v", err)
	}
	if len(trees) != 5 {
		t.Fatalf("got %d worktrees, want 5: %+v", len(trees), trees)
	}
	byBase := map[string]gitx.Worktree{}
	for _, tree := range trees {
		byBase[filepath.Base(tree.Path)] = tree
	}
	if !trees[0].Main || trees[0].Branch != "main" {
		t.Errorf("first entry is not the main worktree: %+v", trees[0])
	}
	if got := byBase[spacedName]; got.Branch != "topic" || got.Main {
		t.Errorf("spaced worktree: %+v", got)
	}
	if !byBase["locked"].Locked {
		t.Error("locked worktree not reported locked")
	}
	if got := byBase["detached"]; !got.Detached || got.Branch != "" || got.Head == "" {
		t.Errorf("detached worktree: %+v", got)
	}
	if !byBase["gone"].Prunable {
		t.Error("missing worktree not reported prunable")
	}

	if err := gitx.RemoveWorktree(ctx, repo, spaced); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}
	if _, err := os.Stat(spaced); !os.IsNotExist(err) {
		t.Errorf("worktree directory survived: %v", err)
	}
	if err := gitx.RemoveWorktree(ctx, repo, locked); err == nil {
		t.Error("a locked worktree was removed without force")
	}
}

func TestCommonDirIsSharedByLinkedWorktrees(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	run(t, repo, "worktree", "add", "--quiet", "-b", "topic", linked)
	a, err := gitx.CommonDir(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	b, err := gitx.CommonDir(ctx, linked)
	if err != nil {
		t.Fatal(err)
	}
	if a != b || !filepath.IsAbs(a) {
		t.Errorf("common dirs %q and %q", a, b)
	}
	if _, err := gitx.CommonDir(ctx, t.TempDir()); err == nil {
		t.Error("a plain directory has a common dir")
	}
}

func TestLocalBranchesReadUpstreamFromConfig(t *testing.T) {
	ctx := context.Background()
	clone, _ := clonedPair(t)
	run(t, clone, "branch", "plain")
	run(t, clone, "branch", "other", "--track", "origin/main")
	branches, err := gitx.LocalBranches(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]gitx.Branch{}
	for _, b := range branches {
		got[b.Name] = b
	}
	if got["main"].UpstreamRemote != "origin" || got["main"].UpstreamBranch != "main" || got["main"].Tip == "" {
		t.Errorf("main: %+v", got["main"])
	}
	if got["plain"].UpstreamRemote != "" {
		t.Errorf("plain has an upstream: %+v", got["plain"])
	}
	if got["other"].UpstreamBranch != "main" {
		t.Errorf("other: %+v", got["other"])
	}
	count, err := gitx.ReflogCount(ctx, clone, "plain")
	if err != nil || count != 1 {
		t.Errorf("ReflogCount = %d, %v", count, err)
	}
	if _, err := gitx.ReflogCount(ctx, clone, "missing"); err == nil {
		t.Error("a missing branch has a reflog count")
	}
	if _, err := gitx.LocalBranches(ctx, t.TempDir()); err == nil {
		t.Error("LocalBranches outside a repository succeeded")
	}
}

func TestRemoteReadsAndAFetchThatKeepsDeletedBranches(t *testing.T) {
	ctx := context.Background()
	clone, bare := clonedPair(t)
	run(t, clone, "push", "--quiet", "origin", "main:topic")
	run(t, clone, "fetch", "--quiet", "origin")
	run(t, bare, "update-ref", "-d", "refs/heads/topic")

	heads, err := gitx.RemoteHeads(ctx, clone, "origin")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := heads["topic"]; ok || heads["main"] == "" {
		t.Errorf("heads = %v", heads)
	}
	if err := gitx.FetchKeepingRefs(ctx, clone, "origin"); err != nil {
		t.Fatal(err)
	}
	if !gitx.HasRef(ctx, clone, "refs/remotes/origin/topic") {
		t.Error("fetch pruned a tracking ref whose branch was deleted on the remote")
	}
	if _, err := gitx.RemoteHeads(ctx, clone, "nowhere"); err == nil {
		t.Error("ls-remote of an unknown remote succeeded")
	}

	name, ok, err := gitx.RemoteDefaultBranch(ctx, clone, "origin")
	if err != nil || !ok || name != "main" {
		t.Errorf("RemoteDefaultBranch = %q %v %v", name, ok, err)
	}
	if _, ok, err := gitx.RemoteDefaultBranch(ctx, clone, "nowhere"); ok || err != nil {
		t.Errorf("unset remote HEAD: %v %v", ok, err)
	}

	run(t, clone, "remote", "set-url", "--add", "--push", "origin", bare)
	run(t, clone, "remote", "set-url", "--add", "--push", "origin", "/elsewhere/remote.git")
	fetch, push, err := gitx.RemoteURLs(ctx, clone, "origin")
	if err != nil || fetch != bare || len(push) != 2 {
		t.Errorf("RemoteURLs = %q %v %v", fetch, push, err)
	}
	if _, _, err := gitx.RemoteURLs(ctx, clone, "nowhere"); err == nil {
		t.Error("URLs of an unknown remote")
	}
}

func TestWorkingTreeEntriesAndIgnoredFiles(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	run(t, repo, "config", "status.showUntrackedFiles", "no")
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("*.db\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "add", ".gitignore")
	run(t, repo, "commit", "--quiet", "-m", "ignore")
	if n, err := gitx.WorkingTreeEntries(ctx, repo); err != nil || n != 0 {
		t.Fatalf("clean tree: %d %v", n, err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "deep", "er"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"deep/er/new.txt", "deep/local.db", "x.db"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := gitx.WorkingTreeEntries(ctx, repo); err != nil || n != 1 {
		t.Errorf("untracked hidden by config: %d %v", n, err)
	}
	if n, err := gitx.IgnoredFiles(ctx, repo); err != nil || n != 2 {
		t.Errorf("IgnoredFiles = %d %v", n, err)
	}
	if _, err := gitx.WorkingTreeEntries(ctx, t.TempDir()); err == nil {
		t.Error("status outside a repository")
	}
	if _, err := gitx.IgnoredFiles(ctx, t.TempDir()); err == nil {
		t.Error("ls-files outside a repository")
	}
}

func TestDeleteBranchRefusesAMovedTipAndDropsConfig(t *testing.T) {
	ctx := context.Background()
	clone, _ := clonedPair(t)
	run(t, clone, "branch", "topic", "--track", "origin/main")
	tip := strings.TrimSpace(run(t, clone, "rev-parse", "topic"))

	run(t, clone, "branch", "moved")
	stale := tip
	run(t, clone, "checkout", "--quiet", "moved")
	commitFile(t, clone, "more.txt")
	run(t, clone, "checkout", "--quiet", "main")
	if err := gitx.DeleteBranch(ctx, clone, "moved", stale); err == nil {
		t.Error("a branch that moved was deleted")
	}

	if err := gitx.DeleteBranch(ctx, clone, "topic", tip); err != nil {
		t.Fatal(err)
	}
	if gitx.HasRef(ctx, clone, "refs/heads/topic") {
		t.Error("branch survived")
	}
	if out := run(t, clone, "config", "--list"); strings.Contains(out, "branch.topic.") {
		t.Error("branch config survived")
	}
	run(t, clone, "branch", "bare-config-free")
	if err := gitx.DeleteBranch(ctx, clone, "bare-config-free", tip); err != nil {
		t.Errorf("branch without config: %v", err)
	}
}

func TestDeleteRemoteBranchHonoursTheLease(t *testing.T) {
	ctx := context.Background()
	clone, bare := clonedPair(t)
	tip := strings.TrimSpace(run(t, clone, "rev-parse", "HEAD"))
	run(t, clone, "push", "--quiet", "origin", "main:topic", "main:moved", "main:guarded")

	other := filepath.Join(t.TempDir(), "other")
	run(t, filepath.Dir(other), "clone", "--quiet", bare, other)
	run(t, other, "checkout", "--quiet", "moved")
	commitFile(t, other, "teammate.txt")
	run(t, other, "push", "--quiet", "origin", "moved")

	if err := gitx.DeleteRemoteBranch(ctx, clone, "origin", "moved", tip); err == nil {
		t.Error("a remote branch that moved was deleted")
	}
	if !gitx.HasRef(ctx, bare, "refs/heads/moved") {
		t.Error("the teammate's branch is gone")
	}

	hook := filepath.Join(bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ngrep -q refs/heads/guarded && exit 1\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := gitx.DeleteRemoteBranch(ctx, clone, "origin", "guarded", tip); err == nil {
		t.Error("a deletion the remote rejected reported success")
	}
	if err := gitx.DeleteRemoteBranch(ctx, clone, "origin", "topic", tip); err != nil {
		t.Fatalf("DeleteRemoteBranch: %v", err)
	}
	if gitx.HasRef(ctx, bare, "refs/heads/topic") {
		t.Error("remote branch survived")
	}
}

func TestPartialCloneReadsEveryMarkerOfOne(t *testing.T) {
	cases := []struct {
		name string
		key  string
		val  string
		want bool
	}{
		{"an ordinary clone", "", "", false},
		{"a promisor remote", "remote.origin.promisor", "true", true},
		{"a promisor set false", "remote.origin.promisor", "false", false},
		{"the partial-clone extension", "extensions.partialclone", "origin", true},
		{"a filter on a remote", "remote.origin.partialclonefilter", "blob:none", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			dir := newRepo(t)
			if tc.key != "" {
				run(t, dir, "config", tc.key, tc.val)
			}

			// Act
			got, err := gitx.PartialClone(context.Background(), dir)

			// Assert
			if err != nil || got != tc.want {
				t.Errorf("PartialClone = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestPartialCloneFailsOnAPromisorThatIsNotABoolean(t *testing.T) {
	dir := newRepo(t)
	run(t, dir, "config", "remote.origin.promisor", "maybe")

	if _, err := gitx.PartialClone(context.Background(), dir); err == nil {
		t.Error("an unreadable promisor value was taken as an answer")
	}
}

func TestPartialCloneFileReadsOnlyThatFile(t *testing.T) {
	dir := newRepo(t)
	file := filepath.Join(t.TempDir(), "config.worktree")
	ctx := context.Background()

	if got, err := gitx.PartialCloneFile(ctx, dir, file); err != nil || got {
		t.Errorf("a missing file = %v, %v; want false, nil", got, err)
	}
	run(t, dir, "config", "--file", file, "remote.origin.partialclonefilter", "")
	if got, err := gitx.PartialCloneFile(ctx, dir, file); err != nil || !got {
		t.Errorf("a file with an empty filter = %v, %v; want true", got, err)
	}
	if got, err := gitx.PartialClone(ctx, dir); err != nil || got {
		t.Errorf("the repository's own configuration = %v, %v; want false", got, err)
	}
}

func TestPartialCloneFileFollowsAnInclude(t *testing.T) {
	dir := newRepo(t)
	tmp := t.TempDir()
	included := filepath.Join(tmp, "promisor.conf")
	file := filepath.Join(tmp, "config.worktree")
	run(t, dir, "config", "--file", included, "remote.origin.promisor", "true")
	run(t, dir, "config", "--file", file, "include.path", included)

	if got, err := gitx.PartialCloneFile(context.Background(), dir, file); err != nil || !got {
		t.Errorf("a file that only includes the key = %v, %v; want true", got, err)
	}
}

func TestHasStashNamesOnlyRefsStash(t *testing.T) {
	dir := newRepo(t)
	ctx := context.Background()

	run(t, dir, "update-ref", "refs/stash/backup", "HEAD")
	if got, err := gitx.HasStash(ctx, dir); err != nil || got {
		t.Errorf("a ref below refs/stash = %v, %v; want false", got, err)
	}
	run(t, dir, "update-ref", "-d", "refs/stash/backup")
	run(t, dir, "update-ref", "refs/stash", "HEAD")
	if got, err := gitx.HasStash(ctx, dir); err != nil || !got {
		t.Errorf("refs/stash = %v, %v; want true", got, err)
	}
}
