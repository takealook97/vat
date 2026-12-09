// Package hooks owns the one git hook vat installs: a post-merge hook that runs
// `vat repair` in a clone whose owner asked for it.
//
// It writes the hook only into the clone's private hooks directory, the one
// under the Git common directory that no commit carries. A tracked hooks
// directory is executable policy in every other clone that pulls it, and a
// global one runs in every unrelated project on the machine, so vat never
// writes into either: it prints the lines to add and leaves that commit to the
// team. Ownership is proved by bytes, not by a record: a hook is vat's only
// while it is byte-identical to a body vat wrote, and core.hooksPath is vat's
// only while the vat.hooksPathSetBy marker stands beside the value vat set.
package hooks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/takealook97/vat/internal/fsx"
	"github.com/takealook97/vat/internal/gitx"
)

// Git config keys and values. They are local keys, so a vat older than the one
// that wrote them never reads them.
const (
	OptInKey        = "vat.hooks"
	OptInValue      = "managed"
	PathSetByKey    = "vat.hooksPathSetBy"
	PathSetByValue  = "vat"
	hooksPathKey    = "core.hooksPath"
	TrackedHooksDir = ".githooks"
	HookName        = "post-merge"
	hookMode        = 0o755
)

// Snippet is the managed block: the whole of what vat's hook does, and the text
// a person adds by hand to a hook vat may not write. It runs in a subshell so
// an exit inside it cannot end the hook it was appended to, and it always
// succeeds: the merge has already happened, and a hook cannot undo it.
const Snippet = `# vat:begin managed
# Added by vat hooks install. Runs vat repair after a merge in a clone that
# opted in. The merge has already succeeded, so this never fails it.
(
  cd "$(git rev-parse --show-toplevel)" || exit 0
  unset $(git rev-parse --local-env-vars)
  [ -n "${VAT_ACTIVE:-}" ] && exit 0
  command -v vat >/dev/null 2>&1 || exit 0
  [ "$(git config --local --get vat.hooks)" = managed ] || exit 0
  vat repair --help >/dev/null 2>&1 || exit 0
  vat repair --quiet --keep-requires ||
    echo "vat: the merge succeeded, but vat repair failed; run vat repair" >&2
)
# vat:end managed
`

// Body is the hook file vat writes.
const Body = "#!/bin/sh\n" + Snippet

// earlierBodies are every body an earlier vat wrote. A hook equal to one of
// them is still vat's to replace or remove.
var earlierBodies = []string{Body}

// SessionStart is the Claude Code settings fragment that runs the same guarded
// repair when a session starts. vat prints it and never writes a settings file:
// a tracked one would be policy in every clone.
const SessionStart = `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "[ -z \"${VAT_ACTIVE:-}\" ] && command -v vat >/dev/null 2>&1 && [ \"$(git config --local --get vat.hooks)\" = managed ] && vat repair --help >/dev/null 2>&1 && vat repair --quiet --keep-requires; exit 0"
          }
        ]
      }
    ]
  }
}`

// Levels an item is reported at.
const (
	LevelOK   = "ok"
	LevelInfo = "info"
	LevelWarn = "warn"
)

// Repository is one repository a command looks at: "." for the root.
type Repository struct {
	Name string
	Dir  string
}

// Item is one line of a report.
type Item struct {
	Repository string `json:"repository"`
	Subject    string `json:"subject"`
	Level      string `json:"level"`
	Detail     string `json:"detail"`
}

// Report is what a command did or found.
type Report struct {
	OptedIn bool   `json:"opted_in"`
	Items   []Item `json:"items"`
	// Snippet is set when a person must add the managed block by hand.
	Snippet string `json:"snippet,omitempty"`
	// SessionStart is set by install.
	SessionStart string `json:"session_start,omitempty"`
}

// Warnings counts the items at warn level.
func (r Report) Warnings() int {
	count := 0
	for _, item := range r.Items {
		if item.Level == LevelWarn {
			count++
		}
	}
	return count
}

// Options select what install does. Root is the workspace root repository;
// Repositories are the cloned governed repositories, considered only for
// TrackedHooks.
type Options struct {
	Root         string
	Repositories []Repository
	TrackedHooks bool
}

func (r *Report) add(repository, subject, level, detail string) {
	r.Items = append(r.Items, Item{Repository: repository, Subject: subject, Level: level, Detail: detail})
}

func isVatBody(content []byte) bool {
	for _, body := range earlierBodies {
		if bytes.Equal(content, []byte(body)) {
			return true
		}
	}
	return false
}

