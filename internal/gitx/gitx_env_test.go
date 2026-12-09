package gitx_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/gitx"
)

// Inside a git hook, git exports GIT_DIR and GIT_INDEX_FILE for the hook's own
// repository. vat names every repository by directory, so an inherited value
// would silently point each command at the wrong one.
func TestRunIgnoresInheritedRepositoryEnvironment(t *testing.T) {
	// Arrange
	first := newRepo(t)
	second := newRepo(t)
	if err := os.WriteFile(filepath.Join(second, "other.md"), []byte("two\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	run(t, second, "add", "-A")
	run(t, second, "commit", "--quiet", "-m", "second")
	ctx := context.Background()
	want, err := gitx.HeadRevision(ctx, second)
	if err != nil {
		t.Fatalf("HeadRevision: %v", err)
	}
	t.Setenv("GIT_DIR", filepath.Join(first, ".git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(first, ".git", "index"))

	// Act
	got, err := gitx.HeadRevision(ctx, second)

	// Assert
	if err != nil {
		t.Fatalf("HeadRevision with an inherited GIT_DIR: %v", err)
	}
	if got != want {
		t.Errorf("HeadRevision read %s, want the second repository's %s", got, want)
	}
}

func TestRunMarksChildCommandsAsVat(t *testing.T) {
	// Act
	env := gitx.ChildEnv([]string{"GIT_DIR=/x", "PATH=/bin", "GIT_NAMESPACE=n"})

	// Assert
	seen := map[string]bool{}
	for _, kv := range env {
		seen[kv] = true
	}
	if seen["GIT_DIR=/x"] || seen["GIT_NAMESPACE=n"] {
		t.Errorf("repository-local variables survived: %v", env)
	}
	if !seen["PATH=/bin"] || !seen["VAT_ACTIVE=1"] {
		t.Errorf("env = %v, want PATH kept and VAT_ACTIVE=1 set", env)
	}
}

// Only a caller that asks for it stops git from following replacement
// objects; every other command keeps the environment it always had.
func TestWithoutReplaceObjectsIsOptInPerContext(t *testing.T) {
	// Arrange
	dir := newRepo(t)
	base := strings.TrimSpace(run(t, dir, "rev-parse", "HEAD"))
	run(t, dir, "checkout", "--quiet", "-b", "side")
	if err := os.WriteFile(filepath.Join(dir, "side.md"), []byte("side\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "--quiet", "-m", "side")
	side := strings.TrimSpace(run(t, dir, "rev-parse", "HEAD"))
	fake := strings.TrimSpace(run(t, dir, "commit-tree", base+"^{tree}", "-p", side, "-m", "replacement"))
	run(t, dir, "replace", base, fake)
	ctx := context.Background()

	// Act
	plain, plainErr := gitx.IsAncestor(ctx, dir, side, base)
	strict, strictErr := gitx.IsAncestor(gitx.WithoutReplaceObjects(ctx), dir, side, base)

	// Assert
	if plainErr != nil || !plain {
		t.Errorf("a plain context no longer follows replacements: %v %v", plain, plainErr)
	}
	if strictErr != nil || strict {
		t.Errorf("WithoutReplaceObjects followed a replacement: %v %v", strict, strictErr)
	}
}
