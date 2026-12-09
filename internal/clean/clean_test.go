package clean_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/clean"
	"github.com/takealook97/vat/internal/dockerx"
	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/workspace"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, file string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(file+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "--quiet", "-m", file)
	return git(t, dir, "rev-parse", "HEAD")
}

func hasRef(dir, ref string) bool {
	return exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", ref).Run() == nil
}

type fixture struct {
	t    *testing.T
	ws   *workspace.Workspace
	root string
	bare string
	base string
}

// newFixture is a workspace root cloned from a bare remote, governing nothing
// else, with main pushed and .gitignore ignoring *.db.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	base := t.TempDir()
	bare := filepath.Join(base, "remote.git")
	git(t, base, "init", "--quiet", "--bare", "--initial-branch", "main", bare)
	root := filepath.Join(base, "workspace")
	git(t, base, "clone", "--quiet", bare, root)
	git(t, root, "checkout", "--quiet", "-B", "main")
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.db\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit(t, root, "README.md")
	commit(t, root, "CHANGES.md")
	git(t, root, "push", "--quiet", "-u", "origin", "main")
	git(t, root, "remote", "set-head", "origin", "main")
	return &fixture{t: t, ws: &workspace.Workspace{Root: root, Manifest: manifest.Default("acme")}, root: root, bare: bare, base: base}
}

// topic creates a branch with one commit at the current main and returns to main.
func (f *fixture) topic(name string) string {
	f.t.Helper()
	git(f.t, f.root, "checkout", "--quiet", "-b", name)
	tip := commit(f.t, f.root, name+".txt")
	git(f.t, f.root, "checkout", "--quiet", "main")
	return tip
}

// land merges a branch into main and pushes main.
func (f *fixture) land(name string) {
	f.t.Helper()
	git(f.t, f.root, "merge", "--quiet", "--no-ff", "-m", "merge "+name, name)
	git(f.t, f.root, "push", "--quiet", "origin", "main")
}

func (f *fixture) run(opts clean.Options, docker dockerx.Client) clean.Report {
	f.t.Helper()
	if opts.WorkingDir == "" {
		opts.WorkingDir = f.base
	}
	report, err := clean.Run(context.Background(), f.ws, docker, opts)
	if err != nil {
		f.t.Fatalf("Run: %v", err)
	}
	return report
}

func item(report clean.Report, kind, name string) clean.Item {
	for _, it := range report.Items {
		if it.Kind == kind && it.Name == name {
			return it
		}
	}
	return clean.Item{}
}

func state(report clean.Report, kind, name string) string { return item(report, kind, name).State }

// snapshot captures every ref, FETCH_HEAD and the worktree list.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	refs := git(t, dir, "for-each-ref", "--format=%(refname) %(objectname)")
	fetchHead, _ := os.ReadFile(filepath.Join(dir, ".git", "FETCH_HEAD"))
	return refs + "\n--\n" + string(fetchHead) + "\n--\n" + git(t, dir, "worktree", "list", "--porcelain")
}

func TestThePlanWritesNothingEvenWhenTheRemoteHasNews(t *testing.T) {
	f := newFixture(t)
	f.topic("done")
	f.land("done")
	other := filepath.Join(f.base, "other")
	git(t, f.base, "clone", "--quiet", f.bare, other)
	commit(t, other, "news.txt")
	git(t, other, "push", "--quiet", "origin", "main", "main:fresh")
	beforeLocal, beforeRemote := snapshot(t, f.root), git(t, f.bare, "for-each-ref")

	report := f.run(clean.Options{}, nil)

	if state(report, clean.KindBranch, "done") != clean.StateRemovable {
		t.Errorf("plan: %+v", report)
	}
	if after := snapshot(t, f.root); after != beforeLocal {
		t.Errorf("the plan changed the clone:\n%s\n---\n%s", beforeLocal, after)
	}
	if git(t, f.bare, "for-each-ref") != beforeRemote {
		t.Error("the plan changed the remote")
	}
}

