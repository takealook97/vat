package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Branch is a local branch with the upstream its configuration names.
type Branch struct {
	Name string
	Tip  string
	// UpstreamRemote and UpstreamBranch come from branch.<name>.remote and
	// branch.<name>.merge. Both are empty when no upstream is configured.
	UpstreamRemote string
	UpstreamBranch string
}

// LocalBranches lists every branch under refs/heads with its tip and the
// upstream read from configuration.
//
// The upstream is read rather than inferred from a same-named tracking ref: a
// local branch and a remote branch can share a name and nothing else.
func LocalBranches(ctx context.Context, dir string) ([]Branch, error) {
	out, err := runRaw(ctx, dir, "for-each-ref", "--format=%(refname)%00%(objectname)", "refs/heads")
	if err != nil {
		return nil, err
	}
	upstreams, err := branchConfig(ctx, dir)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	branches := make([]Branch, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		ref, tip, ok := strings.Cut(line, "\x00")
		if !ok {
			return nil, fmt.Errorf("for-each-ref: unexpected line %q", line)
		}
		name := strings.TrimPrefix(ref, "refs/heads/")
		up := upstreams[name]
		branches = append(branches, Branch{
			Name: name, Tip: tip,
			UpstreamRemote: up[0],
			UpstreamBranch: strings.TrimPrefix(up[1], "refs/heads/"),
		})
	}
	return branches, nil
}

// branchConfig reads branch.*.remote and branch.*.merge in one call.
func branchConfig(ctx context.Context, dir string) (map[string][2]string, error) {
	out, err := runRaw(ctx, dir, "config", "-z", "--get-regexp", `^branch\..*\.(remote|merge)$`)
	result := map[string][2]string{}
	if err != nil {
		if quietNegative(err) {
			return result, nil
		}
		return nil, err
	}
	for _, entry := range strings.Split(string(out), "\x00") {
		if entry == "" {
			continue
		}
		key, value, _ := strings.Cut(entry, "\n")
		rest := strings.TrimPrefix(key, "branch.")
		switch {
		case strings.HasSuffix(rest, ".remote"):
			name := strings.TrimSuffix(rest, ".remote")
			current := result[name]
			current[0] = value
			result[name] = current
		case strings.HasSuffix(rest, ".merge"):
			name := strings.TrimSuffix(rest, ".merge")
			current := result[name]
			current[1] = value
			result[name] = current
		}
	}
	return result, nil
}

// ReflogCount returns how many reflog entries a local branch has. A branch
// with no reflog at all is an error, not zero.
func ReflogCount(ctx context.Context, dir, branch string) (int, error) {
	out, err := Run(ctx, dir, "reflog", "show", "--format=%H", "refs/heads/"+branch, "--")
	if err != nil {
		return 0, err
	}
	if out == "" {
		return 0, nil
	}
	return len(strings.Split(out, "\n")), nil
}

// RemoteHeads asks the remote itself for the tip of every branch it holds.
// It contacts the network, and writes nothing locally.
func RemoteHeads(ctx context.Context, dir, remote string) (map[string]string, error) {
	out, err := Run(ctx, dir, "ls-remote", "--heads", "--", remote)
	if err != nil {
		return nil, err
	}
	heads := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		tip, ref, ok := strings.Cut(line, "\t")
		if !ok {
			return nil, fmt.Errorf("ls-remote: unexpected line %q", line)
		}
		heads[strings.TrimPrefix(ref, "refs/heads/")] = tip
	}
	return heads, nil
}

// FetchKeepingRefs fetches one remote without pruning.
//
// Unlike Fetch, a branch deleted on the remote keeps its tracking ref: that
// ref can be the last name this clone has for a commit, and a cleaning command
// must not be the thing that drops it. --no-prune also overrides fetch.prune.
func FetchKeepingRefs(ctx context.Context, dir, remote string) error {
	_, err := Run(ctx, dir, "fetch", "--quiet", "--no-prune", "--", remote)
	return err
}

// RemoteDefaultBranch returns the branch refs/remotes/<remote>/HEAD points at,
// and false when that ref is not set.
func RemoteDefaultBranch(ctx context.Context, dir, remote string) (string, bool, error) {
	out, err := Run(ctx, dir, "symbolic-ref", "--quiet", "refs/remotes/"+remote+"/HEAD")
	if err != nil {
		if quietNegative(err) {
			return "", false, nil
		}
		return "", false, err
	}
	return strings.TrimPrefix(out, "refs/remotes/"+remote+"/"), true, nil
}

// RemoteURLs returns a remote's fetch URL and every URL a push to it reaches.
func RemoteURLs(ctx context.Context, dir, remote string) (string, []string, error) {
	fetch, err := Run(ctx, dir, "remote", "get-url", "--", remote)
	if err != nil {
		return "", nil, err
	}
	out, err := Run(ctx, dir, "remote", "get-url", "--push", "--all", "--", remote)
	if err != nil {
		return "", nil, err
	}
	var push []string
	for _, line := range strings.Split(out, "\n") {
		if line != "" {
			push = append(push, line)
		}
	}
	return fetch, push, nil
}

// WorkingTreeEntries counts what `git status` reports in dir, with untracked
// files listed one by one and submodules never ignored, whatever the user's
// configuration hides.
func WorkingTreeEntries(ctx context.Context, dir string) (int, error) {
	out, err := runRaw(ctx, dir, "status", "--porcelain=v1", "-z",
		"--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return 0, err
	}
	return countEntries(out, func(entry string) bool {
		return len(entry) > 3 && entry[2] == ' '
	}), nil
}

