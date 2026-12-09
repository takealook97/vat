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

func (s requiresStep) Plan(_ context.Context, in Input) ([]string, error) {
	if _, ok := s.widening(in); !ok {
		return []string{}, nil
	}
	return []string{manifest.FileName}, nil
}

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
	if _, err := manifest.WidenToRunning(m.Requires, in.Version); err != nil {
		return err.Error() + "; nothing was written. Edit requires.vat by hand, or install a vat it admits", true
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

func (brainExpiryStep) Name() string { return brainExpiryStepName }

func (s brainExpiryStep) Plan(_ context.Context, in Input) ([]string, error) {
	return s.sweep(in, false)
}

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

func (brainArchiveStep) Name() string { return brainArchiveStepName }

func (s brainArchiveStep) Plan(_ context.Context, in Input) ([]string, error) {
	return s.archive(in, false)
}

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

func (gitignoreStep) Name() string { return gitignoreStepName }

func (gitignoreStep) Plan(_ context.Context, in Input) ([]string, error) {
	return lint.PlanGitignore(in.Workspace)
}

func (gitignoreStep) Apply(_ context.Context, in Input) ([]string, error) {
	return lint.FixGitignore(in.Workspace)
}

// harnessStep is the harness render `vat lint --fix` does.
type harnessStep struct{}

func (harnessStep) Name() string { return harnessStepName }

func (harnessStep) Plan(_ context.Context, in Input) ([]string, error) {
	return lint.PlanHarness(in.Workspace)
}

func (harnessStep) Apply(_ context.Context, in Input) ([]string, error) {
	return lint.RenderHarness(in.Workspace)
}

// brainProjectionsStep is the projection build `vat lint --fix` does.
type brainProjectionsStep struct{}

func (brainProjectionsStep) Name() string { return brainProjectionsStepName }

func (brainProjectionsStep) Plan(_ context.Context, in Input) ([]string, error) {
	return lint.PlanBrainProjections(in.Workspace)
}

func (brainProjectionsStep) Apply(_ context.Context, in Input) ([]string, error) {
	return lint.BuildBrainProjections(in.Workspace)
}
