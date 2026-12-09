package clean

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/takealook97/vat/internal/changeset"
	"github.com/takealook97/vat/internal/fsx"
	"github.com/takealook97/vat/internal/gitx"
	"github.com/takealook97/vat/internal/workspace"
)

// alwaysKept are branch names no workspace deletes by inference: they are in
// daily use even when strictly behind the target.
var alwaysKept = []string{"main", "master", "dev", "develop", "staging", "production", "release", "release/*"}

// keepBranchKey is the repeatable clone-local config key naming more branches
// to keep. Git config, not the manifest: a v0.8 binary rejects unknown keys.
const keepBranchKey = "vat.cleanKeepBranch"

// repo is one inspected repository.
type repo struct {
	name   string // "." for the root
	dir    string
	target string
	// governed are the root and every governed repository path; a worktree at
	// one of them is never removed.
	governed []string
	// workspaceDefault is protected in every repository, not only the root.
	workspaceDefault string
	// Set by goOnline under --apply.
	online  bool
	offline string
	live    map[string]string
}

// discover lists the root and each cloned governed repository, once per git
// common directory.
func discover(ctx context.Context, ws *workspace.Workspace) ([]*repo, []string) {
	active := ws.Manifest.Active()
	governed := make([]string, 0, 1+len(active))
	governed = append(governed, ws.Root)
	names := make([]string, 0, 1+len(active))
	names = append(names, changeset.WorkspaceParticipant)
	for _, r := range active {
		governed = append(governed, ws.RepoPath(r))
		names = append(names, r.Name)
	}
	var coverage []string
	repos := make([]*repo, 0, len(names))
	seen := map[string]string{}
	for _, name := range names {
		target, _ := ws.LandingTarget(name)
		if !gitx.IsRepository(target.Dir) {
			coverage = append(coverage, fmt.Sprintf("%s: not cloned, so nothing in it was judged", name))
			continue
		}
		common, err := gitx.CommonDir(ctx, target.Dir)
		if err != nil {
			coverage = append(coverage, fmt.Sprintf("%s: git directory unreadable, nothing in it was judged: %s", name, gitx.Redact(err.Error())))
			continue
		}
		if first, ok := seen[common]; ok {
			coverage = append(coverage, fmt.Sprintf("%s: shares its git directory with %s, inspected once", name, first))
			continue
		}
		seen[common] = name
		repos = append(repos, &repo{
			name: name, dir: target.Dir, target: target.Branch, governed: governed,
			workspaceDefault: ws.Manifest.Workspace.DefaultBranch,
		})
	}
	return repos, coverage
}

// goOnline fetches without pruning and reads the live branch tips.
func (r *repo) goOnline(ctx context.Context, remote string) {
	if err := gitx.FetchKeepingRefs(ctx, r.dir, remote); err != nil {
		r.offline = "could not fetch " + remote + ", so nothing here was removed"
		return
	}
	live, err := gitx.RemoteHeads(ctx, r.dir, remote)
	if err != nil {
		r.offline = "could not list the branches on " + remote + ", so nothing here was removed"
		return
	}
	r.online, r.live = true, live
}

// worktreeAction and branchAction are what apply does, decided by the plan.
type worktreeAction struct {
	item Item
	path string
}

type branchAction struct {
	item   Item
	tip    string
	remote *Item // the counterpart to delete first, if any
}

type repoPlan struct {
	repo        *repo
	items       []Item
	coverage    []string
	linkedPaths []string
	worktrees   []worktreeAction
	branches    []branchAction
}

func (p *repoPlan) add(kind, name, state, reason string) Item {
	item := Item{Kind: kind, Repository: p.repo.name, Name: name, State: state, Reason: reason}
	p.items = append(p.items, item)
	return item
}

// judgeRepo decides every item of one repository without changing anything.
func judgeRepo(ctx context.Context, ws *workspace.Workspace, r *repo, opts Options) *repoPlan {
	plan := &repoPlan{repo: r}
	trees, err := gitx.Worktrees(ctx, r.dir)
	if err != nil {
		plan.add(KindTree, r.name, StateBlocked, "could not list worktrees: "+gitx.Redact(err.Error()))
		return plan
	}
	for _, tree := range trees[1:] {
		plan.linkedPaths = append(plan.linkedPaths, tree.Path)
	}
	plan.judgeMainTree(ctx, ws, trees[0])

	targetRef, blocked := plan.landingRef(ctx, opts.Remote)
	occupied := map[string]bool{}
	if trees[0].Branch != "" {
		occupied[trees[0].Branch] = true
	}
	for _, tree := range trees[1:] {
		if !plan.judgeLinkedTree(ctx, ws, tree, targetRef, blocked, opts) && tree.Branch != "" {
			occupied[tree.Branch] = true
		}
	}
	plan.judgeBranches(ctx, targetRef, blocked, occupied, opts)
	if opts.Apply && !r.online {
		plan.blockEverything(r.offline)
	}
	return plan
}

