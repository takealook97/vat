package manifest

import (
	"fmt"
	"regexp"
	"strings"
)

// releaseVersion is a version that names a release and nothing else: no
// prerelease, no build metadata, no `git describe` suffix.
var releaseVersion = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)

// WidenToRunning returns r with its upper bound moved one minor line up so the
// running release satisfies it, or says why it will not.
//
// It widens only the shape this project tells teams to write, `>=A <B`, only
// when B is the first version of the running minor line (the workspace admitted
// the line just before this one), and never the lower bound. Anything else is
// a range somebody chose on purpose, and moving it is a decision for them.
func WidenToRunning(r Requires, running string) (Requires, error) {
	if !releaseVersion.MatchString(strings.TrimSpace(running)) {
		return r, fmt.Errorf("%q is not a release version, so it cannot say which range to adopt", running)
	}
	version, err := parseSemver(running)
	if err != nil {
		return r, err
	}
	fields := strings.Fields(r.Vat)
	if len(fields) != 2 || !strings.HasPrefix(fields[0], ">=") || !strings.HasPrefix(fields[1], "<") ||
		strings.HasPrefix(fields[1], "<=") {
		return r, fmt.Errorf("requires.vat %q is not of the form `>=A <B`", r.Vat)
	}
	if _, err := parseSemver(strings.TrimPrefix(fields[0], ">=")); err != nil {
		return r, fmt.Errorf("requires.vat %q: %w", r.Vat, err)
	}
	upper, err := parseSemver(strings.TrimPrefix(fields[1], "<"))
	if err != nil {
		return r, fmt.Errorf("requires.vat %q: %w", r.Vat, err)
	}
	lineStart := semver{major: version.major, minor: version.minor}
	if upper.compare(lineStart) != 0 {
		return r, fmt.Errorf(
			"requires.vat %q does not end where the %d.%d line starts, so it did not admit the line just before this one",
			r.Vat, version.major, version.minor)
	}
	next := fmt.Sprintf("%s <%d.%d.0", fields[0], version.major, version.minor+1)
	return Requires{Vat: next}, nil
}
