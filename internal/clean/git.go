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
// daily use even when strictly behind the target. They are compared without
// regard to case, since `Main` on a case-insensitive file system is `main`,
// and keptPrefix protects every name below it at any depth.
var alwaysKept = []string{"main", "master", "dev", "develop", "staging", "production", "release"}

const keptPrefix = "release/"

// keepBranchKey is the repeatable clone-local config key naming more branches
// to keep. Git config, not the manifest: a v0.8 binary rejects unknown keys.
const keepBranchKey = "vat.cleanKeepBranch"

// repo is one inspected repository.
type repo struct {
	name string // "." for the root
	dir  string
	// sharers are every inspected entry with this git common directory: the
	// first one found, then those inspected once through it.
	sharers []sharer
	// targets are the distinct landing branches of the sharers, the one whose
	// directory is the main worktree first. Set by judgeRepo.
	targets []string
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

// sharer is one participant whose working tree uses a repository.
type sharer struct {
	dir, branch string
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
	seen := map[string]*repo{}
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
			// Its branch stays protected and judged: inspecting the directory
			// once must not drop what this participant ships from.
			first.sharers = append(first.sharers, sharer{dir: target.Dir, branch: target.Branch})
			coverage = append(coverage, fmt.Sprintf("%s: shares its git directory with %s, inspected once", name, first.name))
			continue
		}
		r := &repo{
			name: name, dir: target.Dir, governed: governed,
			sharers:          []sharer{{dir: target.Dir, branch: target.Branch}},
			workspaceDefault: ws.Manifest.Workspace.DefaultBranch,
		}
		seen[common] = r
		repos = append(repos, r)
	}
	return repos, coverage
}

// goOnline fetches without pruning and reads the live branch tips. It does
// not fetch at all when a configured refspec would write outside the
// remote's tracking namespace.
func (r *repo) goOnline(ctx context.Context, remote string) {
	if reason := lazyFetching(ctx, r.dir); reason != "" {
		r.offline = reason
		return
	}
	if reason := unsafeRefspecs(ctx, r.dir, remote); reason != "" {
		r.offline = reason
		return
	}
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

// unsafeRefspecs returns why fetching remote could rewrite something other
// than its own tracking refs, or "". A fetch follows the configured refspecs
// before clean has read a single branch tip, so a refspec writing to
// refs/heads/ would move a local branch onto the remote's commit and let it be
// deleted as landed. The reason names the key, never the value.
func unsafeRefspecs(ctx context.Context, dir, remote string) string {
	key := "remote." + remote + ".fetch"
	specs, err := gitx.FetchRefspecs(ctx, dir, remote)
	if err != nil {
		return "could not read " + key + ", so nothing was fetched or removed"
	}
	for _, spec := range specs {
		if !tracksOnly(spec, remote) {
			return key + " writes outside refs/remotes/" + remote + "/, so nothing was fetched or removed"
		}
	}
	return ""
}

// tracksOnly reports whether a fetch refspec writes nowhere, or only under
// refs/remotes/<remote>/.
func tracksOnly(spec, remote string) bool {
	if strings.HasPrefix(spec, "^") {
		return true
	}
	_, dst, ok := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
	if !ok || dst == "" {
		return true
	}
	prefix := "refs/remotes/" + remote + "/"
	return strings.HasPrefix(dst, prefix) && len(dst) > len(prefix) && !strings.Contains(dst, "..")
}

// grafted returns why the repository's history cannot be trusted, or "". A
// grafts file rewrites parents for every reader, and unlike replacement
// objects no environment variable turns it off.
func grafted(ctx context.Context, dir string) string {
	common, err := gitx.CommonDir(ctx, dir)
	if err != nil {
		return "could not read the git directory: " + gitx.Redact(err.Error())
	}
	info, err := os.Stat(filepath.Join(common, "info", "grafts"))
	switch {
	case err == nil && info.Size() > 0:
		return "a grafts file rewrites its history, so nothing here is judged landed"
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return "could not read the grafts file"
	}
	return ""
}

// lazyFetching returns why a lookup in the repository could fetch, or "".
// Every command clean runs asks git not to fetch lazily; the configuration is
// read as well because a git too old to know that variable fetches anyway.
//
// It is read in the main worktree and in every linked one: with
// extensions.worktreeConfig a worktree can carry its own setting, and a
// status read or a removal check in that worktree would follow it.
func lazyFetching(ctx context.Context, dir string) string {
	const unread = "could not read whether it is a partial clone, so nothing here was judged or fetched"
	dirs := []string{dir}
	trees, err := gitx.Worktrees(ctx, dir)
	if err != nil {
		return unread
	}
	for _, tree := range trees {
		// A missing directory carries no configuration of its own to read.
		if tree.Bare || tree.Prunable {
			continue
		}
		if _, statErr := os.Stat(tree.Path); statErr != nil {
			continue
		}
		dirs = append(dirs, tree.Path)
	}
	const partialReason = "it is a partial clone, where a lookup could fetch from the remote, so nothing here was judged or fetched"
	for _, d := range dirs {
		partial, err := gitx.PartialClone(ctx, d)
		switch {
		case err != nil:
			return unread
		case partial:
			return partialReason
		}
	}
	// A worktree moved by hand is no longer where its registration says, but
	// its configuration file stays in the common directory and the moved
	// checkout still follows it.
	files, err := worktreeConfigFiles(ctx, dir)
	if err != nil {
		return unread
	}
	for _, file := range files {
		partial, err := gitx.PartialCloneFile(ctx, dir, file)
		switch {
		case err != nil:
			return unread
		case partial:
			return partialReason
		}
	}
	return ""
}

// worktreeConfigFiles lists the worktree configuration files of the
// repository that exist: the main worktree's and every linked one's.
func worktreeConfigFiles(ctx context.Context, dir string) ([]string, error) {
	common, err := gitx.CommonDir(ctx, dir)
	if err != nil {
		return nil, err
	}
	files := []string{filepath.Join(common, "config.worktree")}
	// A directory listing, not a glob: a common directory whose path holds [,
	// * or ? would match nothing as a pattern and hide a partial clone.
	entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if errors.Is(err, os.ErrNotExist) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		files = append(files, filepath.Join(common, "worktrees", entry.Name(), "config.worktree"))
	}
	return files, nil
}