// landingRef names the tracking ref work must reach, or why it cannot be used.
func (p *repoPlan) landingRef(ctx context.Context, remote string) (string, string) {
	remotes, err := gitx.RemoteNames(ctx, p.repo.dir)
	if err != nil {
		return "", "could not read remotes: " + gitx.Redact(err.Error())
	}
	if !contains(remotes, remote) {
		return "", "no remote named " + remote
	}
	ref := "refs/remotes/" + remote + "/" + p.repo.target
	if !gitx.HasRef(ctx, p.repo.dir, ref) {
		return "", "no " + remote + "/" + p.repo.target + " to judge landing against"
	}
	return ref, ""
}

// judgeMainTree reports the work in the main worktree; it is never removed.
func (p *repoPlan) judgeMainTree(ctx context.Context, ws *workspace.Workspace, tree gitx.Worktree) {
	name := displayPath(ws, p.repo.dir)
	if n, err := gitx.WorkingTreeEntries(ctx, p.repo.dir); err != nil {
		p.add(KindTree, name, StateBlocked, "could not read status: "+gitx.Redact(err.Error()))
	} else if n > 0 {
		p.add(KindTree, name, StateUnlanded, fmt.Sprintf("%d uncommitted or untracked paths", n))
	}
	if op := gitx.InterruptedOperation(p.repo.dir); op != "" {
		p.add(KindTree, name, StateUnlanded, "a "+op+" is in progress")
	}
	if n, err := gitx.StashCount(ctx, p.repo.dir); err != nil {
		p.add(KindStash, "stash", StateBlocked, "could not read stashes: "+gitx.Redact(err.Error()))
	} else if n > 0 {
		p.add(KindStash, "stash", StateUnlanded, fmt.Sprintf("%d stash entries", n))
	}
	if tree.Head == "" || !gitx.RevisionExists(ctx, p.repo.dir, "HEAD") {
		return
	}
	if n, err := gitx.UnpushedCommits(ctx, p.repo.dir); err != nil {
		p.add(KindCommits, "HEAD", StateBlocked, "could not count unpushed commits: "+gitx.Redact(err.Error()))
	} else if n > 0 {
		p.add(KindCommits, "HEAD", StateUnlanded, fmt.Sprintf("%d commits on no remote-tracking ref", n))
	}
}

// judgeLinkedTree reports one linked worktree and returns whether it would be
// removed, which frees its branch for judgement.
func (p *repoPlan) judgeLinkedTree(
	ctx context.Context, ws *workspace.Workspace, tree gitx.Worktree, targetRef, blocked string, opts Options,
) bool {
	name := displayPath(ws, tree.Path)
	if _, err := os.Stat(tree.Path); err != nil || tree.Prunable {
		p.add(KindWorktree, name, StateRetained, "its directory is missing; the registration is kept, never pruned")
		return false
	}
	switch {
	case tree.Bare:
		return false
	case p.protectedPath(tree.Path):
		p.add(KindWorktree, name, StateRetained, "it is the workspace root or a governed repository")
		return false
	case within(opts.WorkingDir, tree.Path):
		p.add(KindWorktree, name, StateRetained, "this command is running inside it")
		return false
	case tree.Locked:
		p.add(KindWorktree, name, StateRetained, "it is locked")
		return false
	}
	if n, err := gitx.WorkingTreeEntries(ctx, tree.Path); err != nil {
		p.add(KindWorktree, name, StateBlocked, "could not read status: "+gitx.Redact(err.Error()))
		return false
	} else if n > 0 {
		p.add(KindWorktree, name, StateUnlanded, fmt.Sprintf("%d uncommitted or untracked paths", n))
		return false
	}
	if op := gitx.InterruptedOperation(tree.Path); op != "" {
		p.add(KindWorktree, name, StateUnlanded, "a "+op+" is in progress")
		return false
	}
	if reason := hiddenFromStatus(ctx, tree.Path); reason != "" {
		p.add(KindWorktree, name, StateBlocked, reason)
		return false
	}
	if blocked != "" {
		p.add(KindWorktree, name, StateBlocked, blocked)
		return false
	}
	landed, err := gitx.IsAncestor(ctx, p.repo.dir, tree.Head, targetRef)
	if err != nil {
		p.add(KindWorktree, name, StateBlocked, "could not judge landing: "+gitx.Redact(err.Error()))
		return false
	}
	if !landed {
		p.add(KindWorktree, name, StateUnlanded, "its HEAD is not on "+shortRef(targetRef))
		return false
	}
	ignored, err := gitx.IgnoredFiles(ctx, tree.Path)
	if err != nil {
		p.add(KindWorktree, name, StateBlocked, "could not count ignored files: "+gitx.Redact(err.Error()))
		return false
	}
	if ignored > 0 && !opts.Data {
		p.add(KindWorktree, name, StateHeld, fmt.Sprintf("landed, but holds %d ignored files; --data removes them", ignored))
		return false
	}
	reason := "landed on " + shortRef(targetRef)
	if ignored > 0 {
		reason += fmt.Sprintf(", with %d ignored files", ignored)
	}
	item := p.add(KindWorktree, name, StateRemovable, reason)
	p.worktrees = append(p.worktrees, worktreeAction{item: item, path: tree.Path})
	return true
}