func holdsSnippet(content []byte) bool {
	return strings.Contains(fsx.NormaliseNewlines(string(content)), Snippet)
}

// hooksLocation says where the root's hooks run from, and whether that is the
// clone's own private directory.
type hooksLocation struct {
	dir        string
	private    bool
	configured bool // core.hooksPath is set at some scope
}

func locateHooks(ctx context.Context, root string) (hooksLocation, error) {
	_, set, err := gitx.EffectiveConfig(ctx, root, hooksPathKey)
	if err != nil {
		return hooksLocation{}, err
	}
	if set {
		dir, err := gitx.HooksDir(ctx, root)
		return hooksLocation{dir: dir, configured: true}, err
	}
	common, err := gitx.CommonDir(ctx, root)
	if err != nil {
		return hooksLocation{}, err
	}
	dir := filepath.Join(common, "hooks")
	private, err := insideCommonDir(common, dir)
	return hooksLocation{dir: dir, private: private}, err
}

// insideCommonDir answers whether the hooks directory, with its links
// resolved, lies inside the repository's common directory. A hooks directory
// linked to a tracked or shared one is external even though core.hooksPath is
// unset: writing there would publish the hook to every clone that shares it.
// A directory whose links cannot be resolved, such as a link to a path that
// does not exist, cannot be shown to be private either, so it is external.
func insideCommonDir(common, dir string) (bool, error) {
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	resolved, resolveErr := filepath.EvalSymlinks(dir)
	resolvedCommon, err := filepath.EvalSymlinks(common)
	if err != nil {
		return false, err
	}
	return resolveErr == nil && within(resolvedCommon, resolved), nil
}

// within compares by path segment, so a sibling named common-other is not
// inside common.
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// hookFile is what is at the post-merge path, judged without following links.
// Only a regular file has content: a link, a named pipe, a device or a
// directory is never opened, because opening a pipe blocks until something
// writes to it and a link leads to a file vat did not create.
type hookFile struct {
	exists  bool
	link    bool
	regular bool
	mode    fs.FileMode
	content []byte
}

func readHook(path string) (hookFile, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return hookFile{}, nil
	}
	if err != nil {
		return hookFile{}, err
	}
	hook := hookFile{
		exists:  true,
		link:    info.Mode()&fs.ModeSymlink != 0,
		regular: info.Mode().IsRegular(),
		mode:    info.Mode(),
	}
	if !hook.regular {
		return hook, nil
	}
	hook.content, err = os.ReadFile(path)
	return hook, err
}

// Install opts the clone in and installs what it may. Every repository's
// result is reported; an error is returned only when the opt-in itself fails.
func Install(ctx context.Context, opts Options) (Report, error) {
	report := Report{OptedIn: true, Items: []Item{}, SessionStart: SessionStart}
	if err := gitx.SetLocalConfig(ctx, opts.Root, OptInKey, OptInValue); err != nil {
		return report, fmt.Errorf("opt this clone in: %w", err)
	}
	report.add(".", OptInKey, LevelOK, "set to managed in this clone's local config")
	// Tracked hooks first: they can change where the root's hooks run from,
	// and the post-merge decision has to be made against that directory.
	if opts.TrackedHooks {
		enableTrackedHooks(ctx, &report, append([]Repository{{Name: ".", Dir: opts.Root}}, opts.Repositories...))
	}
	installPostMerge(ctx, &report, opts.Root)
	return report, nil
}

func installPostMerge(ctx context.Context, report *Report, root string) {
	location, err := locateHooks(ctx, root)
	if err != nil {
		report.add(".", HookName, LevelWarn, err.Error())
		return
	}
	path := filepath.Join(location.dir, HookName)
	hook, err := readHook(path)
	if err != nil {
		report.add(".", HookName, LevelWarn, err.Error())
		return
	}
	if !location.private {
		holds := hook.regular && holdsSnippet(hook.content)
		switch {
		case holds && location.configured:
			report.add(".", HookName, LevelOK, "core.hooksPath is set and its post-merge already holds the vat block")
		case holds:
			report.add(".", HookName, LevelOK,
				"the hooks directory "+location.dir+" is not this clone's own, and its post-merge already holds the vat block")
		case location.configured:
			report.Snippet = Snippet
			report.add(".", HookName, LevelInfo,
				"core.hooksPath points at "+location.dir+"; vat writes nothing there. Add the block below to its post-merge")
		default:
			report.Snippet = Snippet
			report.add(".", HookName, LevelInfo,
				"the hooks directory "+location.dir+" is not this clone's own; vat writes nothing there. Add the block below to its post-merge")
		}
		return
	}
	switch {
	case hook.link:
		report.Snippet = Snippet
		report.add(".", HookName, LevelInfo,
			"post-merge is a symbolic link, so vat neither replaces it nor writes through it. Add the block below to the hook it names")
	case hook.exists && !hook.regular:
		report.Snippet = Snippet
		report.add(".", HookName, LevelInfo,
			"post-merge is not a regular file, so vat neither opens nor replaces it. Add the block below to the hook git runs")
	case !hook.exists:
		if err := writeHook(path); err != nil {
			report.add(".", HookName, LevelWarn, err.Error())
			return
		}
		report.add(".", HookName, LevelOK, "written to this clone's private hooks directory")
	case isVatBody(hook.content):
		report.add(".", HookName, LevelOK, "already installed")
	default:
		report.Snippet = Snippet
		report.add(".", HookName, LevelInfo, "a post-merge hook already exists and is left as it is. Add the block below to it")
	}
}