// landing is what work must reach to count as landed.
type landing struct {
	// revs are the commits or refs work must be an ancestor of, every one.
	revs []string
	// name is how a reason calls them, such as origin/main.
	name string
}

// landed reports whether tip is an ancestor of every landing revision.
func (l landing) landed(ctx context.Context, dir, tip string) (bool, error) {
	for _, rev := range l.revs {
		ok, err := gitx.IsAncestor(ctx, dir, tip, rev)
		if err != nil || !ok {
			return false, err
		}
	}
	return len(l.revs) > 0, nil
}

// worktreeAction and branchAction are what apply does, decided by the plan.
type worktreeAction struct {
	item Item
	path string
	// head is the commit the landing proof was made for.
	head string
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
	if reason := lazyFetching(ctx, r.dir); reason != "" {
		plan.blockUnread(ctx, ws, reason)
		return plan
	}
	trees, err := gitx.Worktrees(ctx, r.dir)
	if err != nil {
		plan.add(KindTree, r.name, StateBlocked, "could not list worktrees: "+gitx.Redact(err.Error()))
		return plan
	}
	for _, tree := range trees[1:] {
		plan.linkedPaths = append(plan.linkedPaths, tree.Path)
	}
	r.targets = ownerFirst(r.sharers, trees[0].Path)
	plan.judgeMainTree(ctx, ws, trees[0])

	target, blocked := plan.landingRef(ctx, opts)
	occupied := map[string]bool{}
	if trees[0].Branch != "" {
		occupied[trees[0].Branch] = true
	}
	for _, tree := range trees[1:] {
		if !plan.judgeLinkedTree(ctx, ws, tree, target, blocked, opts) && tree.Branch != "" {
			occupied[tree.Branch] = true
		}
	}
	plan.judgeBranches(ctx, target, blocked, occupied, opts)
	if opts.Apply && !r.online {
		plan.blockEverything(r.offline)
	}
	return plan
}

