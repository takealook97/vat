package hooks

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A hooks path is a byte string. A trailing space names a different directory
// from the one without it, and git obeys the one it was given.
func TestAHooksPathWithATrailingSpaceIsNotTheDirectoryWithout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows drops trailing spaces from a path, so the two names are one directory there")
	}
	ctx := context.Background()
	dir := newRepo(t)
	if _, err := Install(ctx, Options{Root: dir}); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(dir, TrackedHooksDir, HookName)
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte(Body), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "config", "--local", PathSetByKey, PathSetByValue)
	runGit(t, dir, "config", "--local", "core.hooksPath", TrackedHooksDir)
	runGit(t, dir, "config", "--local", "extensions.worktreeConfig", "true")
	runGit(t, dir, "config", "--worktree", "core.hooksPath", TrackedHooksDir+" ")

	report, err := Check(ctx, Options{Root: dir})

	if err != nil {
		t.Fatal(err)
	}
	var overridden bool
	for _, item := range report.Items {
		switch {
		case item.Subject == "core.hooksPath" && item.Level == LevelWarn && strings.Contains(item.Detail, "overrides"):
			overridden = true
		case item.Subject == HookName && item.Level == LevelOK:
			t.Errorf("the hook in %s was reported as installed, but git runs the hooks of %q: %+v", TrackedHooksDir, TrackedHooksDir+" ", item)
		}
	}
	if !overridden {
		t.Errorf("a worktree value with a trailing space was not reported as an override: %+v", report.Items)
	}
}