func TestProtectedNamesSurvive(t *testing.T) {
	f := newFixture(t)
	f.ws.Manifest.Workspace.DefaultBranch = "trunk"
	git(t, f.root, "push", "--quiet", "origin", "main:trunk")
	git(t, f.root, "fetch", "--quiet", "origin")
	for _, name := range []string{"dev", "release/1.0", "keepme-1", "gone"} {
		git(t, f.root, "branch", name, "main~1")
	}
	git(t, f.root, "branch", "trunk", "origin/trunk")
	// The remote's default branch, different from the target.
	git(t, f.root, "push", "--quiet", "origin", "main~1:refs/heads/integration")
	git(t, f.root, "remote", "set-head", "origin", "integration")
	git(t, f.root, "branch", "integration", "main~1")
	git(t, f.root, "config", "--add", "vat.cleanKeepBranch", "keepme-*")

	report := f.run(clean.Options{Apply: true}, nil)

	for _, name := range []string{"main", "trunk", "integration", "dev", "release/1.0", "keepme-1"} {
		if !hasRef(f.root, "refs/heads/"+name) {
			t.Errorf("%s was removed", name)
		}
	}
	if hasRef(f.root, "refs/heads/gone") {
		t.Errorf("an unprotected landed branch survived: %+v", report)
	}

	git(t, f.root, "branch", "gone2", "main~1")
	git(t, f.root, "config", "--add", "vat.cleanKeepBranch", "[broken")
	report = f.run(clean.Options{Apply: true}, nil)
	if got := item(report, clean.KindBranch, "gone2"); got.State != clean.StateBlocked || !strings.Contains(got.Reason, "malformed") {
		t.Errorf("a malformed pattern did not block: %+v", got)
	}
	if !hasRef(f.root, "refs/heads/gone2") {
		t.Error("a branch was removed under a malformed pattern")
	}
}

func TestLevelBranchesNeedEvidenceTheyCarriedWork(t *testing.T) {
	f := newFixture(t)
	git(t, f.root, "branch", "fresh")
	git(t, f.root, "branch", "moved", "main~1")
	git(t, f.root, "branch", "-f", "moved", "main")
	git(t, f.root, "push", "--quiet", "-u", "origin", "main:tracked")
	git(t, f.root, "branch", "tracked", "--track", "origin/tracked")

	report := f.run(clean.Options{}, nil)

	if got := state(report, clean.KindBranch, "fresh"); got != clean.StateRetained {
		t.Errorf("fresh = %s", got)
	}
	if got := state(report, clean.KindBranch, "moved"); got != clean.StateRemovable {
		t.Errorf("moved = %s", got)
	}
	if got := state(report, clean.KindBranch, "tracked"); got != clean.StateRemovable {
		t.Errorf("tracked = %s", got)
	}
	if got := state(report, clean.KindRemoteBranch, "origin/tracked"); got != clean.StateRemovable {
		t.Errorf("origin/tracked = %s", got)
	}
}

func TestASquashMergedBranchIsUnlanded(t *testing.T) {
	f := newFixture(t)
	f.topic("squashed")
	git(t, f.root, "merge", "--quiet", "--squash", "squashed")
	git(t, f.root, "commit", "--quiet", "-m", "squash")
	git(t, f.root, "push", "--quiet", "origin", "main")

	report := f.run(clean.Options{Apply: true}, nil)

	if got := state(report, clean.KindBranch, "squashed"); got != clean.StateUnlanded {
		t.Errorf("squashed = %s", got)
	}
	if !hasRef(f.root, "refs/heads/squashed") {
		t.Error("a squash-merged branch was removed")
	}
}