// blockUnread lists the repository's trees and branches as blocked without
// judging any of them. Listing reads only refs and worktree registrations; a
// judgement reads objects, and in a partial clone a missing object is fetched.
func (p *repoPlan) blockUnread(ctx context.Context, ws *workspace.Workspace, reason string) {
	p.add(KindTree, displayPath(ws, p.repo.dir), StateBlocked, reason)
	if trees, err := gitx.Worktrees(ctx, p.repo.dir); err == nil {
		for _, tree := range trees[1:] {
			p.linkedPaths = append(p.linkedPaths, tree.Path)
			p.add(KindWorktree, displayPath(ws, tree.Path), StateBlocked, reason)
		}
	}
	if branches, err := gitx.LocalBranches(ctx, p.repo.dir); err == nil {
		for _, b := range branches {
			p.add(KindBranch, b.Name, StateBlocked, reason)
		}
	}
	// A stash is never removed, but a report without it would read as if
	// there were none.
	if has, err := gitx.HasStash(ctx, p.repo.dir); err == nil && has {
		p.add(KindStash, "stash", StateBlocked, reason)
	}
	p.coverage = append(p.coverage, p.repo.name+": "+reason)
}

// ownerFirst returns the sharers' distinct branches, the one whose directory is
// the main worktree first: that is the target landing is named by, and when
// the sharers disagree work must have reached every one of them.
func ownerFirst(sharers []sharer, mainTree string) []string {
	ordered := make([]sharer, 0, len(sharers))
	for _, s := range sharers {
		if samePath(s.dir, mainTree) {
			ordered = append([]sharer{s}, ordered...)
		} else {
			ordered = append(ordered, s)
		}
	}
	targets := make([]string, 0, len(ordered))
	for _, s := range ordered {
		if !contains(targets, s.branch) {
			targets = append(targets, s.branch)
		}
	}
	return targets
}

// landingRef names what work must reach, or why nothing can be judged.
//
// A plan reads the cached tracking ref. --apply instead uses the commit the
// remote reported in this run: a tracking ref survives the branch's deletion
// on the server, and a refspec may never update it, so it can name history
// that no live branch holds.
func (p *repoPlan) landingRef(ctx context.Context, opts Options) (landing, string) {
	remote := opts.Remote
	remotes, err := gitx.RemoteNames(ctx, p.repo.dir)
	if err != nil {
		return landing{}, "could not read remotes: " + gitx.Redact(err.Error())
	}
	if !contains(remotes, remote) {
		return landing{}, "no remote named " + remote
	}
	if reason := unsafeRefspecs(ctx, p.repo.dir, remote); reason != "" {
		return landing{}, reason
	}
	if reason := grafted(ctx, p.repo.dir); reason != "" {
		return landing{}, reason
	}
	if opts.Apply && !p.repo.online {
		return landing{}, p.repo.offline
	}
	target := landing{revs: make([]string, 0, len(p.repo.targets))}
	names := make([]string, 0, len(p.repo.targets))
	for _, branch := range p.repo.targets {
		rev, reason := p.landingRev(ctx, remote, branch, opts.Apply)
		if reason != "" {
			return landing{}, reason
		}
		target.revs = append(target.revs, rev)
		names = append(names, remote+"/"+branch)
	}
	target.name = strings.Join(names, " and ")
	return target, ""
}

// landingRev is the revision one target branch names: the live commit under
// --apply, the cached tracking ref in a plan.
func (p *repoPlan) landingRev(ctx context.Context, remote, branch string, apply bool) (string, string) {
	name := remote + "/" + branch
	if apply {
		tip, ok := p.repo.live[branch]
		switch {
		case !ok:
			return "", name + " is not on the remote, so nothing here is judged landed"
		case !gitx.HasCommit(ctx, p.repo.dir, tip):
			return "", "the commit the remote reports for " + name +
				" is not here after the fetch; the remote moved during the run or the fetch does not cover it"
		}
		return tip, ""
	}
	ref := "refs/remotes/" + name
	if !gitx.HasRef(ctx, p.repo.dir, ref) {
		return "", "no " + name + " to judge landing against"
	}
	return ref, ""
}

// judgeMainTree reports the work in the main worktree; it is never removed.
func (p *repoPlan) judgeMainTree(ctx context.Context, ws *workspace.Workspace, tree gitx.Worktree) {
	p.judgeKeptTree(ctx, KindTree, "HEAD", displayPath(ws, p.repo.dir), p.repo.dir, tree.Head, true)
}