// hiddenFromStatus returns why the index keeps status from seeing every
// change in dir, or "". An edit under assume-unchanged or skip-worktree is
// invisible to the status check and to git's own refusal to remove a dirty
// tree, so nothing else here would stop its deletion.
func hiddenFromStatus(ctx context.Context, dir string) string {
	n, err := gitx.HiddenIndexEntries(ctx, dir)
	switch {
	case err != nil:
		return "could not read the index: " + gitx.Redact(err.Error())
	case n > 0:
		return fmt.Sprintf("its index hides %d paths from status (assume-unchanged or skip-worktree)", n)
	}
	return ""
}

func (p *repoPlan) protectedPath(dir string) bool {
	for _, governed := range p.repo.governed {
		if samePath(governed, dir) {
			return true
		}
	}
	return false
}

// judgeBranches reports every local branch that is neither protected nor
// checked out in a worktree that stays.
func (p *repoPlan) judgeBranches(ctx context.Context, targetRef, blocked string, occupied map[string]bool, opts Options) {
	branches, err := gitx.LocalBranches(ctx, p.repo.dir)
	if err != nil {
		p.add(KindBranch, "*", StateBlocked, "could not list branches: "+gitx.Redact(err.Error()))
		return
	}
	keep, patternErr := p.keepPatterns(ctx, opts.Remote)
	var fetchURL string
	var pushURLs []string
	var urlErr error
	if blocked == "" {
		fetchURL, pushURLs, urlErr = gitx.RemoteURLs(ctx, p.repo.dir, opts.Remote)
	}
	local := map[string]bool{}
	for _, b := range branches {
		local[b.Name] = true
		if occupied[b.Name] || kept(b.Name, keep) {
			continue
		}
		switch {
		case patternErr != "":
			p.add(KindBranch, b.Name, StateBlocked, patternErr)
			continue
		case blocked != "":
			p.add(KindBranch, b.Name, StateBlocked, blocked)
			continue
		}
		p.judgeBranch(ctx, b, targetRef, opts.Remote, remoteIdentity(fetchURL, pushURLs, urlErr))
	}
	p.countOrphanRemoteBranches(ctx, opts.Remote, local)
}

// remoteIdentity returns why a remote's branches cannot be deleted, or "".
func remoteIdentity(fetch string, push []string, err error) string {
	switch {
	case err != nil:
		return "could not read the remote's URLs"
	case len(push) != 1:
		return fmt.Sprintf("the remote has %d push URLs, so a deletion could reach another repository", len(push))
	case push[0] != fetch:
		return "the remote pushes somewhere other than it fetches from"
	}
	return ""
}

