// Package gitx wraps the git command line. vat shells out rather than linking a
// git library so that a user's own git configuration, credential helpers, and
// hooks apply unchanged — the workspace must behave the same whether a human or
// vat drives it.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ErrNotRepository is returned when a directory has no git repository.
var ErrNotRepository = errors.New("not a git repository")

// ErrRevisionNotFound is returned when a revision a comparison must be made
// against is not present in the repository. It is separate from a negative
// answer: "the ref is not here" and "the commit is not on it" are different
// facts, and a caller that renders them the same way says something false.
var ErrRevisionNotFound = errors.New("revision not found")

// CommandError carries the failing git invocation and its stderr, so callers
// can report what git actually said instead of a generic exit status.
type CommandError struct {
	Args   []string
	Dir    string
	Stderr string
	Err    error
}

// Error redacts before it formats. A failing `git push` puts the remote URL in
// both the arguments and git's own stderr, and this string is printed by every
// command that surfaces a git failure.
func (e *CommandError) Error() string {
	detail := Redact(strings.TrimSpace(e.Stderr))
	if detail == "" {
		detail = Redact(e.Err.Error())
	}
	args := make([]string, len(e.Args))
	for i, arg := range e.Args {
		args[i] = Redact(arg)
	}
	return fmt.Sprintf("git %s (in %s): %s", strings.Join(args, " "), e.Dir, detail)
}

func (e *CommandError) Unwrap() error { return e.Err }

// Run executes git in dir and returns trimmed stdout.
func Run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	// Keep git non-interactive: a prompt inside a parallel sync would hang the
	// whole workspace with no indication of which repository is waiting.
	cmd.Env = commandEnv(ctx)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return strings.TrimSpace(stdout.String()), &CommandError{
			Args: args, Dir: dir, Stderr: stderr.String(), Err: err,
		}
	}
	return strings.TrimSpace(stdout.String()), nil
}

// commandEnv is the environment of every git command vat runs.
func commandEnv(ctx context.Context) []string {
	env := ChildEnv(os.Environ())
	if ctx.Value(landingProof{}) != nil {
		env = withoutConfigEntries(withoutVariables(env, landingProofVariables))
		env = append(env, "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1")
		// A configured file-system monitor is a program git starts on a status
		// read, and it can write; a read-only plan must start nothing. The
		// configuration variables are already cleared here, so this pair is
		// the only one in effect.
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.fsmonitor", "GIT_CONFIG_VALUE_0=false")
	}
	return append(env,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
	)
}

type landingProof struct{}

// ForLandingProof returns a context under which every git command reads
// history as the repository's own objects record it: no replacement objects,
// none of the variables git names as repository-local
// (`git rev-parse --local-env-vars`) that ChildEnv leaves in place, no
// lazy fetch of a missing object from a promisor remote, and no file-system
// monitor (`core.fsmonitor=false`).
//
// A local replacement, an alternate grafts file or an inherited shallow file
// can graft unpublished work under a published commit, and a command that
// deletes what it judged landed must not be shown that graph. A lazy fetch
// would let a lookup bring in what the command's own fetch did not, and would
// write to a repository a read-only plan promised to leave alone. It is opt-in
// because other commands have always read history the way the user's git
// shows it.
func ForLandingProof(ctx context.Context) context.Context {
	return context.WithValue(ctx, landingProof{}, true)
}

// landingProofVariables are the repository-local variables ChildEnv keeps.
// The configuration variables are among them because configuration passed
// through the environment applies to every command and is invisible in the
// repository the judgement is about.
var landingProofVariables = map[string]bool{
	"GIT_CONFIG":             true,
	"GIT_CONFIG_PARAMETERS":  true,
	"GIT_CONFIG_COUNT":       true,
	"GIT_IMPLICIT_WORK_TREE": true,
	"GIT_GRAFT_FILE":         true,
	"GIT_NO_REPLACE_OBJECTS": true,
	"GIT_REPLACE_REF_BASE":   true,
	"GIT_SHALLOW_FILE":       true,
	"GIT_NO_LAZY_FETCH":      true,
}

