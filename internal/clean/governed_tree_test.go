package clean_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/takealook97/vat/internal/clean"
	"github.com/takealook97/vat/internal/manifest"
)

// governedTree makes the governed repository "api" a linked worktree of the
// root, checked out at start on branch (detached when branch is empty), and
// keeps it out of the root's own status the way a governed checkout is.
func governedTree(f *fixture, branch, start string) string {
	f.t.Helper()
	f.ws.Manifest.Repos = []manifest.Repo{
		{Name: "api", Origin: "https://example.invalid/api.git", Role: manifest.RoleProduct},
	}
	exclude := filepath.Join(f.root, ".git", "info", "exclude")
	if err := os.WriteFile(exclude, []byte("/api/\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	dir := filepath.Join(f.root, "api")
	args := []string{"worktree", "add", "--quiet"}
	if branch == "" {
		args = append(args, "--detach", dir, start)
	} else {
		args = append(args, "-b", branch, dir, start)
	}
	git(f.t, f.root, args...)
	return dir
}

func hasState(report clean.Report, kind, name, st string) bool {
	for _, it := range report.Items {
		if it.Kind == kind && it.Name == name && it.State == st {
			return true
		}
	}
	return false
}

func TestADirtyGovernedLinkedWorktreeFailsTheRunLockedOrNot(t *testing.T) {
	for _, locked := range []bool{false, true} {
		f := newFixture(t)
		dir := governedTree(f, "", "main")
		if err := os.WriteFile(filepath.Join(dir, "draft.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if locked {
			git(t, f.root, "worktree", "lock", dir)
		}

		report := f.run(clean.Options{Apply: true}, nil)

		if !hasState(report, clean.KindTree, "api", clean.StateUnlanded) {
			t.Errorf("locked=%v: no unlanded item for the dirty governed worktree: %+v", locked, report)
		}
		if !hasState(report, clean.KindWorktree, "api", clean.StateRetained) {
			t.Errorf("locked=%v: the governed worktree is not retained: %+v", locked, report)
		}
		if report.Clean() {
			t.Errorf("locked=%v: a dirty governed worktree left the report clean", locked)
		}
		if _, err := os.Stat(filepath.Join(dir, "draft.txt")); err != nil {
			t.Errorf("locked=%v: the governed worktree lost its work: %v", locked, err)
		}
	}
}

func TestAnUnpushedCommitInAGovernedLinkedWorktreeIsUnlanded(t *testing.T) {
	f := newFixture(t)
	dir := governedTree(f, "", "main")
	commit(t, dir, "only-here.txt")

	report := f.run(clean.Options{Apply: true}, nil)

	if !hasState(report, clean.KindCommits, "api", clean.StateUnlanded) {
		t.Errorf("an unpushed commit in a governed worktree was not reported: %+v", report)
	}
	if report.Clean() {
		t.Error("an unpushed commit in a governed worktree left the report clean")
	}
}

func TestAFinishedGovernedLinkedWorktreeIsRetainedAndPasses(t *testing.T) {
	f := newFixture(t)
	governedTree(f, "", "main")

	report := f.run(clean.Options{Apply: true}, nil)

	got := item(report, clean.KindWorktree, "api")
	if got.State != clean.StateRetained || got.Reason != "it is the workspace root or a governed repository" {
		t.Errorf("api: %+v", got)
	}
	if !report.Clean() {
		t.Errorf("a finished governed worktree failed the run: %+v", report)
	}
}

func TestAGovernedLinkedWorktreeOnAnotherBranchIsNotHeldToTheTarget(t *testing.T) {
	f := newFixture(t)
	dir := governedTree(f, "develop", "main")
	commit(t, dir, "develop.txt")
	git(t, dir, "push", "--quiet", "-u", "origin", "develop")

	report := f.run(clean.Options{Apply: true}, nil)

	if got := item(report, clean.KindWorktree, "api"); got.State != clean.StateRetained {
		t.Errorf("api: %+v", got)
	}
	if !report.Clean() {
		t.Errorf("a pushed governed worktree on its own branch failed the run: %+v", report)
	}
}
