// Package workspace resolves the workspace root and gives the rest of vat a
// single, validated view of it: where the manifest is, where each repository
// should live, and which files vat owns.
package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/takealook97/vat/internal/changeset"
	"github.com/takealook97/vat/internal/fsx"
	"github.com/takealook97/vat/internal/manifest"
)

// ErrNoWorkspace is returned when no vat.yaml exists in the current directory
// or any ancestor.
var ErrNoWorkspace = errors.New("not inside a vat workspace")

// EnvRoot lets a user or a CI job pin the workspace root explicitly.
const EnvRoot = "VAT_WORKSPACE"

// Workspace is a loaded workspace: its root directory and its manifest.
type Workspace struct {
	Root     string
	Manifest manifest.Manifest
	// read is what vat.yaml held when this workspace was opened. A save
	// compares against it, because every command that changes the manifest
	// reads the whole file, edits what it read, and writes the whole file back
	// — so two of them running together leave only the later one's work, and
	// both report success. Eight `vat repo add` calls started at once left two
	// entries.
	read []byte
}

// Find walks up from start looking for a manifest and returns the directory
// holding it. VAT_WORKSPACE, when set, wins over the walk.
func Find(start string) (string, error) {
	if pinned := os.Getenv(EnvRoot); pinned != "" {
		if _, err := os.Stat(filepath.Join(pinned, manifest.FileName)); err != nil {
			return "", fmt.Errorf("%s=%s has no %s", EnvRoot, pinned, manifest.FileName)
		}
		return filepath.Clean(pinned), nil
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", start, err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, manifest.FileName)); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("%w: no %s in %s or any parent directory",
				ErrNoWorkspace, manifest.FileName, start)
		}
		dir = parent
	}
}

// Open finds and loads the workspace containing start.
func Open(start string) (*Workspace, error) {
	root, err := Find(start)
	if err != nil {
		return nil, err
	}
	return OpenAt(root)
}

// OpenAt loads the workspace rooted at an exact directory.
func OpenAt(root string) (*Workspace, error) {
	path := filepath.Join(root, manifest.FileName)
	loaded, err := manifest.Load(path)
	if err != nil {
		return nil, err
	}
	// Read again rather than threaded out of Load: what matters is the bytes on
	// disk at the moment this command decided what the workspace was.
	read, _, err := fsx.ReadFileIfExists(path)
	if err != nil {
		return nil, err
	}
	return &Workspace{Root: filepath.Clean(root), Manifest: loaded, read: read}, nil
}

// ManifestPath returns the absolute path of vat.yaml.
func (w *Workspace) ManifestPath() string {
	return filepath.Join(w.Root, manifest.FileName)
}

// RepoPath returns the absolute directory a repository should occupy, and can
// never point outside the workspace.
//
// The manifest already rejects an escaping path, but this is the function every
// destructive operation resolves through — cloning, writing a harness, deleting
// a directory. Rooting the join here means a path that somehow bypassed
// validation still cannot reach outside.
func (w *Workspace) RepoPath(repo manifest.Repo) string {
	return w.Path(repo.Dir())
}

// ParticipantDir maps a changeset participant name onto its working tree.
//
// Two kinds of name resolve: a repository in `repos:`, and
// changeset.WorkspaceParticipant, the root itself. Any other name is unknown,
// or a mistyped repository would be taken for something real. It is the one
// lookup both the commands and lint go through, because a rule that resolved
// names differently from the command that wrote the record would check a
// different tree than the one the record describes.
func (w *Workspace) ParticipantDir(name string) (string, bool) {
	if name == changeset.WorkspaceParticipant {
		return w.Root, true
	}
	repo, ok := w.Manifest.Find(name)
	if !ok {
		return "", false
	}
	return w.RepoPath(repo), true
}

// Path joins workspace-relative parts onto the root, containing the result.
// "../../etc" resolves to <root>/etc rather than escaping.
func (w *Workspace) Path(parts ...string) string {
	joined := filepath.Join(parts...)
	contained := filepath.Clean(string(filepath.Separator) + joined)
	return filepath.Join(w.Root, strings.TrimPrefix(contained, string(filepath.Separator)))
}

// Rel makes an absolute path readable in output by expressing it relative to
// the workspace root.
func (w *Workspace) Rel(path string) string {
	rel, err := filepath.Rel(w.Root, path)
	if err != nil {
		return path
	}
	return rel
}

// StateDir is where vat keeps derived, regenerable local state such as the
// metrics ledger. Nothing canonical is ever stored here.
func (w *Workspace) StateDir() string { return filepath.Join(w.Root, ".vat") }

// ChangesetsDir holds the multi-repository completion records.
func (w *Workspace) ChangesetsDir() string { return filepath.Join(w.Root, "changesets") }