// withoutConfigEntries drops the numbered GIT_CONFIG_KEY_<n> and
// GIT_CONFIG_VALUE_<n> pairs, which a count set here would otherwise pick up.
func withoutConfigEntries(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		if !strings.HasPrefix(kv, "GIT_CONFIG_KEY_") && !strings.HasPrefix(kv, "GIT_CONFIG_VALUE_") {
			out = append(out, kv)
		}
	}
	return out
}

func withoutVariables(environ []string, names map[string]bool) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !names[name] {
			out = append(out, kv)
		}
	}
	return out
}

// repositoryLocalVariables are the variables git exports to name one
// repository. vat always names the repository by directory, so an inherited
// value can only point a command at the wrong one: inside a git hook, git sets
// GIT_DIR to the hook's repository and every read would land there.
var repositoryLocalVariables = map[string]bool{
	"GIT_DIR":                          true,
	"GIT_WORK_TREE":                    true,
	"GIT_INDEX_FILE":                   true,
	"GIT_COMMON_DIR":                   true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_PREFIX":                       true,
	"GIT_NAMESPACE":                    true,
}

// ChildEnv returns environ without git's repository-local variables and with
// VAT_ACTIVE=1, which lets a hook vat installs recognise that vat itself
// started the git command and not run again. environ is not modified.
func ChildEnv(environ []string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if repositoryLocalVariables[name] || name == "VAT_ACTIVE" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "VAT_ACTIVE=1")
}

// AuthorIdentity reads the identity effective in this repository, including
// local overrides. A partial identity cannot attribute a review; without git,
// identity is unset so callers that allow unattributed records can proceed.
func AuthorIdentity(ctx context.Context, dir string) (string, error) {
	values := make([]string, 2)
	for i, key := range []string{"user.name", "user.email"} {
		value, err := Run(ctx, dir, "config", "--get", key)
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return "", nil
			}
			var commandErr *CommandError
			var exitErr *exec.ExitError
			if errors.As(err, &commandErr) && errors.As(commandErr.Err, &exitErr) && exitErr.ExitCode() == 1 {
				continue
			}
			return "", err
		}
		if strings.ContainsAny(value, "\r\n") {
			return "", fmt.Errorf("git %s must be one line", key)
		}
		values[i] = strings.TrimSpace(value)
	}
	if values[0] == "" || values[1] == "" {
		return "", nil
	}
	return fmt.Sprintf("%s <%s>", values[0], values[1]), nil
}

// Available reports whether a git executable is on PATH.
func Available() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// Version returns git's reported version string.
func Version(ctx context.Context) (string, error) {
	out, err := Run(ctx, ".", "--version")
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(out, "git version "), nil
}

// IsRepository reports whether dir is the root of a git working tree. A nested
// path inside another repository is deliberately not accepted: the workspace
// expects each governed directory to own its own .git.
func IsRepository(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && (info.IsDir() || info.Mode().IsRegular())
}

// RemoteURL returns the configured URL of the named remote.
func RemoteURL(ctx context.Context, dir, remote string) (string, error) {
	return Run(ctx, dir, "remote", "get-url", remote)
}

// CurrentBranch returns the checked-out branch, or an empty string when HEAD is
// detached.
func CurrentBranch(ctx context.Context, dir string) (string, error) {
	out, err := Run(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		var cmdErr *CommandError
		// A detached HEAD is a normal state, not an error to propagate.
		if errors.As(err, &cmdErr) && strings.TrimSpace(cmdErr.Stderr) == "" {
			return "", nil
		}
		return "", err
	}
	return out, nil
}

// HeadRevision returns the full commit hash at HEAD.
func HeadRevision(ctx context.Context, dir string) (string, error) {
	return Run(ctx, dir, "rev-parse", "HEAD")
}

