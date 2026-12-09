package lint

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/takealook97/vat/internal/brain"
	"github.com/takealook97/vat/internal/fsx"
	"github.com/takealook97/vat/internal/harness"
	"github.com/takealook97/vat/internal/workspace"
)

// FixResult lists what a repair pass changed.
type FixResult struct {
	Changed []string `json:"changed"`
}

// Fix repairs the findings that can be repaired without judgement: regenerating
// what is generated, and re-excluding what should have been excluded.
//
// Nothing here touches a fact, a decision, or a working tree. A rule whose
// repair would require deciding what someone meant is reported and left alone —
// automatically resolving those is how a lint tool starts destroying work.
func Fix(ws *workspace.Workspace, _ time.Time) (FixResult, error) {
	var result FixResult

	changed, err := FixGitignore(ws)
	if err != nil {
		return result, err
	}
	result.Changed = append(result.Changed, changed...)

	rendered, err := RenderHarness(ws)
	if err != nil {
		return result, err
	}
	result.Changed = append(result.Changed, rendered...)

	built, err := BuildBrainProjections(ws)
	if err != nil {
		return result, err
	}
	result.Changed = append(result.Changed, built...)
	return result, nil
}

// The functions below are each one repair, in a form both `vat lint --fix` and
// `vat repair` call. Two copies of "what a repair writes" would drift, and the
// two commands would then each undo what the other wrote.

// gitignoreFile is the workspace-relative path the gitignore repair owns.
const gitignoreFile = ".gitignore"

// PlanGitignore returns the paths FixGitignore would change. It writes nothing.
func PlanGitignore(ws *workspace.Workspace) ([]string, error) {
	current, _, err := fsx.ReadFileIfExists(ws.GitignorePath())
	if err != nil {
		return nil, err
	}
	next := workspace.ApplyGitignoreRegion(string(current), workspace.RenderGitignoreRegion(ws.Manifest))
	if fsx.NormaliseNewlines(next) == fsx.NormaliseNewlines(string(current)) {
		return []string{}, nil
	}
	return []string{gitignoreFile}, nil
}

// FixGitignore rewrites the managed .gitignore region and returns the paths it
// changed.
func FixGitignore(ws *workspace.Workspace) ([]string, error) {
	changed, err := ws.SyncGitignore(ws.Manifest)
	if err != nil || !changed {
		return []string{}, err
	}
	return []string{gitignoreFile}, nil
}

// BrainPolicy is the policy the brain commands judge and transition records
// with, derived from the manifest.
func BrainPolicy(ws *workspace.Workspace) brain.CheckPolicy {
	return brain.CheckPolicy{
		StaleAfterDays: ws.Manifest.Policy.Brain.StaleAfterDays,
		ReviewSLADays:  ws.Manifest.Policy.Brain.ReviewSLADays,
		PromotionGate:  ws.Manifest.Policy.Gates.BrainPromote,

		RequireExternalEvidence: ws.Manifest.Policy.Brain.RequireExternalEvidence,
	}
}

// projectionPolicy is the only part of the policy a projection renders from.
// It stays exactly what `vat lint` compares drift against, so a build here and
// a check there never disagree about whether the projections are current.
func projectionPolicy(ws *workspace.Workspace) brain.CheckPolicy {
	return brain.CheckPolicy{StaleAfterDays: ws.Manifest.Policy.Brain.StaleAfterDays}
}

// WorkspaceBrain returns the root of the workspace's initialised brain.
func WorkspaceBrain(ws *workspace.Workspace) (string, bool) {
	root, ok := ws.BrainPath()
	if !ok || !brain.IsBrain(root) {
		return "", false
	}
	return root, true
}

// BrainSchemaNewer reports, as a sentence, why a brain written against a newer
// schema than this build reads must not be touched. It is the same test the
// brain/schema-newer rule makes.
func BrainSchemaNewer(root string) (string, bool) {
	declared, ok := brain.DeclaredSchema(root)
	if !ok || declared <= brain.SchemaVersion {
		return "", false
	}
	return fmt.Sprintf("the brain is written against schema %d and this build understands %d",
		declared, brain.SchemaVersion), true
}

// PlanBrainProjections returns the projections BuildBrainProjections would
// change. It writes nothing.
func PlanBrainProjections(ws *workspace.Workspace) ([]string, error) {
	root, ok := WorkspaceBrain(ws)
	if !ok {
		return []string{}, nil
	}
	store, err := brain.Load(root)
	if err != nil {
		return nil, err
	}
	drifted, err := brain.Drift(store, projectionPolicy(ws))
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(drifted))
	for _, name := range drifted {
		paths = append(paths, ws.Rel(filepath.Join(root, name)))
	}
	return paths, nil
}

// BuildBrainProjections regenerates the brain's projections from the records
// on disk and returns the paths it changed.
func BuildBrainProjections(ws *workspace.Workspace) ([]string, error) {
	root, ok := WorkspaceBrain(ws)
	if !ok {
		return []string{}, nil
	}
	store, err := brain.Load(root)
	if err != nil {
		return nil, err
	}
	build, err := brain.Build(store, projectionPolicy(ws))
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(build.Changed))
	for _, name := range build.Changed {
		paths = append(paths, ws.Rel(filepath.Join(root, name)))
	}
	return paths, nil
}

// regionWrite is one generated region the harness repair would write.
type regionWrite struct {
	path, rel, content string
}