func TestTheRootOnATopicKeepsMain(t *testing.T) {
	f := newFixture(t)
	git(t, f.root, "checkout", "--quiet", "-b", "feature")
	commit(t, f.root, "feature.txt")
	git(t, f.root, "push", "--quiet", "-u", "origin", "feature")

	f.run(clean.Options{Apply: true}, nil)

	if !hasRef(f.root, "refs/heads/main") || !hasRef(f.bare, "refs/heads/main") {
		t.Error("main was removed while not checked out")
	}
	if !hasRef(f.root, "refs/heads/feature") {
		t.Error("the current branch was removed")
	}
}

func TestARemoteThatMovedOrRefusesKeepsTheLocalBranch(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"advanced", "refused"} {
		f.topic(name)
		git(t, f.root, "push", "--quiet", "-u", "origin", name)
		f.land(name)
	}
	other := filepath.Join(f.base, "other")
	git(t, f.base, "clone", "--quiet", f.bare, other)
	git(t, other, "checkout", "--quiet", "advanced")
	commit(t, other, "teammate.txt")
	git(t, other, "push", "--quiet", "origin", "advanced")
	hook := filepath.Join(f.bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ngrep -q refs/heads/refused && exit 1\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	report := f.run(clean.Options{Apply: true}, nil)

	for _, name := range []string{"advanced", "refused"} {
		if got := state(report, clean.KindBranch, name); got != clean.StateBlocked {
			t.Errorf("%s = %s: %+v", name, got, report)
		}
		if got := state(report, clean.KindRemoteBranch, "origin/"+name); got != clean.StateBlocked {
			t.Errorf("origin/%s = %s", name, got)
		}
		if !hasRef(f.root, "refs/heads/"+name) || !hasRef(f.bare, "refs/heads/"+name) {
			t.Errorf("%s was deleted somewhere", name)
		}
	}
}

func TestAPushURLOtherThanTheFetchURLBlocks(t *testing.T) {
	f := newFixture(t)
	f.topic("split")
	git(t, f.root, "push", "--quiet", "-u", "origin", "split")
	f.land("split")
	git(t, f.root, "remote", "set-url", "--push", "origin", filepath.Join(f.base, "elsewhere.git"))

	report := f.run(clean.Options{Apply: true}, nil)

	if got := state(report, clean.KindBranch, "split"); got != clean.StateBlocked {
		t.Errorf("split = %s", got)
	}
	if !hasRef(f.root, "refs/heads/split") || !hasRef(f.bare, "refs/heads/split") {
		t.Error("a branch behind a split remote was deleted")
	}
}

func TestAnUpstreamOfAnotherNameLeavesTheRemoteAlone(t *testing.T) {
	f := newFixture(t)
	f.topic("local-name")
	git(t, f.root, "push", "--quiet", "origin", "local-name:remote-name")
	git(t, f.root, "branch", "--set-upstream-to", "origin/remote-name", "local-name")
	f.land("local-name")

	report := f.run(clean.Options{Apply: true}, nil)

	if hasRef(f.root, "refs/heads/local-name") {
		t.Errorf("local branch survived: %+v", report)
	}
	if !hasRef(f.bare, "refs/heads/remote-name") {
		t.Error("a differently named remote branch was deleted")
	}
	found := false
	for _, line := range report.Coverage {
		found = found || strings.Contains(line, "no local branch")
	}
	if !found {
		t.Errorf("orphan remote branches not counted: %v", report.Coverage)
	}
}

func TestAnUnreachableRemoteBlocksEveryGitItemButDockerRuns(t *testing.T) {
	f := newFixture(t)
	f.topic("done")
	f.land("done")
	if err := os.Rename(f.bare, f.bare+".away"); err != nil {
		t.Fatal(err)
	}
	docker := newFakeDocker(f.root)

	report := f.run(clean.Options{Apply: true}, docker)

	if got := state(report, clean.KindBranch, "done"); got != clean.StateBlocked {
		t.Errorf("done = %s", got)
	}
	if !hasRef(f.root, "refs/heads/done") {
		t.Error("a branch was removed without a reachable remote")
	}
	if len(docker.removed) == 0 {
		t.Error("docker did not run")
	}
}

