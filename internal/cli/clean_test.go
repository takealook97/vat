package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/clean"
	"github.com/takealook97/vat/internal/dockerx"
)

// noDocker stands in for an engine that is not installed, so these tests never
// reach a real one.
type noDocker struct{}

func (noDocker) Endpoint(context.Context) (dockerx.Endpoint, error) {
	return dockerx.Endpoint{}, dockerx.ErrNotInstalled
}
func (noDocker) Inventory(context.Context) ([]dockerx.Resource, error) { return nil, nil }
func (noDocker) Stop(context.Context, string) error                    { return nil }
func (noDocker) Remove(context.Context, string, string) error          { return nil }

func withoutDocker(t *testing.T) {
	t.Helper()
	previous := newDockerClient
	newDockerClient = func() dockerx.Client { return noDocker{} }
	t.Cleanup(func() { newDockerClient = previous })
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v in %s: %v", args, dir, err)
	}
	return strings.TrimSpace(string(out))
}

func commitIn(t *testing.T, dir, file string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(file+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "--quiet", "-m", file)
}

func hasRef(dir, ref string) bool {
	return exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", ref).Run() == nil
}

func cleanItems(t *testing.T, h *workspaceFixture, args ...string) (int, clean.Report) {
	t.Helper()
	var report clean.Report
	code := h.runJSON(&report, append([]string{"clean"}, args...)...)
	return code, report
}

func findItem(report clean.Report, kind, name string) (clean.Item, bool) {
	for _, item := range report.Items {
		if item.Kind == kind && item.Name == name {
			return item, true
		}
	}
	return clean.Item{}, false
}

func TestCleanRemovesLandedBranchesAndWorktrees(t *testing.T) {
	withoutDocker(t)
	h := adoptedFixture(t, "api")
	pushAll(t, h, "api")
	api := h.path("api")
	upstream := h.upstream("api")

	// A topic pushed, then merged into the target with a merge commit.
	git(t, api, "checkout", "--quiet", "-b", "topic")
	commitIn(t, api, "topic.txt")
	git(t, api, "push", "--quiet", "-u", "origin", "topic")
	git(t, api, "checkout", "--quiet", "main")
	git(t, api, "merge", "--quiet", "--no-ff", "-m", "merge topic", "topic")
	commitIn(t, api, "after.txt")
	git(t, api, "push", "--quiet", "origin", "main")
	// A linked worktree on a landed branch, and a branch strictly behind.
	tree := filepath.Join(filepath.Dir(h.root), "api-landed")
	git(t, api, "worktree", "add", "--quiet", "-b", "landed", tree, "main~1")
	git(t, api, "branch", "behind", "main~2")

	code, plan := cleanItems(t, h)
	if code != ExitFindings {
		t.Fatalf("a plan with removable items exited %d: %+v", code, plan)
	}
	for _, want := range [][2]string{
		{clean.KindBranch, "topic"}, {clean.KindRemoteBranch, "origin/topic"},
		{clean.KindWorktree, "../api-landed"}, {clean.KindBranch, "landed"}, {clean.KindBranch, "behind"},
	} {
		if item, ok := findItem(plan, want[0], want[1]); !ok || item.State != clean.StateRemovable {
			t.Errorf("%s %s: %+v (found %v)", want[0], want[1], item, ok)
		}
	}

	code, output := h.run("clean", "--apply")
	if code != ExitOK {
		t.Fatalf("apply exited %d:\n%s", code, output)
	}
	for _, ref := range []string{"refs/heads/topic", "refs/heads/landed", "refs/heads/behind"} {
		if hasRef(api, ref) {
			t.Errorf("%s survived", ref)
		}
	}
	if hasRef(upstream, "refs/heads/topic") {
		t.Error("the remote topic survived")
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Errorf("the worktree survived: %v", err)
	}
	if !hasRef(api, "refs/heads/main") || !hasRef(upstream, "refs/heads/main") {
		t.Error("main was removed")
	}

	code, again := cleanItems(t, h)
	if code != ExitOK {
		t.Fatalf("a second run exited %d: %+v", code, again)
	}
	for _, item := range again.Items {
		if item.State == clean.StateRemovable {
			t.Errorf("still removable after apply: %+v", item)
		}
	}
}

