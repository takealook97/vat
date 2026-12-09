// Package repair owns every repair that needs no judgement: regenerating what
// vat generates, the brain transitions its policy already decides, and
// adopting the running minor line in requires.vat.
//
// It exists so the diagnosis commands can stay read-only. `vat lint`,
// `vat doctor` and `vat brain check` report; this package is the one place that
// writes what they report, and `vat lint --fix` calls the same functions, so
// the two commands can never undo each other's work.
//
// Each step is a pair: Plan answers what would change and writes nothing, and
// Apply rechecks and writes only the bytes that differ, so a second run right
// after a first changes no file at all.
package repair

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"time"

	"github.com/takealook97/vat/internal/brain"
	"github.com/takealook97/vat/internal/lint"
	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/workspace"
)

// Input is what every step reads.
type Input struct {
	Workspace *workspace.Workspace
	Now       time.Time
	Version   string // the running binary's version
}

// Options adjust a run.
type Options struct{ KeepRequires bool }

// Step is one repair.
type Step interface {
	Name() string
	Plan(ctx context.Context, in Input) ([]string, error)  // paths that would change; writes nothing
	Apply(ctx context.Context, in Input) ([]string, error) // paths it changed; rechecks before writing
}

// StepResult is what one step did or would do.
type StepResult struct {
	Name    string   `json:"name"`
	Pending []string `json:"pending"`
	Changed []string `json:"changed"`
	Skipped []string `json:"skipped"`
	Errors  []string `json:"errors"`
}

// RuleCount is how many findings one rule still reports.
type RuleCount struct {
	Rule  string `json:"rule"`
	Count int    `json:"count"`
}

// Result is a whole run.
type Result struct {
	Steps    []StepResult `json:"steps"`
	Findings []RuleCount  `json:"findings"`
}

// ErrRequiresBlocked is returned when the running binary is past the
// workspace's range and repair may not widen it. Nothing is written then: a
// binary the workspace has not admitted must not change the workspace.
var ErrRequiresBlocked = errors.New("this vat is past requires.vat and repair will not widen it")

// projectionsAfterTransitions is the pending entry for the projection step
// when an earlier brain step has work: the build depends on records that
// --check does not change.
const projectionsAfterTransitions = "brain projections (rebuilt after the record changes above)"

// Steps lists every step in the order a run takes them.
func Steps(opts Options) []Step {
	return []Step{
		requiresStep{keep: opts.KeepRequires},
		brainExpiryStep{},
		brainArchiveStep{},
		gitignoreStep{},
		harnessStep{},
		brainProjectionsStep{},
	}
}

// Check reports what Apply would change, writing nothing.
func Check(ctx context.Context, in Input, opts Options) (Result, error) {
	return run(ctx, in, opts, false)
}

// Apply runs every step.
func Apply(ctx context.Context, in Input, opts Options) (Result, error) {
	return run(ctx, in, opts, true)
}

func run(ctx context.Context, in Input, opts Options, apply bool) (Result, error) {
	return runSteps(ctx, in, opts, Steps(opts), apply)
}

