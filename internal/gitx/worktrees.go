package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runRaw executes git like Run but returns stdout untouched.
//
// Run trims its output, which is right for a single value and wrong for a
// NUL-separated list: a path ending in a space or a newline is a real path, and
// trimming it names a directory that does not exist.
func runRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = commandEnv(ctx)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), &CommandError{Args: args, Dir: dir, Stderr: stderr.String(), Err: err}
	}
	return stdout.Bytes(), nil
}

// quietNegative reports whether err is git exiting 1 with nothing on stderr,
// which is how config, symbolic-ref and merge-base say "no" rather than "broken".
func quietNegative(err error) bool {
	var commandErr *CommandError
	var exitErr *exec.ExitError
	return errors.As(err, &commandErr) && errors.As(commandErr.Err, &exitErr) &&
		exitErr.ExitCode() == 1 && strings.TrimSpace(commandErr.Stderr) == ""
}

// Worktree is one entry of `git worktree list`.
type Worktree struct {
	// Path is the directory git registered, exactly as it recorded it.
	Path string
	// Head is the commit checked out there; empty in a bare entry.
	Head string
	// Branch is the short branch name; empty when detached.
	Branch   string
	Detached bool
	Bare     bool
	Locked   bool
	// Prunable is git's own judgement that the entry's directory is gone.
	Prunable bool
	// Main is the repository's primary working tree, the first entry.
	Main bool
}

// Worktrees lists every working tree registered with the repository at dir.
func Worktrees(ctx context.Context, dir string) ([]Worktree, error) {
	out, err := runRaw(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return parseWorktrees(out)
}

// parseWorktrees reads porcelain -z output: one attribute per NUL-terminated
// field, an empty field between entries.
func parseWorktrees(out []byte) ([]Worktree, error) {
	var trees []Worktree
	var current *Worktree
	for _, field := range strings.Split(string(out), "\x00") {
		if field == "" {
			current = nil
			continue
		}
		key, value, _ := strings.Cut(field, " ")
		if key == "worktree" {
			trees = append(trees, Worktree{Path: value, Main: len(trees) == 0})
			current = &trees[len(trees)-1]
			continue
		}
		if current == nil {
			return nil, fmt.Errorf("worktree list: attribute %q before any worktree", key)
		}
		switch key {
		case "HEAD":
			current.Head = value
		case "branch":
			current.Branch = strings.TrimPrefix(value, "refs/heads/")
		case "detached":
			current.Detached = true
		case "bare":
			current.Bare = true
		case "locked":
			current.Locked = true
		case "prunable":
			current.Prunable = true
		}
	}
	return trees, nil
}

// CommonDir returns the repository's common git directory, absolute and with
// symlinks resolved, so two working trees of one repository compare equal.
func CommonDir(ctx context.Context, dir string) (string, error) {
	out, err := Run(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(out)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

// RemoveWorktree unregisters a linked working tree and deletes its directory.
//
// Never with --force: git then refuses a tree with modifications or untracked
// files, which is the last guard if the tree changed after it was judged.
func RemoveWorktree(ctx context.Context, dir, path string) error {
	_, err := Run(ctx, dir, "worktree", "remove", "--", path)
	return err
}

// HiddenIndexEntries counts the paths in dir's index that `git status` does
// not look at: every assume-unchanged entry, and every skip-worktree entry
// whose file exists in the working tree. Names are never returned.
//
// Status trusts both bits, so an edit under either is invisible to it and to
// a non-forced `git worktree remove`. A sparse checkout's skipped paths are
// absent from disk and hide nothing.
func HiddenIndexEntries(ctx context.Context, dir string) (int, error) {
	out, err := runRaw(ctx, dir, "ls-files", "-v", "-z")
	if err != nil {
		return 0, err
	}
	count := 0
	for _, entry := range strings.Split(string(out), "\x00") {
		if len(entry) < 3 || entry[1] != ' ' {
			continue
		}
		tag, name := entry[0], entry[2:]
		switch {
		case tag >= 'a' && tag <= 'z':
			count++
		case tag == 'S':
			if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
				count++
			}
		}
	}
	return count, nil
}

// holdsRepository reports whether a walked entry is, or directly holds, a
// `.git` marker. The name is compared ignoring case and the file system is
// asked as well: on a case-insensitive one git opens `.GIT` when it asks for
// `.git`, and only the file system knows every spelling it folds together.
func holdsRepository(path string, d fs.DirEntry) bool {
	if strings.EqualFold(d.Name(), ".git") {
		return true
	}
	if !d.IsDir() {
		return false
	}
	_, err := os.Lstat(filepath.Join(path, ".git"))
	return err == nil
}

// errFound stops a directory walk at the first match.
var errFound = errors.New("found")

// IgnoredRepository reports whether any ignored path in dir is, or holds at
// any depth, a `.git` entry in any case: another repository, whose objects may be the
// only copy of its work. Symbolic links are not followed, and the walk stops
// at the first one.
func IgnoredRepository(ctx context.Context, dir string) (bool, error) {
	out, err := runRaw(ctx, dir, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return false, err
	}
	for _, entry := range strings.Split(string(out), "\x00") {
		if entry == "" {
			continue
		}
		root := filepath.Join(dir, filepath.FromSlash(strings.TrimSuffix(entry, "/")))
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if holdsRepository(path, d) {
				return errFound
			}
			return nil
		})
		switch {
		case errors.Is(err, errFound):
			return true, nil
		case err != nil:
			return false, err
		}
	}
	return false, nil
}