// IgnoredFiles counts the ignored files in dir. Names are never returned: an
// ignored file is often a credential, and the count is all a caller needs.
func IgnoredFiles(ctx context.Context, dir string) (int, error) {
	out, err := runRaw(ctx, dir, "ls-files", "--others", "--ignored", "--exclude-standard", "-z")
	if err != nil {
		return 0, err
	}
	return countEntries(out, func(string) bool { return true }), nil
}

// countEntries counts NUL-terminated entries; a rename in status output
// carries its source as an extra field, which counts reports as no entry.
func countEntries(out []byte, isEntry func(string) bool) int {
	count := 0
	for _, entry := range strings.Split(string(out), "\x00") {
		if entry != "" && isEntry(entry) {
			count++
		}
	}
	return count
}

// DeleteBranch removes a local branch only if it still points at tip, then
// drops its branch.<name> configuration.
//
// The old-value guard makes git refuse when the branch moved after it was
// judged, so a commit made in between is never the one deleted.
func DeleteBranch(ctx context.Context, dir, name, tip string) error {
	if _, err := Run(ctx, dir, "update-ref", "-d", "refs/heads/"+name, tip); err != nil {
		return err
	}
	_, err := runRaw(ctx, dir, "config", "--get-regexp", "^branch\\."+regexp.QuoteMeta(name)+"\\.")
	if err != nil {
		if quietNegative(err) {
			return nil
		}
		return err
	}
	_, err = Run(ctx, dir, "config", "--remove-section", "branch."+name)
	return err
}

// DeleteRemoteBranch deletes a branch on the remote only if the remote still
// holds tip there.
//
// The lease names the exact commit: the server refuses the deletion when a
// teammate pushed after the tip was read, which no local check can see.
func DeleteRemoteBranch(ctx context.Context, dir, remote, name, tip string) error {
	ref := "refs/heads/" + name
	_, err := Run(ctx, dir, "push", "--quiet", "--force-with-lease="+ref+":"+tip, "--", remote, ":"+ref)
	return err
}

// FetchRefspecs returns every value of remote.<remote>.fetch, from every
// configuration scope, in the order git reads them. None configured is an
// empty list, not an error.
func FetchRefspecs(ctx context.Context, dir, remote string) ([]string, error) {
	out, err := runRaw(ctx, dir, "config", "-z", "--get-all", "remote."+remote+".fetch")
	if err != nil {
		if quietNegative(err) {
			return []string{}, nil
		}
		return nil, err
	}
	specs := []string{}
	for _, spec := range strings.Split(string(out), "\x00") {
		if spec != "" {
			specs = append(specs, spec)
		}
	}
	return specs, nil
}

// HasCommit reports whether the object rev names is a commit present in the
// repository at dir. Any failure, a missing object included, is false.
func HasCommit(ctx context.Context, dir, rev string) bool {
	_, err := Run(ctx, dir, "cat-file", "-e", rev+"^{commit}")
	return err == nil
}

// PartialClone reports whether the repository is a partial clone: a remote
// with promisor set, a partial-clone filter key present, or the
// extensions.partialclone key present. In such a repository looking up a missing
// object can fetch it from the remote, so a read is no longer local.
func PartialClone(ctx context.Context, dir string) (bool, error) {
	return partialClone(ctx, dir)
}

// PartialCloneFile is PartialClone read from one configuration file alone,
// such as a worktree's config.worktree. A missing file has no key and is not
// an error.
func PartialCloneFile(ctx context.Context, dir, file string) (bool, error) {
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	// --file alone does not follow include.path; a worktree configuration may
	// reach the key only through one.
	return partialClone(ctx, dir, "--file", file, "--includes")
}

func partialClone(ctx context.Context, dir string, scope ...string) (bool, error) {
	promisors, err := configValues(ctx, dir, scope, "--type=bool", `^remote\..*\.promisor$`)
	if err != nil {
		return false, err
	}
	for _, value := range promisors {
		if value == "true" {
			return true, nil
		}
	}
	set, err := configValues(ctx, dir, scope, "", `^(extensions\.partialclone|remote\..*\.partialclonefilter)$`)
	if err != nil {
		return false, err
	}
	// Presence is what counts, an empty value included: git's own reading of
	// an empty filter or extension differs between versions, and a version
	// that takes it as set fetches lazily.
	return len(set) > 0, nil
}

// HasStash reports whether the repository at dir has a stash. It reads the
// ref alone, never the stash commits, so it is safe in a partial clone where
// reading a missing object fetches it.
func HasStash(ctx context.Context, dir string) (bool, error) {
	out, err := runRaw(ctx, dir, "for-each-ref", "--format=%(refname)", "refs/stash")
	if err != nil {
		return false, err
	}
	// The pattern also matches refs below it, and refs/stash/backup is not a
	// stash.
	for _, ref := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(ref) == "refs/stash" {
			return true, nil
		}
	}
	return false, nil
}

// configValues returns the values of every key matching pattern, none when
// no key matches.
func configValues(ctx context.Context, dir string, scope []string, typ, pattern string) ([]string, error) {
	args := append([]string{"config", "-z"}, scope...)
	if typ != "" {
		args = append(args, typ)
	}
	out, err := runRaw(ctx, dir, append(args, "--get-regexp", pattern)...)
	if err != nil {
		if quietNegative(err) {
			return nil, nil
		}
		return nil, err
	}
	entries := strings.Split(string(out), "\x00")
	values := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry == "" {
			continue
		}
		_, value, _ := strings.Cut(entry, "\n")
		values = append(values, value)
	}
	return values, nil
}