func runSteps(ctx context.Context, in Input, opts Options, steps []Step, apply bool) (Result, error) {
	result := Result{Steps: make([]StepResult, 0, len(steps)), Findings: []RuleCount{}}
	// Decided before any step writes: a binary the workspace has not admitted
	// and that may not adopt it writes nothing at all.
	if reason, blocked := requiresBlocked(in, opts); blocked {
		for _, step := range steps {
			outcome := emptyResult(step.Name())
			if step.Name() == requiresStepName {
				outcome.Errors = append(outcome.Errors, reason)
			}
			result.Steps = append(result.Steps, outcome)
		}
		return result, errors.Join(ErrRequiresBlocked, errors.New(reason))
	}

	tooNew := errors.Is(manifest.CheckToolVersion(in.Workspace.Manifest, in.Version), manifest.ErrToolTooNew)
	brainBlocked, brainReason := brainUnreadable(in.Workspace)
	brainPending := false
	for index, step := range steps {
		outcome := emptyResult(step.Name())
		if brainBlocked && isBrainStep(step.Name()) {
			if step.Name() == brainExpiryStepName {
				outcome.Errors = append(outcome.Errors, brainReason)
			} else {
				outcome.Skipped = append(outcome.Skipped, brainReason)
			}
			result.Steps = append(result.Steps, outcome)
			continue
		}
		var paths []string
		var err error
		switch {
		case apply:
			paths, err = step.Apply(ctx, in)
		case step.Name() == brainProjectionsStepName && brainPending:
			paths = []string{projectionsAfterTransitions}
		default:
			paths, err = step.Plan(ctx, in)
		}
		if err != nil {
			outcome.Errors = append(outcome.Errors, err.Error())
		}
		paths = slashed(in.Workspace, paths)
		if apply {
			outcome.Changed = append(outcome.Changed, paths...)
		} else {
			outcome.Pending = append(outcome.Pending, paths...)
			if (step.Name() == brainExpiryStepName || step.Name() == brainArchiveStepName) && len(paths) > 0 {
				brainPending = true
			}
		}
		result.Steps = append(result.Steps, outcome)
		// The preflight proved the widening, but the write can still fail
		// (a lock, an edit since, the disk). A binary the workspace has not
		// admitted then writes nothing more.
		if apply && tooNew && step.Name() == requiresStepName && err != nil {
			return skipRest(result, steps[index+1:]), errors.Join(ErrRequiresBlocked, err)
		}
	}

	findings, err := countFindings(ctx, in)
	if err != nil {
		return result, err
	}
	result.Findings = findings
	return result, nil
}

// skipRest records every step after a stop as skipped, so the report still
// names each step and says why it did not run.
func skipRest(result Result, rest []Step) Result {
	for _, step := range rest {
		outcome := emptyResult(step.Name())
		outcome.Skipped = append(outcome.Skipped, "not run: requires.vat was not widened, so this vat may not write")
		result.Steps = append(result.Steps, outcome)
	}
	return result
}

func emptyResult(name string) StepResult {
	return StepResult{Name: name, Pending: []string{}, Changed: []string{}, Skipped: []string{}, Errors: []string{}}
}

func isBrainStep(name string) bool {
	return name == brainExpiryStepName || name == brainArchiveStepName || name == brainProjectionsStepName
}

// brainUnreadable reports a brain this build must not write: one declared
// against a newer schema than it reads.
func brainUnreadable(ws *workspace.Workspace) (bool, string) {
	root, ok := lint.WorkspaceBrain(ws)
	if !ok {
		return false, ""
	}
	reason, newer := lint.BrainSchemaNewer(root)
	if !newer {
		return false, ""
	}
	return true, reason + "; the brain steps were skipped"
}

// slashed makes paths workspace-relative with forward slashes, deduplicated
// and sorted, so JSON is the same on every platform and stable between runs.
func slashed(ws *workspace.Workspace, paths []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if filepath.IsAbs(path) {
			path = ws.Rel(path)
		}
		path = filepath.ToSlash(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		out = append(out, path)
	}
	sort.Strings(out)
	return out
}

// countFindings counts, per rule, what `vat lint` and `vat brain check` still
// report, from the functions and inputs those commands use. It writes nothing.
func countFindings(ctx context.Context, in Input) ([]RuleCount, error) {
	now := in.Now
	report, err := lint.Run(ctx, in.Workspace, lint.Options{Now: now})
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, finding := range report.Findings {
		counts[finding.Rule]++
	}
	if root, ok := lint.WorkspaceBrain(in.Workspace); ok {
		if _, newer := lint.BrainSchemaNewer(root); !newer {
			store, err := brain.Load(root)
			if err != nil {
				return nil, err
			}
			for _, finding := range brain.Check(store, lint.BrainPolicy(in.Workspace), now) {
				counts[finding.Rule]++
			}
		}
	}
	rules := make([]string, 0, len(counts))
	for rule := range counts {
		rules = append(rules, rule)
	}
	sort.Strings(rules)
	out := make([]RuleCount, 0, len(rules))
	for _, rule := range rules {
		out = append(out, RuleCount{Rule: rule, Count: counts[rule]})
	}
	return out, nil
}