// ShortRevision returns the abbreviated commit hash at the given revision.
func ShortRevision(ctx context.Context, dir, rev string) (string, error) {
	return Run(ctx, dir, "rev-parse", "--short", rev)
}

// IsDirty reports whether the working tree has uncommitted changes, including
// untracked files.
func IsDirty(ctx context.Context, dir string) (bool, error) {
	out, err := Run(ctx, dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// HasLocalModifications reports whether tracked files differ from HEAD or the
// index. It excludes untracked files on purpose: a fast-forward cannot destroy
// one, because git refuses the merge and errors rather than overwriting it.
//
// IsDirty is the question the commands that delete or move a tree ask, where an
// untracked file is exactly the thing at risk. This is the question a
// fast-forward asks.
func HasLocalModifications(ctx context.Context, dir string) (bool, error) {
	out, err := Run(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// WorkingTreeChanges returns the paths git reports as changed, tracked and
// untracked alike, at most limit of them, plus how many were left unnamed.
//
// "the working tree is dirty" is one word where the finding is a list, and a
// person facing that refusal has to go and run git themselves to learn what it
// means.
func WorkingTreeChanges(ctx context.Context, dir string, limit int) (paths []string, remaining int, err error) {
	out, err := Run(ctx, dir, "status", "--porcelain")
	if err != nil {
		return nil, 0, err
	}
	for _, line := range strings.Split(out, "\n") {
		// Porcelain v1 is two status columns and then the path, but Run trims
		// its output, so the first line of an unstaged change arrives without
		// its leading space and fixed columns cut a character off the name.
		// Split on the first space instead: the status field never holds one.
		trimmed := strings.TrimSpace(line)
		_, path, ok := strings.Cut(trimmed, " ")
		if !ok {
			continue
		}
		path = strings.TrimSpace(path)
		// A rename reads "old -> new"; the new name is the one on disk.
		if _, to, isRename := strings.Cut(path, " -> "); isRename {
			path = to
		}
		if path = strings.Trim(path, `"`); path != "" {
			paths = append(paths, path)
		}
	}
	if limit > 0 && len(paths) > limit {
		return paths[:limit], len(paths) - limit, nil
	}
	return paths, 0, nil
}

// IsTracked reports whether a path is in the repository's index.
//
// Without --error-unmatch, git answers by printing the path or printing
// nothing, and exits zero either way. That keeps "not tracked" an answer and
// leaves a non-zero exit meaning what it should: the question could not be
// asked.
func IsTracked(ctx context.Context, dir, path string) (bool, error) {
	out, err := Run(ctx, dir, "ls-files", "--", path)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// UninitialisedSubmodules returns the submodule paths a repository declares but
// has never checked out. Each one is an empty directory that every build reads
// as a missing dependency, and the clone vat performs does not recurse.
//
// No network: the answer comes from the index and the .git directory.
func UninitialisedSubmodules(ctx context.Context, dir string) ([]string, error) {
	out, err := Run(ctx, dir, "submodule", "status")
	if err != nil {
		return nil, err
	}
	var pending []string
	for _, line := range strings.Split(out, "\n") {
		// A leading "-" is git's own marker for "not initialised". A trimmed
		// line cannot carry it, so the raw line is what gets tested — and Run
		// trims the output, which strips it from the first line. Restore the
		// distinction by testing the trimmed line for the marker instead.
		trimmed := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(trimmed, "-") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(trimmed, "-"))
		if len(fields) < 2 {
			continue
		}
		pending = append(pending, fields[1])
	}
	return pending, nil
}

// HasRef reports whether a ref such as refs/remotes/origin/main resolves.
func HasRef(ctx context.Context, dir, ref string) bool {
	_, err := Run(ctx, dir, "show-ref", "--verify", "--quiet", ref)
	return err == nil
}

// Divergence is how far a local branch has moved away from its upstream.
type Divergence struct {
	Ahead  int
	Behind int
}

// Diverged reports whether both sides hold commits the other does not.
func (d Divergence) Diverged() bool { return d.Ahead > 0 && d.Behind > 0 }

// InSync reports whether the two refs point at the same commit.
func (d Divergence) InSync() bool { return d.Ahead == 0 && d.Behind == 0 }

// AheadBehind counts commits between local and upstream.
func AheadBehind(ctx context.Context, dir, local, upstream string) (Divergence, error) {
	out, err := Run(ctx, dir, "rev-list", "--left-right", "--count",
		fmt.Sprintf("%s...%s", local, upstream))
	if err != nil {
		return Divergence{}, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return Divergence{}, fmt.Errorf("unexpected rev-list output %q in %s", out, dir)
	}
	ahead, err := strconv.Atoi(fields[0])
	if err != nil {
		return Divergence{}, fmt.Errorf("parse ahead count %q: %w", fields[0], err)
	}
	behind, err := strconv.Atoi(fields[1])
	if err != nil {
		return Divergence{}, fmt.Errorf("parse behind count %q: %w", fields[1], err)
	}
	return Divergence{Ahead: ahead, Behind: behind}, nil
}

// IsAncestor reports whether one revision is reachable from another.
//
// This is what lets vat judge that a change has actually landed without asking
// a forge anything. A pull request is a vendor's idea — GitHub names it one
// thing, GitLab another, Gerrit a third — but "the verified revision is an
// ancestor of the branch this repository ships from" is the same sentence
// everywhere git runs, and it is exactly the sentence a changeset is making.
//
// The two arguments are not symmetrical, and conflating them was a defect.
// An *ancestor* that is not present is a clean negative: a rewritten, dropped,
// or never-pushed commit is precisely the case the caller needs to hear about,
// and it is not a malfunction. A *descendant* that is not present means the
// question cannot be answered at all — a tracking ref that was never fetched,
// or a default branch this repository does not have — and reporting that as
// "not an ancestor" tells the caller something false about the branch rather
// than the truth about the ref.
func IsAncestor(ctx context.Context, dir, ancestor, descendant string) (bool, error) {
	if !RevisionExists(ctx, dir, descendant) {
		return false, fmt.Errorf("%w: %s", ErrRevisionNotFound, descendant)
	}
	if !RevisionExists(ctx, dir, ancestor) {
		return false, nil
	}
	if _, err := Run(ctx, dir, "merge-base", "--is-ancestor", "--", ancestor, descendant); err != nil {
		// git exits 1 for "not an ancestor" and prints nothing. Anything
		// carrying stderr is a real failure and must not be reported as a
		// clean negative, or a broken repository reads as an unshipped one.
		var cmdErr *CommandError
		if errors.As(err, &cmdErr) && strings.TrimSpace(cmdErr.Stderr) == "" {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Fetch updates remote-tracking refs and prunes deleted ones.
//
// The remote name goes after `--`. Without it git reads a value beginning with
// a dash as one of its own options, and `git fetch --upload-pack=<program>`
// runs that program — so a remote name reaching this from a flag, a manifest,
// or anything an agent composed would be a way to execute arbitrary commands
// through a function whose whole job is to be read-only.
func Fetch(ctx context.Context, dir, remote string) error {
	_, err := Run(ctx, dir, "fetch", "--prune", "--quiet", "--", remote)
	return err
}

// FastForward advances the current branch to upstream, refusing anything that
// would create a merge commit.
func FastForward(ctx context.Context, dir, upstream string) error {
	_, err := Run(ctx, dir, "merge", "--ff-only", upstream)
	return err
}

// Clone copies a repository into dir.
func Clone(ctx context.Context, url, dir string) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	// `--` before the values, so a URL or a directory name beginning with a dash
	// is an argument rather than an option. The manifest refuses such an origin,
	// and this is the second line of that defence at the point git is called.
	_, err := Run(ctx, parent, "clone", "--quiet", "--", url, filepath.Base(dir))
	return err
}

// Init creates a new repository with the given initial branch.
func Init(ctx context.Context, dir, branch string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	_, err := Run(ctx, dir, "init", "--quiet", "--initial-branch", branch)
	return err
}

// AddRemote registers a new remote.
func AddRemote(ctx context.Context, dir, remote, url string) error {
	_, err := Run(ctx, dir, "remote", "add", remote, url)
	return err
}

// UnpushedCommits counts commits on the current branch that no remote-tracking
// ref contains. It is what makes `vat repo remove` refuse to delete work that
// exists only on this machine.
func UnpushedCommits(ctx context.Context, dir string) (int, error) {
	return UnpushedCommitsAt(ctx, dir, "HEAD")
}

// UnpushedCommitsAt counts the commits reachable from rev that no
// remote-tracking ref contains. A branch nobody has checked out still holds
// work, and HEAD would never see it. A revision that starts with a dash is
// refused, because git would read it as an option and count something else.
func UnpushedCommitsAt(ctx context.Context, dir, rev string) (int, error) {
	if strings.HasPrefix(rev, "-") {
		return 0, fmt.Errorf("revision %q must not start with a dash", rev)
	}
	out, err := Run(ctx, dir, "rev-list", "--count", rev, "--not", "--remotes")
	if err != nil {
		return 0, err
	}
	count, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("parse unpushed count %q: %w", out, err)
	}
	return count, nil
}

// CommitsBetween counts the commits reachable from `to` but not from `from`.
//
// The range is deliberately one-way. AheadBehind answers the symmetrical
// question about two branches; this answers "how far has this repository
// travelled since the revision a claim was read from", which is a different
// question and has a different wrong answer.
//
// A missing revision is an error rather than a count of zero. A rewritten or
// dropped commit is exactly the case a caller must hear about, and reporting it
// as zero would let a claim whose evidence no longer exists read as current.
func CommitsBetween(ctx context.Context, dir, from, to string) (int, error) {
	out, err := Run(ctx, dir, "rev-list", "--count", fmt.Sprintf("%s..%s", from, to))
	if err != nil {
		return 0, err
	}
	count, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("parse commit count %q: %w", out, err)
	}
	return count, nil
}

// ChangedPaths lists the files a revision range touched, optionally narrowed to
// a pathspec.
//
// This is what separates "the repository moved" from "the evidence moved". A
// claim pinned to a file in a repository that has since taken two hundred
// unrelated commits has not lost its evidence, and a rule that cannot tell the
// two apart reports every claim in a busy workspace.
//
// The pathspec goes after `--`. Without it git reads a value beginning with a
// dash as one of its own options, and a path arriving here comes out of a
// record that an agent may have written.
func ChangedPaths(ctx context.Context, dir, from, to string, pathspec ...string) ([]string, error) {
	args := make([]string, 0, 4+len(pathspec))
	args = append(args, "diff", "--name-only", fmt.Sprintf("%s..%s", from, to), "--")
	args = append(args, pathspec...)
	out, err := Run(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// StashCount returns how many stash entries the repository holds. Stashes are
// invisible to `git status`, so removing a repository without checking them
// loses work silently.
func StashCount(ctx context.Context, dir string) (int, error) {
	out, err := Run(ctx, dir, "stash", "list")
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(out) == "" {
		return 0, nil
	}
	return len(strings.Split(out, "\n")), nil
}

// LastCommitDate returns the committer date of HEAD in RFC3339 form.
func LastCommitDate(ctx context.Context, dir string) (string, error) {
	return Run(ctx, dir, "log", "-1", "--format=%cI")
}

// FileAtRevision returns a file's content at a specific revision without
// touching the working tree.
func FileAtRevision(ctx context.Context, dir, rev, path string) (string, error) {
	return Run(ctx, dir, "show", fmt.Sprintf("%s:%s", rev, path))
}

// RevisionExists reports whether a commit-ish resolves in the repository.
func RevisionExists(ctx context.Context, dir, rev string) bool {
	_, err := Run(ctx, dir, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	return err == nil
}

// ToplevelOf returns the working-tree root containing dir, if any.
func ToplevelOf(ctx context.Context, dir string) (string, error) {
	out, err := Run(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", ErrNotRepository
	}
	return out, nil
}

// NormaliseURL reduces cosmetic differences between two spellings of the same
// remote so a comparison does not report a mismatch for a trailing ".git" or a
// scp-style SSH address. It is only used for comparison, never for rewriting a
// configured remote: an actual mismatch is treated as a supply-chain signal.
//
// Two things are deliberately preserved. The path keeps its case, because on a
// case-sensitive host "acme/Payments" and "acme/payments" are different
// repositories. And "http" is not folded into "https", because silently
// accepting a downgrade to an unauthenticated transport is exactly the
// substitution this comparison exists to catch.
func NormaliseURL(url string) string {
	trimmed := strings.TrimSpace(url)
	trimmed = strings.TrimSuffix(trimmed, "/")
	trimmed = strings.TrimSuffix(trimmed, ".git")
	trimmed = stripUserinfo(trimmed)

	scheme := "ssh"
	switch {
	case strings.HasPrefix(trimmed, "git@"):
		if host, path, ok := strings.Cut(strings.TrimPrefix(trimmed, "git@"), ":"); ok {
			trimmed = host + "/" + path
		}
	case strings.HasPrefix(trimmed, "ssh://"):
		trimmed = strings.TrimPrefix(trimmed, "ssh://")
	case strings.HasPrefix(trimmed, "https://"):
		scheme, trimmed = "https", strings.TrimPrefix(trimmed, "https://")
	case strings.HasPrefix(trimmed, "http://"):
		scheme, trimmed = "http", strings.TrimPrefix(trimmed, "http://")
	default:
		scheme = "file"
	}
	// SSH and HTTPS are two authenticated routes to the same repository, so
	// they compare equal; plain HTTP does not.
	if scheme == "ssh" {
		scheme = "https"
	}

	host, path, _ := strings.Cut(trimmed, "/")
	return scheme + "://" + strings.ToLower(host) + "/" + path
}

// stripUserinfo removes any "user:token@" prefix from the authority.
func stripUserinfo(url string) string {
	scheme, rest, ok := strings.Cut(url, "://")
	if !ok {
		return url
	}
	authority, remainder, hasPath := strings.Cut(rest, "/")
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		authority = authority[at+1:]
	}
	if hasPath {
		return scheme + "://" + authority + "/" + remainder
	}
	return scheme + "://" + authority
}

// credentialInURL matches the userinfo of any URL, wherever it appears in a
// larger string. An scp-style address ("git@host:path") is deliberately not
// matched: it carries a user name and never a secret.
var credentialInURL = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s]*@`)

// Redact removes credentials from anything that may contain a URL.
//
// A remote can carry a token in its authority ("https://x-token:ghp_...@host").
// vat reports a remote mismatch by showing both URLs, and git's own stderr
// quotes the remote it failed to reach — neither may become the one place a
// credential is disclosed. It takes any string, not only a bare URL, because
// the strings that leak are error messages with a URL somewhere inside them.
func Redact(text string) string {
	return credentialInURL.ReplaceAllString(text, "${1}***@")
}

// WithoutCredentials returns a URL with any userinfo removed rather than
// masked, for recording rather than printing. The manifest is committed, so it
// holds identity and never access.
func WithoutCredentials(url string) string {
	trimmed := strings.TrimSpace(url)
	scheme, rest, ok := strings.Cut(trimmed, "://")
	if !ok {
		// The scp-like form, git@host:path. There is nowhere in it to put a
		// password, and the user is the login.
		return trimmed
	}
	authority, _, _ := strings.Cut(rest, "/")
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return trimmed
	}
	// A bare user name over SSH is the login, not a secret:
	// `ssh://git@github.com/acme/x.git` is the URL every forge publishes, and
	// removing `git` leaves one that does not authenticate — written into the
	// file the workspace is rebuilt from. A password goes whatever the scheme,
	// and userinfo over http goes because that is how a token is carried.
	//
	// Kept apart from stripUserinfo, which always removes: that one answers
	// whether two spellings name the same repository, and the login is noise
	// for that question and the whole point of this one.
	if keepsLogin(scheme, authority[:at]) {
		return trimmed
	}
	return stripUserinfo(trimmed)
}

// SameRemote reports whether two URLs designate the same repository.
func SameRemote(a, b string) bool { return NormaliseURL(a) == NormaliseURL(b) }

// HaveCommonAncestor reports whether two revisions share any history.
//
// They do not when the upstream was rewritten and force-pushed: the branch is
// then not a divergence to reconcile but a different history under the same
// name, and telling somebody to inspect the difference sends them to compare two
// unrelated trees.
func HaveCommonAncestor(ctx context.Context, dir, a, b string) (bool, error) {
	out, err := Run(ctx, dir, "merge-base", "--", a, b)
	if err != nil {
		var cmdErr *CommandError
		// git exits 1 with nothing on stderr when there is simply no base. That
		// is the answer, not a failure to get one.
		if errors.As(err, &cmdErr) && strings.TrimSpace(cmdErr.Stderr) == "" {
			return false, nil
		}
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// RemoteNames returns the remotes configured in a clone, sorted as git reports
// them. It is read-only, like everything else that touches a remote here: vat
// never rewrites one, because a mismatch is a supply-chain signal rather than a
// configuration error to smooth over.
func RemoteNames(ctx context.Context, dir string) ([]string, error) {
	out, err := Run(ctx, dir, "remote")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSpace(line); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// InterruptedOperation names a git operation the repository stopped part of the
// way through — "merge", "rebase", "cherry-pick", "revert", or "bisect" — and
// returns an empty string when there is none.
//
// Every one of these leaves an ordinary dirty tree behind, and reporting it as
// only that invites the obvious reaction: commit the changes to clear the way.
// What gets committed is a file full of conflict markers, or a rebase abandoned
// halfway. git itself calls the state out; so should anything that reports on a
// working tree.
//
// Read from the control files rather than by parsing `git status`, because those
// are what git checks and their names have not moved in a decade.
func InterruptedOperation(dir string) string {
	gitDir := filepath.Join(dir, ".git")
	// A worktree or submodule keeps a file here naming the real directory.
	if content, err := os.ReadFile(gitDir); err == nil {
		if pointed, ok := strings.CutPrefix(strings.TrimSpace(string(content)), "gitdir: "); ok {
			gitDir = pointed
			if !filepath.IsAbs(gitDir) {
				gitDir = filepath.Join(dir, gitDir)
			}
		}
	}
	for _, operation := range []struct{ marker, name string }{
		// Ordered by how specific the marker is: a rebase leaves a directory,
		// and REVERT_HEAD and CHERRY_PICK_HEAD can both sit beside MERGE_HEAD.
		{"rebase-merge", "rebase"},
		{"rebase-apply", "rebase"},
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"REVERT_HEAD", "revert"},
		{"MERGE_HEAD", "merge"},
		{"BISECT_LOG", "bisect"},
	} {
		if _, err := os.Stat(filepath.Join(gitDir, operation.marker)); err == nil {
			return operation.name
		}
	}
	return ""
}

// Ignores reports whether git in dir would exclude the given relative path.
//
// Asked of git rather than by reading .gitignore, because the answer depends on
// every ignore file above it, the repository's own exclude file, and the user's
// global configuration — and this tool reports what is true rather than what a
// single file appears to say.
func Ignores(ctx context.Context, dir, relative string) bool {
	_, err := Run(ctx, dir, "check-ignore", "--quiet", "--", relative)
	return err == nil
}

// keepsLogin reports whether userinfo is an address rather than a secret.
func keepsLogin(scheme, userinfo string) bool {
	if strings.Contains(userinfo, ":") {
		return false
	}
	switch strings.ToLower(scheme) {
	case "ssh", "git+ssh", "git":
		return true
	default:
		return false
	}
}