// EvidenceDir holds evidence packets handed to workers.
func (w *Workspace) EvidenceDir() string { return filepath.Join(w.Root, "evidence") }

// BrainPath returns the absolute path of the brain repository, when the
// workspace has adopted one.
func (w *Workspace) BrainPath() (string, bool) {
	repo, ok := w.Manifest.BrainRepo()
	if !ok {
		return "", false
	}
	return w.RepoPath(repo), true
}

// SaveManifest validates and writes the manifest back to disk.
func (w *Workspace) SaveManifest(next manifest.Manifest) error {
	// The comparison below narrows the window; the lock closes it. Without one,
	// two commands can both read the old file before either writes, and both
	// then pass a check that was true when they made it — which is how eight
	// concurrent `vat repo add` calls left two entries and reported eight
	// successes.
	//
	// Held for the read and the write and nothing else, so a clone or a commit
	// elsewhere in the command never blocks anybody.
	release, err := lockManifest(w.Root)
	if err != nil {
		return err
	}
	defer release()

	// Refused, never merged. Two commands changing the manifest at once is a
	// state that cannot be resolved safely — nothing here can know whether the
	// other one's entry belongs beside this one — and this tool reports such a
	// state rather than picking a winner in silence.
	current, _, err := fsx.ReadFileIfExists(w.ManifestPath())
	if err != nil {
		return err
	}
	if w.read != nil && !bytes.Equal(current, w.read) {
		return fmt.Errorf(
			"%s changed since this command read it; nothing was written. Re-run it", manifest.FileName)
	}
	if err := manifest.Save(w.ManifestPath(), next); err != nil {
		return err
	}
	// The workspace now describes what it just wrote, so a command that saves
	// and then keeps working — `vat repo new` renders from the same one — is not
	// refused by its own write.
	written, _, err := fsx.ReadFileIfExists(w.ManifestPath())
	if err != nil {
		return err
	}
	w.Manifest, w.read = next, written
	return nil
}

// SaveRequires rewrites only the requires.vat scalar of the manifest on disk.
//
// SaveManifest re-encodes the whole file, which a reviewer would see as every
// comment and quote in it changing. This keeps every other byte and the file's
// permission bits, and holds the same lock and the same comparison with what
// was read, so a manifest edited since this command opened it is refused
// rather than overwritten.
func (w *Workspace) SaveRequires(next manifest.Requires) error {
	release, err := lockManifest(w.Root)
	if err != nil {
		return err
	}
	defer release()

	body, mode, changed, err := w.requiresRewrite(next)
	if err != nil || !changed {
		return err
	}
	if err := fsx.WriteFileAtomic(w.ManifestPath(), body, mode); err != nil {
		return err
	}
	w.Manifest, w.read = manifest.WithRequires(w.Manifest, next), body
	return nil
}

// ProveRequires answers whether SaveRequires could write next, writing
// nothing. A command that must write nothing unless the widening lands asks
// this before its first write, so a form the splice refuses is found before
// any other file changes, not after.
func (w *Workspace) ProveRequires(next manifest.Requires) error {
	_, _, _, err := w.requiresRewrite(next)
	return err
}

// requiresRewrite computes the bytes SaveRequires would write from what is on
// disk now, and the permission bits to write them with.
func (w *Workspace) requiresRewrite(next manifest.Requires) ([]byte, os.FileMode, bool, error) {
	info, err := os.Lstat(w.ManifestPath())
	if err != nil {
		return nil, 0, false, err
	}
	// Replacing a link with a regular file would silently detach the manifest
	// from wherever the team keeps it; writing through it would change a file
	// outside the workspace.
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, 0, false, fmt.Errorf(
			"%s is a symbolic link, and vat rewrites requires.vat only in a regular file", manifest.FileName)
	}
	current, err := os.ReadFile(w.ManifestPath())
	if err != nil {
		return nil, 0, false, err
	}
	if w.read == nil || !bytes.Equal(current, w.read) {
		return nil, 0, false, fmt.Errorf(
			"%s changed since this command read it; nothing was written. Re-run it", manifest.FileName)
	}
	body, err := manifest.RewriteRequires(current, w.Manifest.Requires, next)
	if err != nil {
		return nil, 0, false, err
	}
	return body, info.Mode().Perm(), !bytes.Equal(body, current), nil
}

// Select resolves a selector against the manifest.
func (w *Workspace) Select(sel manifest.Selector) ([]manifest.Repo, error) {
	return w.Manifest.Select(sel)
}

// Exists reports whether a repository's directory is present on disk.
func (w *Workspace) Exists(repo manifest.Repo) bool {
	info, err := os.Stat(w.RepoPath(repo))
	return err == nil && info.IsDir()
}