func (p *repoPlan) judgeBranch(ctx context.Context, b gitx.Branch, targetRef, remote, identity string) {
	landed, err := gitx.IsAncestor(ctx, p.repo.dir, b.Tip, targetRef)
	if err != nil {
		p.add(KindBranch, b.Name, StateBlocked, "could not judge landing: "+gitx.Redact(err.Error()))
		return
	}
	if !landed {
		p.add(KindBranch, b.Name, StateUnlanded, "not on "+shortRef(targetRef)+"; a squash or rebase does not count")
		return
	}
	tracksSame := b.UpstreamRemote == remote && b.UpstreamBranch == b.Name
	targetTip, err := gitx.Run(ctx, p.repo.dir, "rev-parse", "--verify", targetRef)
	if err != nil {
		p.add(KindBranch, b.Name, StateBlocked, "could not read "+shortRef(targetRef))
		return
	}
	if b.Tip == targetTip && !tracksSame {
		moves, err := gitx.ReflogCount(ctx, p.repo.dir, b.Name)
		if err != nil || moves <= 1 {
			p.add(KindBranch, b.Name, StateRetained, "level with "+shortRef(targetRef)+" and never moved, so it may be new")
			return
		}
	}
	action := branchAction{tip: b.Tip}
	if tracksSame {
		counterpart, reason := p.remoteCounterpart(ctx, b, remote, identity)
		if reason != "" {
			p.add(KindRemoteBranch, remote+"/"+b.Name, StateBlocked, reason)
			p.add(KindBranch, b.Name, StateBlocked, "its remote branch cannot be deleted, so it stays")
			return
		}
		action.remote = counterpart
	}
	action.item = p.add(KindBranch, b.Name, StateRemovable, "landed on "+shortRef(targetRef))
	p.branches = append(p.branches, action)
}

// remoteCounterpart decides whether the same-named branch on the remote goes
// too. It returns nil and no reason when the remote no longer has it.
func (p *repoPlan) remoteCounterpart(ctx context.Context, b gitx.Branch, remote, identity string) (*Item, string) {
	var tip string
	var exists bool
	if p.repo.live != nil {
		tip, exists = p.repo.live[b.Name]
	} else {
		ref := "refs/remotes/" + remote + "/" + b.Name
		if gitx.HasRef(ctx, p.repo.dir, ref) {
			out, err := gitx.Run(ctx, p.repo.dir, "rev-parse", "--verify", ref)
			if err != nil {
				return nil, "could not read " + remote + "/" + b.Name
			}
			tip, exists = out, true
		}
	}
	if !exists {
		return nil, ""
	}
	if identity != "" {
		return nil, identity
	}
	if tip != b.Tip {
		return nil, "the remote branch is at a different commit than the local one; it moved"
	}
	item := p.add(KindRemoteBranch, remote+"/"+b.Name, StateRemovable, "level with the local branch, which landed")
	return &item, ""
}

// countOrphanRemoteBranches reports, as coverage, remote branches with no
// local branch: clean never deletes those.
func (p *repoPlan) countOrphanRemoteBranches(ctx context.Context, remote string, local map[string]bool) {
	names := make([]string, 0, len(p.repo.live))
	if p.repo.live != nil {
		for name := range p.repo.live {
			names = append(names, name)
		}
	} else {
		out, err := gitx.Run(ctx, p.repo.dir, "for-each-ref", "--format=%(refname)", "refs/remotes/"+remote+"/")
		if err != nil {
			return
		}
		for _, line := range strings.Split(out, "\n") {
			name := strings.TrimPrefix(line, "refs/remotes/"+remote+"/")
			if line != "" && name != "HEAD" {
				names = append(names, name)
			}
		}
	}
	count := 0
	for _, name := range names {
		if !local[name] {
			count++
		}
	}
	if count > 0 {
		p.coverage = append(p.coverage, fmt.Sprintf("%s: %d branches on %s have no local branch and are never removed", p.repo.name, count, remote))
	}
}

// keepPatterns are every protected name: the target, the remote's default
// branch, the workspace default, the fixed list, and vat.cleanKeepBranch.
func (p *repoPlan) keepPatterns(ctx context.Context, remote string) ([]string, string) {
	keep := append([]string{p.repo.target}, alwaysKept...)
	if name, ok, err := gitx.RemoteDefaultBranch(ctx, p.repo.dir, remote); err == nil && ok {
		keep = append(keep, name)
	}
	keep = append(keep, p.repo.workspaceDefault)
	out, err := gitx.Run(ctx, p.repo.dir, "config", "--get-all", keepBranchKey)
	if err != nil && !isQuietNegative(err) {
		return keep, "could not read " + keepBranchKey
	}
	for _, pattern := range strings.Split(out, "\n") {
		if pattern == "" {
			continue
		}
		if _, err := path.Match(pattern, ""); err != nil {
			return keep, fmt.Sprintf("%s pattern %q is malformed, so no branch here is judged", keepBranchKey, pattern)
		}
		keep = append(keep, pattern)
	}
	return keep, ""
}

