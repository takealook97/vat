package cli

import (
	"context"
	"strings"

	"github.com/takealook97/vat/internal/gitx"
	"github.com/takealook97/vat/internal/hooks"
	"github.com/takealook97/vat/internal/ui"
)

func hooksCommand() *Command {
	return &Command{
		Name:    "hooks",
		Summary: "Opt this clone in to running vat repair after a merge",
		Usage:   "vat hooks <install|check|remove>",
		Long: `Install, check, or remove the one git hook vat manages.

The hook is a post-merge hook that runs vat repair --quiet --keep-requires. It is
written only into this clone's private hooks directory, which no commit carries,
and only when no post-merge hook is there already. When core.hooksPath points at
a tracked, global, or other directory, vat writes nothing there and prints the
block to add by hand. The opt-in is a local git config key, so it covers this
clone and its linked worktrees, which share one hooks directory and one config.`,
		Subcommands: []*Command{
			{
				Name:    "install",
				Summary: "Opt this clone in and install the post-merge hook where vat may",
				Usage:   "vat hooks install [--tracked-hooks]",
				Long: `Set vat.hooks=managed in this clone's local config and write the post-merge
hook into its private hooks directory. An existing hook is never changed: the
block to add is printed instead.

--tracked-hooks also sets core.hooksPath=.githooks in the root and in each
cloned repository that tracks a .githooks directory and has no core.hooksPath
at any scope. That enables every hook the repository tracks there, now and
later.

No Claude Code settings file is written; the SessionStart fragment is printed.`,
				Examples: []string{"vat hooks install", "vat hooks install --tracked-hooks"},
				Run:      runHooksInstall,
			},
			{
				Name:    "check",
				Summary: "Report whether the hook vat installed is still in place",
				Usage:   "vat hooks check",
				Long:    "Report each piece install sets up. Writes nothing. A clone that never opted in gets one line and exit 0.",
				Run:     runHooksAction("check", hooks.Check),
			},
			{
				Name:    "remove",
				Summary: "Undo install where nobody changed what it wrote",
				Usage:   "vat hooks remove",
				Long: `Unset vat.hooks, delete the private post-merge hook only when it is byte for
byte the one vat wrote, and unset core.hooksPath only where vat set it and it
is still .githooks. Anything edited is reported and left.`,
				Run: runHooksAction("remove", hooks.Remove),
			},
		},
	}
}

func runHooksInstall(ctx context.Context, env *Env, args []string) error {
	set := newFlagSet("hooks install")
	tracked := set.Bool("tracked-hooks", false, "also enable each repository's tracked .githooks directory")
	if err := parseFlags(set, args); err != nil {
		return err
	}
	if set.NArg() > 0 {
		return usageErrorf("hooks install takes no arguments")
	}
	opts, err := hooksOptions(env)
	if err != nil {
		return err
	}
	opts.TrackedHooks = *tracked
	report, err := hooks.Install(ctx, opts)
	if err != nil {
		return err
	}
	return renderHooks(env, report)
}

func runHooksAction(name string, action func(context.Context, hooks.Options) (hooks.Report, error)) func(context.Context, *Env, []string) error {
	return func(ctx context.Context, env *Env, args []string) error {
		set := newFlagSet("hooks " + name)
		if err := parseFlags(set, args); err != nil {
			return err
		}
		if set.NArg() > 0 {
			return usageErrorf("hooks %s takes no arguments", name)
		}
		opts, err := hooksOptions(env)
		if err != nil {
			return err
		}
		report, err := action(ctx, opts)
		if err != nil {
			return err
		}
		return renderHooks(env, report)
	}
}

func hooksOptions(env *Env) (hooks.Options, error) {
	ws, err := env.Workspace()
	if err != nil {
		return hooks.Options{}, err
	}
	if !gitx.IsRepository(ws.Root) {
		return hooks.Options{}, findingsErrorf("the workspace root %s is not a git repository, so it has no hooks", ws.Root)
	}
	return hooks.ForWorkspace(ws), nil
}

func renderHooks(env *Env, report hooks.Report) error {
	if env.JSON {
		if err := emitJSON(env, report); err != nil {
			return err
		}
	} else {
		for _, item := range report.Items {
			env.Printer.Status(hooksLevel(item.Level), item.Repository+" "+item.Subject, item.Detail)
		}
		if report.Snippet != "" {
			env.Printer.Println("")
			env.Printer.Println(strings.TrimRight(report.Snippet, "\n"))
		}
		if report.SessionStart != "" {
			env.Printer.Println("")
			env.Printer.Println("Claude Code: vat writes no settings file. To repair at session start, add:")
			env.Printer.Println(report.SessionStart)
		}
	}
	if report.Warnings() > 0 {
		return findingsErrorf("")
	}
	return nil
}

func hooksLevel(level string) ui.Level {
	switch level {
	case hooks.LevelWarn:
		return ui.LevelWarn
	case hooks.LevelInfo:
		return ui.LevelInfo
	default:
		return ui.LevelOK
	}
}