// judgeKeptTree reports the unfinished work in a working tree clean never
// removes: uncommitted or untracked paths, an operation in progress, and
// commits of its HEAD on no remote-tracking ref. Its HEAD is not held to the
// landing target, because a governed repository sits on whatever branch its
// manifest entry names. Stashes live in the common directory, so only the main
// tree counts them; a linked tree counting them again would report one stash
// twice.
func (p *repoPlan) judgeKeptTree(ctx context.Context, kind, commits, name, dir, head string, stashes bool) {
	if n, err := gitx.WorkingTreeEntries(ctx, dir); err != nil {
		p.add(kind, name, StateBlocked, "could not read status: "+gitx.Redact(err.Error()))
	} else if n > 0 {
		p.add(kind, name, StateUnlanded, fmt.Sprintf("%d uncommitted or untracked paths", n))
	}
	if op := gitx.InterruptedOperation(dir); op != "" {
		p.add(kind, name, StateUnlanded, "a "+op+" is in progress")
	}
	if stashes {
		if n, err := gitx.StashCount(ctx, dir); err != nil {
			p.add(KindStash, "stash", StateBlocked, "could not read stashes: "+gitx.Redact(err.Error()))
		} else if n > 0 {
			p.add(KindStash, "stash", StateUnlanded, fmt.Sprintf("%d stash entries", n))
		}
	}
	if head == "" || !gitx.RevisionExists(ctx, dir, "HEAD") {
		return
	}
	if n, err := gitx.UnpushedCommits(ctx, dir); err != nil {
		p.add(KindCommits, commits, StateBlocked, "could not count unpushed commits: "+gitx.Redact(err.Error()))
	} else if n > 0 {
		p.add(KindCommits, commits, StateUnlanded, fmt.Sprintf("%d commits on no remote-tracking ref", n))
	}
}

// judgeLinkedTree reports one linked worktree and returns whether it would be
// removed, which frees its branch for judgement.
func (p *repoPlan) judgeLinkedTree(
	ctx context.Context, ws *workspace.Workspace, tree gitx.Worktree, target landing, blocked string, opts Options,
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
		// A governed repository's tree holds the same work whether git made it
		// a main or a linked worktree; returning here unread let a dirty one
		// pass. Its work is a tree item, as the main tree's is, so apply's
		// merge by kind and name keeps it beside the retained line. It is
		// still never removed and never unlocked.
		p.judgeKeptTree(ctx, KindTree, name, name, tree.Path, tree.Head, false)
		p.add(KindWorktree, name, StateRetained, "it is the workspace root or a governed repository")
		return false
	case within(opts.WorkingDir, tree.Path):
		p.add(KindWorktree, name, StateRetained, "this command is running inside it")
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
	landed, err := target.landed(ctx, p.repo.dir, tree.Head)
	if err != nil {
		p.add(KindWorktree, name, StateBlocked, "could not judge landing: "+gitx.Redact(err.Error()))
		return false
	}
	if !landed {
		p.add(KindWorktree, name, StateUnlanded, "its HEAD is not on "+target.name)
		return false
	}
	// A lock says keep the directory, not that its work is finished, so it is
	// judged like any other tree and only then kept. Never unlocked.
	if tree.Locked {
		p.add(KindWorktree, name, StateRetained, "it is locked")
		return false
	}
	ignored, err := gitx.IgnoredFiles(ctx, tree.Path)
	if err != nil {
		p.add(KindWorktree, name, StateBlocked, "could not count ignored files: "+gitx.Redact(err.Error()))
		return false
	}
	if ignored > 0 {
		if reason := nestedRepository(ctx, tree.Path); reason != "" {
			p.add(KindWorktree, name, StateHeld, reason)
			return false
		}
	}
	if ignored > 0 && !opts.Data {
		p.add(KindWorktree, name, StateHeld, fmt.Sprintf("landed, but holds %d ignored files; --data removes them", ignored))
		return false
	}
	reason := "landed on " + target.name
	if ignored > 0 {
		reason += fmt.Sprintf(", with %d ignored files", ignored)
	}
	item := p.add(KindWorktree, name, StateRemovable, reason)
	p.worktrees = append(p.worktrees, worktreeAction{item: item, path: tree.Path, head: tree.Head})
	return true
}

