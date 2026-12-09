package gitx

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
)

// RunNoLazyFetch is Run for a question about what a repository holds. It sets
// GIT_NO_LAZY_FETCH so that a repository with a promisor remote answers from its
// own object store instead of downloading the object it was asked about, which
// would turn a read-only check into a network write.
func RunNoLazyFetch(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(ChildEnv(os.Environ()),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_LAZY_FETCH=1",
	)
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
