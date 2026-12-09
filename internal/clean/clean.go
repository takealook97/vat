// Package clean removes what finished work left behind in a workspace: linked
// worktrees and local branches that landed, their remote counterparts, and the
// docker resources of the workspace's compose projects.
//
// It removes only what it has proven finished. Everything it cannot prove,
// because a ref is missing, a remote did not answer, a pattern is malformed or
// a resource cannot be placed inside the workspace, becomes a reported item and
// is never a removal. Landing means ancestry of the branch `vat ship` judges
// against (METHODOLOGY 7.1); a squash-merged branch has not landed.
//
// The judgement covers the repositories the workspace governs and the local
// docker engine. It says nothing about tags, reflog-only commits, submodules,
// other repositories, or the rest of the machine.
package clean

import (
	"context"
	"os"
	"sort"

	"github.com/takealook97/vat/internal/dockerx"
	"github.com/takealook97/vat/internal/gitx"
	"github.com/takealook97/vat/internal/workspace"
)

// Item kinds.
const (
	KindWorktree     = "worktree"
	KindBranch       = "branch"
	KindRemoteBranch = "remote-branch"
	KindStash        = "stash"
	KindCommits      = "commits"
	KindTree         = "tree"
)

// Item states.
const (
	StateRemovable = "removable"
	StateRemoved   = "removed"
	StateHeld      = "held"
	StateRetained  = "retained"
	StateUnlanded  = "unlanded"
	StateBlocked   = "blocked"
	StateFailed    = "failed"
)

// Options selects what a run may do.
type Options struct {
	Apply, Data bool
	Remote      string // default "origin"
	// WorkingDir is where the process runs; a worktree containing it is never
	// removed. Empty means the current directory.
	WorkingDir string
}

// Item is one thing clean judged.
type Item struct {
	Kind       string `json:"kind"`       // worktree | branch | remote-branch | stash | commits | tree | container | network | image | volume
	Repository string `json:"repository"` // "." for the root; "" for docker items
	Name       string `json:"name"`
	State      string `json:"state"` // removable | removed | held | retained | unlanded | blocked | failed
	Reason     string `json:"reason"`
}

// Report is everything one run found, in one piece.
type Report struct {
	Items    []Item   `json:"items"`
	Coverage []string `json:"coverage"`
}

// Clean reports whether nothing is left to remove, hold, land or settle.
func (r Report) Clean() bool {
	for _, item := range r.Items {
		switch item.State {
		case StateRemoved, StateRetained:
		default:
			return false
		}
	}
	return true
}

// Run judges the workspace and, with Apply, removes what it proved finished.
//
// Every git command it runs reads history as the objects record it, with no
// replacement objects and no inherited grafts or shallow file: each of them can
// make unpublished work look like an ancestor of a published commit.
func Run(ctx context.Context, ws *workspace.Workspace, docker dockerx.Client, opts Options) (Report, error) {
	ctx = gitx.ForLandingProof(ctx)
	if opts.Remote == "" {
		opts.Remote = "origin"
	}
	if opts.WorkingDir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return Report{}, err
		}
		opts.WorkingDir = cwd
	}
	report := Report{Items: []Item{}, Coverage: []string{}}
	repos, coverage := discover(ctx, ws)
	report.Coverage = append(report.Coverage, coverage...)

	// Fetch before judging, so --apply decides on what the remote holds now.
	if opts.Apply {
		for _, repo := range repos {
			repo.goOnline(ctx, opts.Remote)
		}
	}
	plans := make([]*repoPlan, 0, len(repos))
	var linked []string
	for _, repo := range repos {
		plan := judgeRepo(ctx, ws, repo, opts)
		plans = append(plans, plan)
		linked = append(linked, plan.linkedPaths...)
	}
	dock := judgeDocker(ctx, ws, docker, linked, opts)

	if !opts.Apply {
		for _, plan := range plans {
			report.Items = append(report.Items, plan.items...)
			report.Coverage = append(report.Coverage, plan.coverage...)
		}
		report.Items = append(report.Items, dock.items...)
		report.Coverage = append(report.Coverage, dock.coverage...)
		return report, nil
	}

	// Docker first: a container can hold a worktree's files open.
	outcomes := dock.apply(ctx, docker, opts)
	for _, plan := range plans {
		outcomes = append(outcomes, plan.apply(ctx, opts)...)
	}

	// Inspect again, without fetching, so the report describes what is left.
	after, err := Run(ctx, ws, docker, Options{Data: opts.Data, Remote: opts.Remote, WorkingDir: opts.WorkingDir})
	if err != nil {
		return Report{}, err
	}
	after.Items = merge(after.Items, outcomes)
	for _, plan := range plans {
		after.Coverage = appendNew(after.Coverage, plan.coverage...)
	}
	return after, nil
}

// merge lets what apply did replace what re-inspection saw of the same thing.
func merge(seen, outcomes []Item) []Item {
	key := func(i Item) string { return i.Kind + "\x00" + i.Repository + "\x00" + i.Name }
	byKey := map[string]Item{}
	order := make([]string, 0, len(seen)+len(outcomes))
	for _, list := range [][]Item{seen, outcomes} {
		for _, item := range list {
			k := key(item)
			if _, ok := byKey[k]; !ok {
				order = append(order, k)
			}
			byKey[k] = item
		}
	}
	out := make([]Item, 0, len(order))
	for _, k := range order {
		out = append(out, byKey[k])
	}
	sort.SliceStable(out, func(a, b int) bool { return rank(out[a]) < rank(out[b]) })
	return out
}

// rank keeps git items before docker items, as the plan prints them.
func rank(item Item) int {
	if item.Repository == "" {
		return 1
	}
	return 0
}

func appendNew(list []string, values ...string) []string {
	seen := map[string]bool{}
	for _, v := range list {
		seen[v] = true
	}
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			list = append(list, v)
		}
	}
	return list
}