// harnessRegions returns the generated regions and the CLAUDE.md pointer whose
// files differ from what the manifest renders, without writing any of them.
func harnessRegions(ws *workspace.Workspace) ([]regionWrite, error) {
	var writes []regionWrite
	add := func(path, rel, region, preamble string) error {
		next, differs, err := planRegion(path, region, preamble)
		if err != nil || !differs {
			return err
		}
		writes = append(writes, regionWrite{path: path, rel: rel, content: next})
		return nil
	}

	if err := add(ws.Path("AGENTS.md"), "AGENTS.md", harness.RenderWorkspace(ws.Manifest), workspaceHarnessPreamble(ws)); err != nil {
		return nil, err
	}
	// Claude Code reads CLAUDE.md; pointing it at the same file keeps one
	// contract rather than two that drift.
	claudePath := ws.Path("CLAUDE.md")
	if !fsx.Exists(claudePath) {
		writes = append(writes, regionWrite{path: claudePath, rel: "CLAUDE.md", content: "@AGENTS.md\n"})
	}

	for _, repo := range ws.Manifest.Repos {
		dir := ws.RepoPath(repo)
		if repo.Archived || !fsx.IsDir(dir) {
			continue
		}
		// Silent on purpose: repo/outside-workspace reports this repository in
		// the same run, and `vat lint --fix` renders as part of that run. What
		// must not happen is writing a contract through the link while
		// reporting that writing through it is the hazard.
		if !ws.Contains(dir) {
			continue
		}
		path := filepath.Join(dir, "AGENTS.md")
		if err := add(path, ws.Rel(path), harness.RenderRepo(ws.Manifest, repo), repoHarnessPreamble(repo.Name)); err != nil {
			return nil, err
		}
	}
	return writes, nil
}

// PlanHarness returns the paths RenderHarness would change. It writes nothing.
func PlanHarness(ws *workspace.Workspace) ([]string, error) {
	regions, err := harnessRegions(ws)
	if err != nil {
		return nil, err
	}
	pending := make([]string, 0, len(regions))
	for _, write := range regions {
		pending = append(pending, write.rel)
	}
	roles, _, err := harness.LoadRoles(ws.Root)
	if err != nil {
		return nil, err
	}
	adapters, err := harness.AdapterDrift(ws.Root, roles)
	if err != nil {
		return nil, err
	}
	pending = append(pending, adapters...)
	skills, _, err := harness.LoadSkills(ws.Root)
	if err != nil {
		return nil, err
	}
	skillAdapters, err := harness.SkillAdapterDrift(ws.Root, skills)
	if err != nil {
		return nil, err
	}
	return append(pending, skillAdapters...), nil
}

// RenderHarness writes the workspace and per-repository generated regions and
// every runtime adapter, returning the workspace-relative paths that changed.
func RenderHarness(ws *workspace.Workspace) ([]string, error) {
	var changed []string

	regions, err := harnessRegions(ws)
	if err != nil {
		return nil, err
	}
	for _, write := range regions {
		if err := fsx.WriteFileAtomic(write.path, []byte(write.content), fsx.DefaultFileMode); err != nil {
			return nil, err
		}
		changed = append(changed, write.rel)
	}

	roles, _, err := harness.LoadRoles(ws.Root)
	if err != nil {
		return nil, err
	}
	adapters, err := harness.WriteAdapters(ws.Root, roles)
	if err != nil {
		return nil, err
	}
	changed = append(changed, adapters...)

	skills, _, err := harness.LoadSkills(ws.Root)
	if err != nil {
		return nil, err
	}
	skillAdapters, err := harness.WriteSkillAdapters(ws.Root, skills)
	if err != nil {
		return nil, err
	}
	changed = append(changed, skillAdapters...)
	return changed, nil
}

// planRegion returns the file a region repair would leave, and whether it
// differs from the one on disk.
func planRegion(path, region, preamble string) (string, bool, error) {
	current, exists, err := fsx.ReadFileIfExists(path)
	if err != nil {
		return "", false, err
	}
	base := string(current)
	if !exists || strings.TrimSpace(base) == "" {
		base = preamble
	}
	next := harness.ApplyRegion(base, region)
	// Compared on content. Under the default core.autocrlf on Windows every
	// generated file comes back with CRLF, and an exact match had each run
	// rewrite all of them — splicing an LF region into a CRLF document and
	// leaving a file with both.
	return next, fsx.NormaliseNewlines(next) != fsx.NormaliseNewlines(string(current)), nil
}

func workspaceHarnessPreamble(ws *workspace.Workspace) string {
	return fmt.Sprintf(`# %s

Hand-written notes go above the generated region. Everything below it is
rendered from `+"`vat.yaml`"+` by `+"`vat harness render`"+` and will be replaced.

Keep this file short. It is a map of where things are, not a copy of what is in
them: a bloated root contract can push the per-repository contracts out of an
agent's context entirely.
`, ws.Manifest.Workspace.Name)
}

func repoHarnessPreamble(name string) string {
	return fmt.Sprintf(`# %s

<!--
Write this repository's own contract here, above the generated region:

- What it is responsible for, and what it is not.
- What to read before editing.
- Which files must change together when a contract changes.
- What proves the work is done.
- What it must never do without explicit approval.

The region below is rendered from the workspace manifest. Do not edit it.
-->
`, name)
}