func writeHook(path string) error {
	if err := fsx.WriteFileAtomic(path, []byte(Body), hookMode); err != nil {
		return err
	}
	// The atomic write applies the mode before the umask can narrow it only on
	// some systems; stating it again makes the hook executable everywhere.
	return os.Chmod(path, hookMode)
}

func enableTrackedHooks(ctx context.Context, report *Report, repositories []Repository) {
	for _, repo := range repositories {
		value, set, err := gitx.EffectiveConfig(ctx, repo.Dir, hooksPathKey)
		if err != nil {
			report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
			continue
		}
		if set {
			report.add(repo.Name, hooksPathKey, LevelInfo, "already set to "+value+"; left as it is")
			continue
		}
		tracked, err := gitx.IsTracked(ctx, repo.Dir, TrackedHooksDir)
		if err != nil {
			report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
			continue
		}
		if !tracked {
			continue
		}
		if err := gitx.SetLocalConfig(ctx, repo.Dir, hooksPathKey, TrackedHooksDir); err != nil {
			report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
			continue
		}
		if err := gitx.SetLocalConfig(ctx, repo.Dir, PathSetByKey, PathSetByValue); err != nil {
			report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
			continue
		}
		report.add(repo.Name, hooksPathKey, LevelOK,
			"set to .githooks: this enables every hook the repository tracks there, now and later")
	}
}

// optedIn reads the opt-in from the clone's local config only: a global
// vat.hooks is nobody's decision about this clone.
func optedIn(ctx context.Context, root string) (bool, error) {
	value, _, err := gitx.LocalConfig(ctx, root, OptInKey)
	return value == OptInValue, err
}

// Check reports the state of every piece install sets up. It writes nothing.
func Check(ctx context.Context, opts Options) (Report, error) {
	report := Report{Items: []Item{}}
	in, err := optedIn(ctx, opts.Root)
	if err != nil {
		return report, err
	}
	if !in {
		report.add(".", OptInKey, LevelInfo, "this clone has not opted in; vat hooks install does that")
		return report, nil
	}
	report.OptedIn = true
	report.add(".", OptInKey, LevelOK, "managed")
	checkPostMerge(ctx, &report, opts.Root)
	checkMarkers(ctx, &report, append([]Repository{{Name: ".", Dir: opts.Root}}, opts.Repositories...))
	return report, nil
}

func checkPostMerge(ctx context.Context, report *Report, root string) {
	location, err := locateHooks(ctx, root)
	if err != nil {
		report.add(".", HookName, LevelWarn, err.Error())
		return
	}
	path := filepath.Join(location.dir, HookName)
	hook, err := readHook(path)
	if err != nil {
		report.add(".", HookName, LevelWarn, err.Error())
		return
	}
	if !hook.exists {
		displayDir := location.dir
		if location.private {
			// Keep the path Git reports in the warning when the checkout was
			// opened through a symlink.
			if dir, err := gitx.HooksDir(ctx, root); err == nil {
				displayDir = dir
			}
		}
		report.add(".", HookName, LevelWarn, "missing from "+displayDir+"; run vat hooks install")
		return
	}
	if !hook.regular {
		report.add(".", HookName, LevelWarn, "present but not a regular file, so vat does not read it")
		return
	}
	// Windows has no executable bit; Git for Windows runs a hook by name.
	if runtime.GOOS != "windows" && hook.mode.Perm()&0o111 == 0 {
		report.add(".", HookName, LevelWarn, "present but not executable, so git skips it")
		return
	}
	if !holdsSnippet(hook.content) {
		report.add(".", HookName, LevelWarn, "present but does not hold the vat block")
		return
	}
	report.add(".", HookName, LevelOK, "installed")
}

