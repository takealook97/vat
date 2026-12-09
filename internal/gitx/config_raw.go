package gitx

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Run trims the whitespace around everything git prints, which is right for a
// revision or a branch name and wrong for a path: "dir " and "dir" are two
// directories, and git obeys the one it was given. The readers here return
// git's answer exactly, using only what Run exports.
//
// Run cannot be told to keep the edges, so each question is asked in a form
// whose output cannot begin or end in whitespace that belongs to the value:
// config entries are NUL-terminated and start with their key, and a path is
// printed between two fixed words.

// readConfig returns the last value of key among the entries git finds, which
// is the one `git config --get` returns. scope is "--local" or "".
func readConfig(ctx context.Context, dir, scope, key string) (string, bool, error) {
	args := []string{"config", "-z"}
	if scope != "" {
		args = append(args, scope)
	}
	args = append(args, "--get-regexp", "^"+regexp.QuoteMeta(canonicalKey(key))+"$")
	out, err := Run(ctx, dir, args...)
	if err != nil {
		if exitCode(err) == configKeyMissing {
			return "", false, nil
		}
		return "", false, err
	}
	entries := strings.Split(out, "\x00")
	// The output ends with the NUL that terminates the last entry.
	last := entries[len(entries)-1]
	if last == "" && len(entries) > 1 {
		last = entries[len(entries)-2]
	}
	_, value, _ := strings.Cut(last, "\n")
	return value, true, nil
}

// canonicalKey is the spelling git prints: the section and the variable name
// are case-insensitive and shown in lower case, a subsection is not.
func canonicalKey(key string) string {
	first := strings.Index(key, ".")
	final := strings.LastIndex(key, ".")
	if first < 0 || first == final {
		return strings.ToLower(key)
	}
	return strings.ToLower(key[:first]) + key[first:final] + strings.ToLower(key[final:])
}

// readHooksPath is the directory git runs hooks from, exactly as git prints it.
func readHooksPath(ctx context.Context, dir string) (string, error) {
	const fence = "--is-inside-git-dir"
	out, err := Run(ctx, dir, "rev-parse", fence, "--git-path", "hooks", fence)
	if err != nil {
		return "", err
	}
	_, rest, ok := strings.Cut(out, "\n")
	if !ok {
		return "", fmt.Errorf("git rev-parse printed no path for the hooks directory: %q", out)
	}
	end := strings.LastIndex(rest, "\n")
	if end < 0 {
		return "", fmt.Errorf("git rev-parse printed no path for the hooks directory: %q", out)
	}
	return rest[:end], nil
}

// EffectiveConfigScope reads key as git resolves it and names the scope the
// winning value comes from: "system", "global", "local", "worktree" or
// "command". The value is exact, as for EffectiveConfig.
func EffectiveConfigScope(ctx context.Context, dir, key string) (value, scope string, set bool, err error) {
	out, err := Run(ctx, dir, "config", "-z", "--show-scope", "--get-regexp", "^"+regexp.QuoteMeta(canonicalKey(key))+"$")
	if err != nil {
		if exitCode(err) == configKeyMissing {
			return "", "", false, nil
		}
		return "", "", false, err
	}
	// Each entry is "scope NUL key NL value NUL"; the last entry wins.
	fields := strings.Split(out, "\x00")
	if len(fields) < 2 {
		return "", "", false, fmt.Errorf("git config printed no scope for %s: %q", key, out)
	}
	if fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	if len(fields) < 2 {
		return "", "", false, fmt.Errorf("git config printed no scope for %s: %q", key, out)
	}
	_, value, _ = strings.Cut(fields[len(fields)-1], "\n")
	return value, fields[len(fields)-2], true, nil
}
