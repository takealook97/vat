package gitx_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
func TestForLandingProofIsOptInPerContext(t *testing.T) {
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
	strict, strictErr := gitx.IsAncestor(gitx.ForLandingProof(ctx), dir, side, base)

	// Assert
	if plainErr != nil || !plain {
		t.Errorf("a plain context no longer follows replacements: %v %v", plain, plainErr)
	}
	if strictErr != nil || strict {
		t.Errorf("ForLandingProof followed a replacement: %v %v", strict, strictErr)
	}
}

// An alternate grafts file rewrites ancestry for whoever inherits the
// variable. The landing proof strips it; every other caller keeps it, as it
// always did.
func TestForLandingProofStripsTheRepositoryLocalVariablesOthersKeep(t *testing.T) {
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
	grafts := filepath.Join(t.TempDir(), "grafts")
	if err := os.WriteFile(grafts, []byte(base+" "+side+"\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Setenv("GIT_GRAFT_FILE", grafts)
	ctx := context.Background()

	// Act
	plain, plainErr := gitx.IsAncestor(ctx, dir, side, base)
	strict, strictErr := gitx.IsAncestor(gitx.ForLandingProof(ctx), dir, side, base)

	// Assert
	if plainErr != nil || !plain {
		t.Errorf("a plain context no longer passes GIT_GRAFT_FILE through: %v %v", plain, plainErr)
	}
	if strictErr != nil || strict {
		t.Errorf("ForLandingProof followed an inherited grafts file: %v %v", strict, strictErr)
	}
}

// Each variable git names as repository-local reaches a plain caller exactly
// as before, and none of them reaches a landing-proof command.
func TestForLandingProofCoversEveryLocalVariableGitNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in git is a shell script")
	}
	// Arrange
	bin := t.TempDir()
	script := "#!/bin/sh\nexec /usr/bin/env\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Setenv("PATH", bin)
	kept := []string{"GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_IMPLICIT_WORK_TREE",
		"GIT_GRAFT_FILE", "GIT_REPLACE_REF_BASE", "GIT_SHALLOW_FILE", "GIT_NO_LAZY_FETCH"}
	for _, name := range kept {
		t.Setenv(name, "inherited")
	}
	t.Setenv("GIT_NO_REPLACE_OBJECTS", "inherited")
	ctx := context.Background()

	// Act
	plain, plainErr := gitx.Run(ctx, t.TempDir())
	strict, strictErr := gitx.Run(gitx.ForLandingProof(ctx), t.TempDir())

	// Assert
	if plainErr != nil || strictErr != nil {
		t.Fatalf("Run: %v %v", plainErr, strictErr)
	}
	plainEnv := strings.Split(plain, "\n")
	strictEnv := strings.Split(strict, "\n")
	for _, name := range append(kept, "GIT_NO_REPLACE_OBJECTS") {
		if !slices.Contains(plainEnv, name+"=inherited") {
			t.Errorf("a plain caller lost %s", name)
		}
		if slices.Contains(strictEnv, name+"=inherited") {
			t.Errorf("a landing-proof command inherited %s", name)
		}
	}
	for _, want := range []string{"GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1"} {
		if !slices.Contains(strictEnv, want) {
			t.Errorf("a landing-proof command lacks %s", want)
		}
		if slices.Contains(plainEnv, want) {
			t.Errorf("a plain caller gained %s", want)
		}
	}
}
