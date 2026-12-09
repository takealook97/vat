package cli

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/takealook97/vat/internal/clean"
	"github.com/takealook97/vat/internal/dockerx"
	"github.com/takealook97/vat/internal/ui"
)

// remoteName is what --remote may be: a plain remote name. A URL, a path or
// an option-shaped value is refused before anything runs, and never echoed,
// because a URL can carry a credential.
var remoteName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// newDockerClient is replaced in tests, which never reach a real engine.
var newDockerClient = dockerx.New

func cleanCommand() *Command {
	return &Command{
		Name:    "clean",
		Summary: "Remove what finished work left behind",
		Usage:   "vat clean [--apply] [--data] [--remote <name>]",
		Long: `Judge every worktree, branch and stash in the workspace's repositories, and
the docker resources of its compose projects, then remove what is proven
finished.

Without --apply nothing is written and nothing is fetched: the plan is from the
refs last fetched. --apply fetches each repository's remote first (never
pruning), then removes landed linked worktrees, landed local branches and their
remote counterparts, and the containers, networks and images of compose
projects wholly inside the workspace on a local engine.

--data also removes ignored files inside removed worktrees and the projects'
volumes. That is not recoverable.

Landed means an ancestor of <remote>/<branch the repository ships from>. An
unpushed commit, an unmerged branch, a stash and a dirty tree are listed and
left, and clean exits 1 until they land. A protected branch that is pushed but
not merged is not listed.`,
		Examples: []string{
			"vat clean",
			"vat clean --apply",
			"vat clean --apply --data",
		},
		Run: runClean,
	}
}

func runClean(ctx context.Context, env *Env, args []string) error {
	set := newFlagSet("clean")
	apply := set.Bool("apply", false, "fetch, then remove what is proven finished")
	data := set.Bool("data", false, "with --apply, also remove ignored files in removed worktrees and project volumes")
	remote := set.String("remote", "origin", "remote whose branches count as landed")
	if err := parseFlags(set, args); err != nil {
		return err
	}
	if !remoteName.MatchString(*remote) {
		return usageErrorf("--remote takes the name of a configured remote")
	}
	if set.NArg() > 0 {
		return usageErrorf("clean takes no arguments")
	}
	if *data && !*apply {
		return usageErrorf("--data needs --apply")
	}
	ws, err := env.Workspace()
	if err != nil {
		return err
	}
	report, err := clean.Run(ctx, ws, newDockerClient(), clean.Options{
		Apply: *apply, Data: *data, Remote: *remote, WorkingDir: env.Cwd,
	})
	if err != nil {
		return err
	}
	if env.JSON {
		if err := emitJSON(env, report); err != nil {
			return err
		}
	} else {
		renderClean(env, report, *apply, *remote)
	}
	if !report.Clean() {
		return findingsErrorf("")
	}
	return nil
}

func renderClean(env *Env, report clean.Report, apply bool, remote string) {
	if apply {
		env.Printer.Println("Applied: fetched " + remote + ", removed what was proven finished, then inspected again.")
	} else {
		env.Printer.Println("Plan from the refs last fetched; nothing was changed. --apply fetches first, then removes.")
	}
	group := "\x00"
	for _, item := range report.Items {
		heading := item.Repository
		if heading == "" {
			heading = "docker"
		}
		if heading != group {
			env.Printer.Heading(heading)
			group = heading
		}
		env.Printer.Status(cleanLevel(item.State), item.Kind+" "+item.Name, item.State+": "+item.Reason)
	}
	for _, line := range report.Coverage {
		env.Printer.Status(ui.LevelSkip, "coverage", line)
	}
	env.Printer.Println(cleanCounts(report))
}

func cleanLevel(state string) ui.Level {
	switch state {
	case clean.StateRemoved, clean.StateRetained:
		return ui.LevelOK
	case clean.StateRemovable, clean.StateHeld:
		return ui.LevelWarn
	}
	return ui.LevelFail
}

func cleanCounts(report clean.Report) string {
	states := []string{
		clean.StateRemovable, clean.StateRemoved, clean.StateHeld, clean.StateRetained,
		clean.StateUnlanded, clean.StateBlocked, clean.StateFailed,
	}
	counts := map[string]int{}
	for _, item := range report.Items {
		counts[item.State]++
	}
	parts := make([]string, 0, len(states))
	for _, state := range states {
		parts = append(parts, fmt.Sprintf("%d %s", counts[state], state))
	}
	return strings.Join(parts, ", ")
}