func TestAnotherRemoteWorksAndAMissingOneBlocks(t *testing.T) {
	f := newFixture(t)
	git(t, f.root, "remote", "rename", "origin", "upstream")
	f.topic("done")
	git(t, f.root, "merge", "--quiet", "--no-ff", "-m", "m", "done")
	git(t, f.root, "push", "--quiet", "upstream", "main")

	report := f.run(clean.Options{Remote: "nowhere"}, nil)
	if got := item(report, clean.KindBranch, "done"); got.State != clean.StateBlocked || !strings.Contains(got.Reason, "nowhere") {
		t.Errorf("missing remote: %+v", got)
	}
	f.run(clean.Options{Apply: true, Remote: "upstream"}, nil)
	if hasRef(f.root, "refs/heads/done") {
		t.Error("--remote upstream did not remove a landed branch")
	}
}

func (f *fixture) worktree(name, branch, start string) string {
	f.t.Helper()
	dir := filepath.Join(f.base, name)
	args := []string{"worktree", "add", "--quiet"}
	if branch == "" {
		args = append(args, "--detach", dir, start)
	} else {
		args = append(args, "-b", branch, dir, start)
	}
	git(f.t, f.root, args...)
	return dir
}

func TestWorktreesAreRemovedOnlyWhenProvenFinished(t *testing.T) {
	f := newFixture(t)
	locked := f.worktree("locked", "locked", "main")
	git(t, f.root, "worktree", "lock", locked)
	ignored := f.worktree("ignored", "ignored", "main")
	if err := os.WriteFile(filepath.Join(ignored, "secret-name.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	hidden := f.worktree("hidden", "hidden", "main")
	git(t, hidden, "config", "status.showUntrackedFiles", "no")
	if err := os.WriteFile(filepath.Join(hidden, "untracked.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.worktree("detached-landed", "", "main")
	unlanded := f.worktree("detached-unlanded", "", "main")
	commit(t, unlanded, "mine.txt")
	here := f.worktree("here", "here", "main")
	gone := f.worktree("gone", "gone", "main")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}

	report := f.run(clean.Options{Apply: true, WorkingDir: here}, nil)

	want := map[string]string{
		"../locked": clean.StateRetained, "../ignored": clean.StateHeld, "../hidden": clean.StateUnlanded,
		"../detached-landed": clean.StateRemoved, "../detached-unlanded": clean.StateUnlanded,
		"../here": clean.StateRetained, "../gone": clean.StateRetained,
	}
	for name, st := range want {
		if got := state(report, clean.KindWorktree, name); got != st {
			t.Errorf("%s = %s, want %s", name, got, st)
		}
	}
	if got := item(report, clean.KindWorktree, "../ignored"); !strings.Contains(got.Reason, "1 ignored") ||
		strings.Contains(got.Reason, "secret-name") {
		t.Errorf("ignored reason: %q", got.Reason)
	}
	if !strings.Contains(git(t, f.root, "worktree", "list", "--porcelain"), "gone") {
		t.Error("a missing worktree was unregistered")
	}
	for _, branch := range []string{"locked", "ignored", "hidden", "here"} {
		if !hasRef(f.root, "refs/heads/"+branch) {
			t.Errorf("branch %s of a staying worktree was removed", branch)
		}
	}

	f.run(clean.Options{Apply: true, Data: true, WorkingDir: here}, nil)
	if _, err := os.Stat(ignored); !os.IsNotExist(err) {
		t.Error("--data did not remove the worktree holding ignored files")
	}
}

func TestRepositoriesSharingAGitDirectoryAreInspectedOnceAndUnclonedIsCoverage(t *testing.T) {
	f := newFixture(t)
	f.worktree("linked", "linked", "main")
	f.ws.Manifest.Repos = []manifest.Repo{
		{Name: "twin", Origin: "https://example.invalid/twin.git", Role: manifest.RoleProduct},
		{Name: "absent", Origin: "https://example.invalid/absent.git", Role: manifest.RoleProduct},
	}
	// A governed repository that is a linked worktree of the root.
	git(t, f.root, "worktree", "move", filepath.Join(f.base, "linked"), filepath.Join(f.root, "twin"))

	report := f.run(clean.Options{}, nil)

	joined := strings.Join(report.Coverage, "\n")
	if !strings.Contains(joined, "twin: shares its git directory with .") {
		t.Errorf("coverage: %s", joined)
	}
	if !strings.Contains(joined, "absent: not cloned") {
		t.Errorf("coverage: %s", joined)
	}
	if got := state(report, clean.KindWorktree, "twin"); got != clean.StateRetained {
		t.Errorf("a governed repository's worktree = %q: %+v", got, report)
	}
}

// fakeDocker is an in-memory local engine.
type fakeDocker struct {
	endpoint  dockerx.Endpoint
	err       error
	resources []dockerx.Resource
	failOn    string
	calls     []string
	removed   []string
	// onInventory runs before each inventory is returned, with its count.
	onInventory func(n int)
	// later, when set, is the inventory from the second call on.
	later []dockerx.Resource
}

func newFakeDocker(root string) *fakeDocker {
	return &fakeDocker{
		endpoint: dockerx.Endpoint{Host: "unix:///run/docker.sock", Local: true},
		resources: []dockerx.Resource{
			{Kind: "container", ID: "c1", Name: "app-1", Project: "app", WorkingDir: root, Running: true, Volumes: []string{"app_data", "anon1"}},
			{Kind: "volume", ID: "app_data", Name: "app_data", Project: "app", UsedBy: []string{"c1"}},
			{Kind: "volume", ID: "anon1", Name: "anon1", Anonymous: true, UsedBy: []string{"c1"}},
			{Kind: "network", ID: "n1", Name: "app_default", Project: "app", UsedBy: []string{"c1"}},
			{Kind: "image", ID: "i1", Name: "app-web", Project: "app", UsedBy: []string{"c1"}},
		},
	}
}

func (d *fakeDocker) Endpoint(context.Context) (dockerx.Endpoint, error) { return d.endpoint, d.err }
func (d *fakeDocker) Inventory(context.Context) ([]dockerx.Resource, error) {
	d.calls = append(d.calls, "inventory")
	n := 0
	for _, call := range d.calls {
		if call == "inventory" {
			n++
		}
	}
	if d.onInventory != nil {
		d.onInventory(n)
	}
	if n > 1 && d.later != nil {
		d.resources, d.later = d.later, nil
	}
	return d.resources, nil
}
func (d *fakeDocker) Stop(_ context.Context, id string) error {
	d.calls = append(d.calls, "stop "+id)
	return nil
}
func (d *fakeDocker) Remove(_ context.Context, kind, id string) error {
	d.calls = append(d.calls, "rm "+kind+" "+id)
	if id == d.failOn {
		return errors.New("refused")
	}
	d.removed = append(d.removed, id)
	kept := d.resources[:0:0]
	for _, r := range d.resources {
		if r.ID == id {
			continue
		}
		// The engine builds each user list from the containers it holds now,
		// so a removed container is nobody's user any more.
		if kind == dockerx.KindContainer {
			users := []string{}
			for _, user := range r.UsedBy {
				if user != id {
					users = append(users, user)
				}
			}
			r.UsedBy = users
		}
		kept = append(kept, r)
	}
	d.resources = kept
	return nil
}

func TestDockerUnavailableOrRemoteIsOneCoverageLine(t *testing.T) {
	f := newFixture(t)
	remote := newFakeDocker(f.root)
	remote.endpoint = dockerx.Endpoint{Host: "tcp://192.0.2.1:2376"}
	missing := newFakeDocker(f.root)
	missing.err = dockerx.ErrNotInstalled
	for _, d := range []*fakeDocker{remote, missing} {
		report := f.run(clean.Options{Apply: true}, d)
		if len(d.calls) != 0 {
			t.Errorf("calls to an engine that should not be touched: %v", d.calls)
		}
		count := 0
		for _, line := range report.Coverage {
			if strings.HasPrefix(line, "docker:") {
				count++
			}
		}
		if count != 1 {
			t.Errorf("coverage: %v", report.Coverage)
		}
	}
}

func TestDockerPlacesProjectsByWorkingDirectory(t *testing.T) {
	f := newFixture(t)
	linked := f.worktree("linked", "linked", "main")
	sibling := f.root + "-sibling"
	d := &fakeDocker{
		endpoint: dockerx.Endpoint{Local: true},
		resources: []dockerx.Resource{
			{Kind: "container", ID: "root", Project: "atroot", WorkingDir: f.root},
			{Kind: "container", ID: "wt", Project: "inworktree", WorkingDir: filepath.Join(linked, "svc")},
			{Kind: "container", ID: "sib", Project: "sibling", WorkingDir: sibling},
			{Kind: "container", ID: "mixed-in", Project: "mixed", WorkingDir: f.root},
			{Kind: "container", ID: "mixed-out", Project: "mixed", WorkingDir: sibling},
			{Kind: "volume", ID: "orphan_data", Name: "orphan_data", Project: "orphan"},
		},
	}

	report := f.run(clean.Options{}, d)

	for name, st := range map[string]string{
		"atroot/": clean.StateRemovable, "inworktree/": clean.StateRemovable,
		"sibling/": "", "mixed/": "",
	} {
		if got := state(report, "container", name); got != st {
			t.Errorf("%s = %q, want %q", name, got, st)
		}
	}
	joined := strings.Join(report.Coverage, "\n")
	if !strings.Contains(joined, "docker project mixed") || !strings.Contains(joined, "docker project orphan: 1 resources") {
		t.Errorf("coverage: %s", joined)
	}
}

func TestDockerApplyStopsRemovesAndHoldsVolumes(t *testing.T) {
	f := newFixture(t)
	d := newFakeDocker(f.root)
	d.resources = append(d.resources,
		dockerx.Resource{Kind: "container", ID: "outside", Project: "other", WorkingDir: filepath.Join(f.base, "elsewhere")},
		dockerx.Resource{Kind: "image", ID: "shared", Name: "shared", Project: "app", UsedBy: []string{"outside"}},
		dockerx.Resource{Kind: "network", ID: "n2", Name: "app_shared", Project: "app", UsedBy: []string{"c1", "outside"}},
	)
	d.failOn = "i1"

	report := f.run(clean.Options{Apply: true}, d)

	stop, rm := -1, -1
	for i, call := range d.calls {
		switch call {
		case "stop c1":
			stop = i
		case "rm container c1":
			rm = i
		}
	}
	if stop < 0 || rm < stop {
		t.Errorf("not stopped before removal: %v", d.calls)
	}
	sort.Strings(d.removed)
	if strings.Join(d.removed, ",") != "c1,n1" {
		t.Errorf("removed %v", d.removed)
	}
	for name, st := range map[string]string{
		"app/app_data": clean.StateHeld, "app/anon1": clean.StateHeld, "app/shared": clean.StateRetained,
		"app/app_shared": clean.StateRetained, "app/app-web": clean.StateFailed, "app/app-1": clean.StateRemoved,
	} {
		kind := map[string]string{"app/app_data": "volume", "app/anon1": "volume", "app/shared": "image",
			"app/app_shared": "network", "app/app-web": "image", "app/app-1": "container"}[name]
		if got := state(report, kind, name); got != st {
			t.Errorf("%s %s = %q, want %q", kind, name, got, st)
		}
	}

	withData := newFakeDocker(f.root)
	f.run(clean.Options{Apply: true, Data: true}, withData)
	sort.Strings(withData.removed)
	if strings.Join(withData.removed, ",") != "anon1,app_data,c1,i1,n1" {
		t.Errorf("--data removed %v", withData.removed)
	}
}