// nestedRepository returns why a tree's ignored content must not be deleted,
// or "". --data consents to losing ignored files, not another repository whose
// objects may be the only copy of its commits.
func nestedRepository(ctx context.Context, dir string) string {
	found, err := gitx.IgnoredRepository(ctx, dir)
	switch {
	case err != nil:
		return "could not inspect its ignored paths, so they are kept"
	case found:
		return "an ignored path holds another repository; clean never deletes one"
	}
	return ""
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
func (p *repoPlan) judgeBranches(ctx context.Context, target landing, blocked string, occupied map[string]bool, opts Options) {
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
	graft := grafted(ctx, p.repo.dir)
	local := map[string]bool{}
	for _, b := range branches {
		local[b.Name] = true
		if occupied[b.Name] {
			continue
		}
		if kept(b.Name, keep) {
			p.reportProtected(ctx, b, target, blocked, graft)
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
		p.judgeBranch(ctx, b, target, opts.Remote, remoteIdentity(fetchURL, pushURLs, urlErr))
	}
	p.countOrphanRemoteBranches(ctx, opts.Remote, local)
}

// reportProtected lists what a reader must know about a protected branch that
// no kept worktree occupies. The branch is never removed, so the order is
// about what clean says, not what it does.
//
// A grafts file comes first: it changes what a revision walk sees, so the
// count below could be made to read zero. A landed tip comes next: it was
// reported as retained before the count existed, and that result must not
// change because of a new git call. Otherwise the commits on no remote-tracking
// ref are counted, even when landing is blocked: the count needs only local
// refs, and an unreachable target must not hide work that only this machine
// has. A pushed branch that has not landed is not listed: a protected name is
// long-lived by design, and listing it would fail every workspace that keeps an
// integration branch.
func (p *repoPlan) reportProtected(ctx context.Context, b gitx.Branch, target landing, blocked, graft string) {
	if graft != "" {
		p.add(KindBranch, b.Name, StateBlocked, graft)
		return
	}
	if blocked == "" {
		if landed, err := target.landed(ctx, p.repo.dir, b.Tip); err == nil && landed {
			p.add(KindBranch, b.Name, StateRetained, "it is protected")
			return
		}
	}
	n, err := gitx.UnpushedCommitsAt(ctx, p.repo.dir, b.Tip)
	switch {
	case err != nil:
		p.add(KindBranch, b.Name, StateBlocked, "could not count unpushed commits: "+gitx.Redact(err.Error()))
	case n > 0:
		p.add(KindBranch, b.Name, StateUnlanded, fmt.Sprintf("%d commits on no remote-tracking ref", n))
	}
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

func (p *repoPlan) judgeBranch(ctx context.Context, b gitx.Branch, target landing, remote, identity string) {
	landed, err := target.landed(ctx, p.repo.dir, b.Tip)
	if err != nil {
		p.add(KindBranch, b.Name, StateBlocked, "could not judge landing: "+gitx.Redact(err.Error()))
		return
	}
	if !landed {
		p.add(KindBranch, b.Name, StateUnlanded, "not on "+target.name+"; a squash or rebase does not count")
		return
	}
	tracksSame := b.UpstreamRemote == remote && b.UpstreamBranch == b.Name
	targetTip, err := gitx.Run(ctx, p.repo.dir, "rev-parse", "--verify", target.revs[0]+"^{commit}")
	if err != nil {
		p.add(KindBranch, b.Name, StateBlocked, "could not read "+target.name)
		return
	}
	if b.Tip == targetTip && !tracksSame {
		moves, err := gitx.ReflogCount(ctx, p.repo.dir, b.Name)
		if err != nil || moves <= 1 {
			p.add(KindBranch, b.Name, StateRetained, "level with "+target.name+" and never moved, so it may be new")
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
	action.item = p.add(KindBranch, b.Name, StateRemovable, "landed on "+target.name)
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
	keep := append([]string{}, p.repo.targets...)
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
	lower := strings.ToLower(name)
	if contains(alwaysKept, lower) || strings.HasPrefix(lower, keptPrefix) {
		return true
	}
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
	// A judgement made against what the remote answered outranks
	// re-inspection, which reads cached refs and could call the same item
	// removable again.
	for _, item := range p.items {
		if item.State != StateRemovable {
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
	} else if n > 0 {
		if reason := nestedRepository(ctx, action.path); reason != "" {
			return withState(item, StateHeld, reason)
		}
	}
	// A clean tree can still have moved to a commit that never landed, and git
	// removes a clean detached tree without a word. Read last, so the window
	// before the removal is as short as this side can make it.
	if head, err := gitx.Run(ctx, action.path, "rev-parse", "--verify", "HEAD"); err != nil || head != action.head {
		return withState(item, StateBlocked, "its HEAD changed since it was inspected")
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