func TestCleanLeavesUnlandedWorkAndFails(t *testing.T) {
	withoutDocker(t)
	h := adoptedFixture(t, "api")
	pushAll(t, h, "api")
	api := h.path("api")

	// A stash.
	if err := os.WriteFile(filepath.Join(api, "README.md"), []byte("stashed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, api, "stash", "--quiet")
	// An unmerged branch, and an unpushed commit on the current branch.
	git(t, api, "checkout", "--quiet", "-b", "wip")
	commitIn(t, api, "wip.txt")
	git(t, api, "checkout", "--quiet", "main")
	commitIn(t, api, "local.txt")
	// A dirty main tree, in the root.
	if err := os.WriteFile(filepath.Join(h.root, "scratch.txt"), []byte("draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A dirty linked worktree on a landed commit.
	tree := filepath.Join(filepath.Dir(h.root), "api-dirty")
	git(t, api, "worktree", "add", "--quiet", "-b", "dirty", tree, "origin/main")
	if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{nil, {"--apply"}} {
		code, report := cleanItems(t, h, args...)
		if code != ExitFindings {
			t.Errorf("clean %v exited %d", args, code)
		}
		for _, want := range []struct{ kind, repo, name string }{
			{clean.KindStash, "api", "stash"},
			{clean.KindBranch, "api", "wip"},
			{clean.KindCommits, "api", "HEAD"},
			{clean.KindTree, ".", "."},
			{clean.KindWorktree, "api", "../api-dirty"},
		} {
			item, ok := findItem(report, want.kind, want.name)
			if !ok || item.Repository != want.repo || item.State != clean.StateUnlanded {
				t.Errorf("clean %v: %s %s = %+v (found %v)\n%+v", args, want.kind, want.name, item, ok, report)
			}
		}
	}
	if !hasRef(api, "refs/heads/wip") || !hasRef(api, "refs/heads/dirty") {
		t.Error("unlanded work was removed")
	}
	if _, err := os.Stat(filepath.Join(tree, "notes.txt")); err != nil {
		t.Errorf("the dirty worktree lost its file: %v", err)
	}
	if gitOut(t, api, "stash", "list") == "" {
		t.Error("the stash was dropped")
	}
}

func TestCleanTextOutputSaysPlanAndCounts(t *testing.T) {
	withoutDocker(t)
	h := adoptedFixture(t, "api")
	pushAll(t, h, "api")
	git(t, h.path("api"), "branch", "old", "main")
	git(t, h.path("api"), "checkout", "--quiet", "old")
	commitIn(t, h.path("api"), "x.txt")
	git(t, h.path("api"), "checkout", "--quiet", "main")

	code, output := h.run("clean")
	if code != ExitFindings {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	first, _, _ := strings.Cut(output, "\n")
	if !strings.Contains(first, "Plan from the refs last fetched") {
		t.Errorf("first line: %q", first)
	}
	for _, want := range []string{"branch old", "unlanded", "coverage", "docker: not installed", "0 removable"} {
		if !strings.Contains(output, want) {
			t.Errorf("missing %q:\n%s", want, output)
		}
	}
	if code, output := h.run("clean", "--data"); code != ExitUsage {
		t.Errorf("--data without --apply exited %d:\n%s", code, output)
	}
	if code, _ := h.run("clean", "extra"); code != ExitUsage {
		t.Errorf("an argument exited %d", code)
	}
}

func TestCleanRefusesAWorkspaceOutsideItsVersionRange(t *testing.T) {
	withoutDocker(t)
	h := adoptedFixture(t, "api")
	pushAll(t, h, "api")
	api := h.path("api")
	git(t, api, "branch", "behind", "main")
	requiring(t, h, ">=0.1.0 <0.2.0")

	for _, args := range [][]string{{"clean"}, {"clean", "--apply"}} {
		code, output := h.runAs("0.9.0", args...)
		if code != ExitFindings || !strings.Contains(output, "run vat repair") {
			t.Errorf("%v exited %d:\n%s", args, code, output)
		}
	}
	if !hasRef(api, "refs/heads/behind") {
		t.Error("a refused run removed a branch")
	}
}

func TestCleanRejectsARemoteThatIsNotAPlainName(t *testing.T) {
	withoutDocker(t)
	h := adoptedFixture(t, "api")
	const value = "https://user:hunter2@example.invalid/x.git"
	for _, bad := range []string{value, "-upload-pack=x", "", "a/b"} {
		code, output := h.run("clean", "--remote", bad)
		if code != ExitUsage {
			t.Errorf("--remote %q exited %d:\n%s", bad, code, output)
		}
		if bad != "" && strings.Contains(output, bad) {
			t.Errorf("the value was repeated:\n%s", output)
		}
	}
	if strings.Contains(fmtRun(h, "clean", "--remote", value), "hunter2") {
		t.Error("the credential was printed")
	}
}

func fmtRun(h *workspaceFixture, args ...string) string {
	_, output := h.run(args...)
	return output
}

// A protected branch is never removed, so a commit that only it holds must
// still fail the command, in text and in JSON.
func TestCleanFailsOnAProtectedBranchWithUnpushedCommits(t *testing.T) {
	withoutDocker(t)
	h := adoptedFixture(t, "api")
	pushAll(t, h, "api")
	api := h.path("api")
	git(t, api, "checkout", "--quiet", "-b", "dev")
	commitIn(t, api, "dev.txt")
	git(t, api, "checkout", "--quiet", "main")

	code, output := h.run("clean")
	if code != ExitFindings {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	found := false
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "dev") && strings.Contains(line, "unlanded") {
			found = true
		}
	}
	if !found {
		t.Errorf("no unlanded line for dev:\n%s", output)
	}

	code, report := cleanItems(t, h)
	if code != ExitFindings {
		t.Errorf("--json exited %d", code)
	}
	if item, ok := findItem(report, clean.KindBranch, "dev"); !ok || item.State != clean.StateUnlanded {
		t.Errorf("dev = %+v (found %v)\n%+v", item, ok, report)
	}
	if !hasRef(api, "refs/heads/dev") {
		t.Error("dev was removed")
	}
}