func checkMarkers(ctx context.Context, report *Report, repositories []Repository) {
	for _, repo := range repositories {
		marker, _, err := gitx.LocalConfig(ctx, repo.Dir, PathSetByKey)
		if err != nil {
			report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
			continue
		}
		if marker != PathSetByValue {
			continue
		}
		value, _, err := gitx.LocalConfig(ctx, repo.Dir, hooksPathKey)
		if err != nil {
			report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
			continue
		}
		// Git obeys the effective value, whatever the local file now says, so
		// the scope that wins is named whether or not the local value is the
		// one vat set.
		effective, scope, _, err := gitx.EffectiveConfigScope(ctx, repo.Dir, hooksPathKey)
		if err != nil {
			report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
			continue
		}
		override := overrideNote(value, effective, scope)
		switch {
		case value != TrackedHooksDir:
			report.add(repo.Name, hooksPathKey, LevelWarn,
				fmt.Sprintf("vat set it to .githooks and it is now %q%s", value, override))
		case override != "":
			report.add(repo.Name, hooksPathKey, LevelWarn,
				"vat set .githooks in the local config"+override)
		default:
			report.add(repo.Name, hooksPathKey, LevelOK, ".githooks, as vat set it")
		}
	}
}

// overrideNote says which scope's value git runs when it is not the local one,
// or "" when the local value is the effective one.
func overrideNote(local, effective, scope string) string {
	if effective == local {
		return ""
	}
	if scope == "" || scope == "local" {
		scope = "another scope"
	} else {
		scope = "the " + scope + " config"
	}
	return fmt.Sprintf(", and %s overrides it with %q", scope, effective)
}

// Remove undoes install where nobody changed what it wrote, and reports the
// rest.
func Remove(ctx context.Context, opts Options) (Report, error) {
	report := Report{Items: []Item{}}
	if err := gitx.UnsetLocalConfig(ctx, opts.Root, OptInKey); err != nil {
		return report, fmt.Errorf("opt this clone out: %w", err)
	}
	report.add(".", OptInKey, LevelOK, "unset")
	removePostMerge(ctx, &report, opts.Root)
	for _, repo := range append([]Repository{{Name: ".", Dir: opts.Root}}, opts.Repositories...) {
		removeHooksPath(ctx, &report, repo)
	}
	return report, nil
}

func removePostMerge(ctx context.Context, report *Report, root string) {
	location, err := locateHooks(ctx, root)
	if err != nil {
		report.add(".", HookName, LevelWarn, err.Error())
		return
	}
	if !location.private {
		report.add(".", HookName, LevelInfo, "the hooks directory is not this clone's own, so vat removes nothing there")
		return
	}
	path := filepath.Join(location.dir, HookName)
	hook, err := readHook(path)
	switch {
	case err != nil:
		report.add(".", HookName, LevelWarn, err.Error())
	case !hook.exists:
		report.add(".", HookName, LevelOK, "no private post-merge hook to remove")
	case hook.link:
		report.add(".", HookName, LevelWarn, "post-merge is a symbolic link vat did not make, so it is left")
	case !hook.regular:
		report.add(".", HookName, LevelWarn, "post-merge is not a regular file vat made, so it is left")
	case !isVatBody(hook.content):
		report.add(".", HookName, LevelWarn, "edited since vat wrote it, so it is left; remove the vat block by hand")
	default:
		if err := os.Remove(path); err != nil {
			report.add(".", HookName, LevelWarn, err.Error())
			return
		}
		report.add(".", HookName, LevelOK, "removed")
	}
}

func removeHooksPath(ctx context.Context, report *Report, repo Repository) {
	marker, _, err := gitx.LocalConfig(ctx, repo.Dir, PathSetByKey)
	if err != nil {
		report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
		return
	}
	if marker != PathSetByValue {
		return
	}
	value, _, err := gitx.LocalConfig(ctx, repo.Dir, hooksPathKey)
	if err != nil {
		report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
		return
	}
	if value != TrackedHooksDir {
		report.add(repo.Name, hooksPathKey, LevelWarn,
			fmt.Sprintf("changed to %q since vat set it, so it is left", value))
		return
	}
	for _, key := range []string{hooksPathKey, PathSetByKey} {
		if err := gitx.UnsetLocalConfig(ctx, repo.Dir, key); err != nil {
			report.add(repo.Name, hooksPathKey, LevelWarn, err.Error())
			return
		}
	}
	report.add(repo.Name, hooksPathKey, LevelOK, "unset")
}
