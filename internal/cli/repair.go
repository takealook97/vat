package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/repair"
	"github.com/takealook97/vat/internal/ui"
	"github.com/takealook97/vat/internal/workspace"
)

func repairCommand() *Command {
	return &Command{
		Name:    "repair",
		Summary: "Run every repair that needs no judgement",
		Usage:   "vat repair [--check] [--keep-requires]",
		Long: `Bring the workspace to what this vat would write, in one command.

The steps, in order: adopt this vat's minor line in requires.vat, demote claims
past their window (brain sweep), archive finished records (brain archive),
rewrite the managed .gitignore region, render the harness, and rebuild the
brain projections. Each writes only when the bytes differ, so a second run
changes nothing.

requires.vat is widened only from the form >=A <B, only when B starts the
running minor line, and only its upper bound. --keep-requires leaves it alone;
a vat past the range then writes nothing at all.

--check writes nothing and exits 1 when any step has work. Repair never stages,
commits, or pushes: review what it changed and commit it.`,
		Examples: []string{
			"vat repair --check",
			"vat repair",
		},
		Run: runRepair,
	}
}

func runRepair(ctx context.Context, env *Env, args []string) error {
	set := newFlagSet("repair")
	check := set.Bool("check", false, "report what would change and write nothing")
	keep := set.Bool("keep-requires", false, "never change requires.vat")
	if err := parseFlags(set, args); err != nil {
		return err
	}
	if set.NArg() > 0 {
		return usageErrorf("repair takes no arguments")
	}
	ws, err := env.repairWorkspace()
	if err != nil {
		return err
	}
	in := repair.Input{Workspace: ws, Now: env.Now, Version: env.version()}
	opts := repair.Options{KeepRequires: *keep}
	run := repair.Apply
	if *check {
		run = repair.Check
	}
	result, err := run(ctx, in, opts)
	if errors.Is(err, repair.ErrRequiresBlocked) {
		if env.JSON {
			if jsonErr := emitJSON(env, result); jsonErr != nil {
				return jsonErr
			}
		}
		return errors.New(strings.TrimPrefix(err.Error(), repair.ErrRequiresBlocked.Error()+"\n"))
	}
	if err != nil {
		return err
	}
	if env.JSON {
		if err := emitJSON(env, result); err != nil {
			return err
		}
	} else {
		renderRepair(env, result, *check)
		if !*check {
			reportRepairChanges(env, ws, result)
		}
	}
	return repairExit(result, *check)
}

// repairWorkspace opens the workspace past exactly one refusal: a vat newer
// than requires.vat admits. Repair is how a workspace adopts the running
// version, so it is the one command that may run there. A vat too old, a
// constraint nobody can read, and every other error still refuse it.
func (e *Env) repairWorkspace() (*workspace.Workspace, error) {
	ws, err := e.open()
	if err != nil {
		return nil, err
	}
	if err := manifest.CheckToolVersion(ws.Manifest, e.version()); err != nil &&
		!errors.Is(err, manifest.ErrToolTooNew) {
		return nil, err
	}
	return ws, nil
}

func renderRepair(env *Env, result repair.Result, check bool) {
	acted := false
	for _, step := range result.Steps {
		for _, message := range step.Errors {
			env.Printer.Status(ui.LevelFail, step.Name, message)
			acted = true
		}
		paths := step.Changed
		verb, level := "changed", ui.LevelOK
		if check {
			paths, verb, level = step.Pending, "would change", ui.LevelWarn
		}
		if len(paths) > 0 {
			env.Printer.Status(level, step.Name, verb+" "+strings.Join(paths, ", "))
			acted = true
		}
	}
	if !acted {
		env.Printer.Status(ui.LevelOK, "repair", "nothing to repair")
	}
	if len(result.Findings) == 0 {
		env.Printer.Status(ui.LevelOK, "findings", "vat lint and vat brain check report nothing")
		return
	}
	counts := make([]string, 0, len(result.Findings))
	for _, finding := range result.Findings {
		counts = append(counts, fmt.Sprintf("%s (%d)", finding.Rule, finding.Count))
	}
	env.Printer.Status(ui.LevelInfo, "findings", "still reported, needing a person: "+strings.Join(counts, ", "))
}

// reportRepairChanges prints one stderr line per repository repair changed.
// It is written past the quiet filter on purpose: a hook runs repair with
// --quiet, and a file changed without a word is a change nobody reviews.
func reportRepairChanges(env *Env, ws *workspace.Workspace, result repair.Result) {
	counts := map[string]int{}
	var order []string
	for _, step := range result.Steps {
		for _, path := range step.Changed {
			repository := repositoryOf(ws, path)
			if counts[repository] == 0 {
				order = append(order, repository)
			}
			counts[repository]++
		}
	}
	for _, repository := range order {
		_, _ = fmt.Fprintf(env.Printer.Err(), "repair: changed %d file(s) in %s; review and commit them\n",
			counts[repository], repository)
	}
}

// repositoryOf names the repository a slash-separated workspace path is in:
// a governed repository's name, or "." for the root.
func repositoryOf(ws *workspace.Workspace, path string) string {
	best, name := "", "."
	for _, repo := range ws.Manifest.Repos {
		dir := strings.TrimSuffix(strings.ReplaceAll(repo.Dir(), "\\", "/"), "/")
		if dir != "" && strings.HasPrefix(path, dir+"/") && len(dir) > len(best) {
			best, name = dir, repo.Name
		}
	}
	return name
}

func repairExit(result repair.Result, check bool) error {
	pending := false
	for _, step := range result.Steps {
		if len(step.Errors) > 0 {
			return findingsErrorf("")
		}
		pending = pending || len(step.Pending) > 0
	}
	if check && pending {
		return findingsErrorf("")
	}
	return nil
}
