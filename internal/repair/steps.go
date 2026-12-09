package repair

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/takealook97/vat/internal/brain"
	"github.com/takealook97/vat/internal/lint"
	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/workspace"
)

const (
	requiresStepName         = "requires"
	brainExpiryStepName      = "brain-expiry"
	brainArchiveStepName     = "brain-archive"
	gitignoreStepName        = "gitignore"
	harnessStepName          = "harness"
	brainProjectionsStepName = "brain-projections"
)

// requiresStep adopts the running minor line in requires.vat.
type requiresStep struct{ keep bool }

// Name reports the step's identifier, requires.
func (requiresStep) Name() string { return requiresStepName }

// widening returns the range this run would write, if any.
func (s requiresStep) widening(in Input) (manifest.Requires, bool) {
	current := in.Workspace.Manifest.Requires
	if s.keep || current.Vat == "" {
		return current, false
	}
	if !errors.Is(manifest.CheckToolVersion(in.Workspace.Manifest, in.Version), manifest.ErrToolTooNew) {
		return current, false
	}
	next, err := manifest.WidenToRunning(current, in.Version)
	if err != nil {
		return current, false
	}
	return next, true
}

// Plan lists the manifest file when requires.vat would be widened to the running minor line.
func (s requiresStep) Plan(_ context.Context, in Input) ([]string, error) {
	if _, ok := s.widening(in); !ok {
		return []string{}, nil
	}
	return []string{manifest.FileName}, nil
}

// Apply widens requires.vat to the running minor line and lists the manifest file it saved.
func (s requiresStep) Apply(_ context.Context, in Input) ([]string, error) {
	next, ok := s.widening(in)
	if !ok {
		return []string{}, nil
	}
	if err := in.Workspace.SaveRequires(next); err != nil {
		return []string{}, err
	}
	return []string{manifest.FileName}, nil
}

// requiresBlocked reports why a run must write nothing: the binary is past the
// range and the requires step will not widen it.
func requiresBlocked(in Input, opts Options) (string, bool) {
	m := in.Workspace.Manifest
	if !errors.Is(manifest.CheckToolVersion(m, in.Version), manifest.ErrToolTooNew) {
		return "", false
	}
	if opts.KeepRequires {
		return "requires.vat " + quoted(m.Requires.Vat) + " does not admit vat " + in.Version +
			" and --keep-requires leaves it as it is; nothing was written", true
	}
	next, err := manifest.WidenToRunning(m.Requires, in.Version)
	if err != nil {
		return err.Error() + "; nothing was written. Edit requires.vat by hand, or install a vat it admits", true
	}
	// The widening is proved against the text on disk too: a form the splice
	// refuses would otherwise fail only after other steps had written.
	if err := in.Workspace.ProveRequires(next); err != nil {
		return "requires.vat cannot be rewritten: " + err.Error() + "; nothing was written. Set it by hand to " +
			quoted(next.Vat) + ", or install a vat it admits", true
	}
	return "", false
}

func quoted(text string) string { return "'" + text + "'" }

// brainStep holds what the two record transitions share.
type brainStep struct{}

// store loads the brain fresh, so a step after another that wrote records
// reads what is on disk now.
func (brainStep) store(ws *workspace.Workspace) (*brain.Store, string, bool, error) {
	root, ok := lint.WorkspaceBrain(ws)
	if !ok {
		return nil, "", false, nil
	}
	store, err := brain.Load(root)
	return store, root, err == nil, err
}

// brainExpiryStep is what `vat brain sweep --apply` does.
type brainExpiryStep struct{ brainStep }

// Name reports the step's identifier, brain-expiry.
func (brainExpiryStep) Name() string { return brainExpiryStepName }

// Plan lists the records an expiry sweep would transition, without changing them.
func (s brainExpiryStep) Plan(_ context.Context, in Input) ([]string, error) {
	return s.sweep(in, false)
}

// Apply transitions the expired records and lists the files it changed.
func (s brainExpiryStep) Apply(_ context.Context, in Input) ([]string, error) {
	return s.sweep(in, true)
}

func (s brainExpiryStep) sweep(in Input, apply bool) ([]string, error) {
	store, root, ok, err := s.store(in.Workspace)
	if !ok {
		return []string{}, err
	}
	transitions, err := brain.Sweep(store, lint.BrainPolicy(in.Workspace), in.Now, apply)
	paths := make([]string, 0, len(transitions))
	for _, transition := range transitions {
		paths = append(paths, filepath.Join(root, transition.Path))
	}
	return paths, err
}

// brainArchiveStep is what `vat brain archive --apply` does.
type brainArchiveStep struct{ brainStep }

// Name reports the step's identifier, brain-archive.
func (brainArchiveStep) Name() string { return brainArchiveStepName }

// Plan lists the source and destination paths an archive run would move, without moving them.
func (s brainArchiveStep) Plan(_ context.Context, in Input) ([]string, error) {
	return s.archive(in, false)
}

// Apply moves the archivable records and lists the source and destination paths.
func (s brainArchiveStep) Apply(_ context.Context, in Input) ([]string, error) {
	return s.archive(in, true)
}

func (s brainArchiveStep) archive(in Input, apply bool) ([]string, error) {
	store, root, ok, err := s.store(in.Workspace)
	if !ok {
		return []string{}, err
	}
	moves, err := brain.Archive(store, apply)
	paths := make([]string, 0, 2*len(moves))
	for _, move := range moves {
		paths = append(paths, filepath.Join(root, move.From), filepath.Join(root, move.To))
	}
	return paths, err
}

// gitignoreStep is the managed .gitignore region.
type gitignoreStep struct{}

// Name reports the step's identifier, gitignore.
func (gitignoreStep) Name() string { return gitignoreStepName }

// Plan lists the .gitignore file when its managed region is out of date.
func (gitignoreStep) Plan(_ context.Context, in Input) ([]string, error) {
	return lint.PlanGitignore(in.Workspace)
}

// Apply rewrites the managed .gitignore region and lists the files it changed.
func (gitignoreStep) Apply(_ context.Context, in Input) ([]string, error) {
	return lint.FixGitignore(in.Workspace)
}

// harnessStep is the harness render `vat lint --fix` does.
type harnessStep struct{}

// Name reports the step's identifier, harness.
func (harnessStep) Name() string { return harnessStepName }

// Plan lists the generated harness files that differ from a fresh render.
func (harnessStep) Plan(_ context.Context, in Input) ([]string, error) {
	return lint.PlanHarness(in.Workspace)
}

// Apply renders the harness files and lists the ones it wrote.
func (harnessStep) Apply(_ context.Context, in Input) ([]string, error) {
	return lint.RenderHarness(in.Workspace)
}

// brainProjectionsStep is the projection build `vat lint --fix` does.
type brainProjectionsStep struct{}

// Name reports the step's identifier, brain-projections.
func (brainProjectionsStep) Name() string { return brainProjectionsStepName }

// Plan lists the brain projection files that are missing or stale.
func (brainProjectionsStep) Plan(_ context.Context, in Input) ([]string, error) {
	return lint.PlanBrainProjections(in.Workspace)
}

// Apply rebuilds the brain projections and lists the files it wrote.
func (brainProjectionsStep) Apply(_ context.Context, in Input) ([]string, error) {
	return lint.BuildBrainProjections(in.Workspace)
}