func kept(name string, patterns []string) bool {
	for _, pattern := range patterns {
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}

// blockEverything turns every planned removal into a blocked item: without a
// fresh answer from the remote nothing here is proven.
func (p *repoPlan) blockEverything(reason string) {
	for i, item := range p.items {
		if item.State == StateRemovable || item.State == StateHeld {
			p.items[i].State, p.items[i].Reason = StateBlocked, reason
		}
	}
	p.worktrees, p.branches = nil, nil
	p.coverage = append(p.coverage, p.repo.name+": "+reason)
}

// apply removes the planned worktrees, then branches, rechecking each first.
func (p *repoPlan) apply(ctx context.Context, opts Options) []Item {
	outcomes := make([]Item, 0, len(p.items))
	// A blocked judgement made with fresh refs outranks re-inspection, which
	// reads cached refs and could call the same item removable again.
	for _, item := range p.items {
		if item.State == StateBlocked {
			outcomes = append(outcomes, item)
		}
	}
	for _, action := range p.worktrees {
		outcomes = append(outcomes, p.removeWorktree(ctx, action, opts))
	}
	for _, action := range p.branches {
		outcomes = append(outcomes, p.removeBranch(ctx, action, opts.Remote)...)
	}
	return outcomes
}

func (p *repoPlan) removeWorktree(ctx context.Context, action worktreeAction, opts Options) Item {
	item := action.item
	if n, err := gitx.WorkingTreeEntries(ctx, action.path); err != nil || n > 0 {
		return withState(item, StateBlocked, "it changed after it was judged")
	}
	if reason := hiddenFromStatus(ctx, action.path); reason != "" {
		return withState(item, StateBlocked, reason)
	}
	// git deletes ignored files with the directory, without --force, so this
	// recheck is the only thing standing between them and removal.
	if n, err := gitx.IgnoredFiles(ctx, action.path); err != nil || (n > 0 && !opts.Data) {
		return withState(item, StateBlocked, "it changed after it was judged")
	}
	if err := gitx.RemoveWorktree(ctx, p.repo.dir, action.path); err != nil {
		return withState(item, StateFailed, gitx.Redact(err.Error()))
	}
	return withState(item, StateRemoved, item.Reason)
}

func (p *repoPlan) removeBranch(ctx context.Context, action branchAction, remote string) []Item {
	item := action.item
	trees, err := gitx.Worktrees(ctx, p.repo.dir)
	if err != nil {
		return []Item{withState(item, StateBlocked, "could not recheck worktrees")}
	}
	for _, tree := range trees {
		if tree.Branch == item.Name {
			return []Item{withState(item, StateBlocked, "it is checked out in "+tree.Path)}
		}
	}
	var out []Item
	if action.remote != nil {
		if err := gitx.DeleteRemoteBranch(ctx, p.repo.dir, remote, item.Name, action.tip); err != nil {
			return []Item{
				withState(*action.remote, StateBlocked, "the remote refused the deletion: "+firstLine(gitx.Redact(err.Error()))),
				withState(item, StateBlocked, "its remote branch was not deleted, so it stays"),
			}
		}
		out = append(out, withState(*action.remote, StateRemoved, action.remote.Reason))
	}
	if err := gitx.DeleteBranch(ctx, p.repo.dir, item.Name, action.tip); err != nil {
		return append(out, withState(item, StateFailed, firstLine(gitx.Redact(err.Error()))))
	}
	return append(out, withState(item, StateRemoved, item.Reason))
}

func withState(item Item, state, reason string) Item {
	item.State, item.Reason = state, reason
	return item
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func shortRef(ref string) string { return strings.TrimPrefix(ref, "refs/remotes/") }

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func isQuietNegative(err error) bool {
	var commandErr *gitx.CommandError
	return errors.As(err, &commandErr) && strings.TrimSpace(commandErr.Stderr) == ""
}

// samePath compares two paths after resolving whatever of them exists.
func samePath(a, b string) bool {
	return filepath.Clean(fsx.ResolveExisting(a)) == filepath.Clean(fsx.ResolveExisting(b))
}

// within reports whether target is dir or below it, by path segment.
func within(target, dir string) bool {
	if samePath(target, dir) {
		return true
	}
	return workspace.Contains(dir, target)
}

// displayPath names a path relative to the root, both sides resolved, so a
// temporary directory behind a symlink does not print as an absolute path.
func displayPath(ws *workspace.Workspace, dir string) string {
	rel, err := filepath.Rel(fsx.ResolveExisting(ws.Root), fsx.ResolveExisting(dir))
	if err != nil {
		return dir
	}
	return filepath.ToSlash(rel)
}
