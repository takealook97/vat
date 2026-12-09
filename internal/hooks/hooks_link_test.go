package hooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this platform cannot create a symbolic link without privilege: %v", err)
	}
}

// linkHooksDir replaces the clone's hooks directory with a link to target.
func linkHooksDir(t *testing.T, dir, target string) {
	t.Helper()
	hooks := filepath.Join(dir, ".git", "hooks")
	if err := os.RemoveAll(hooks); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, target, hooks)
}

func TestAHooksDirectoryLinkedToATrackedDirectoryIsExternal(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	tracked := filepath.Join(dir, TrackedHooksDir)
	writeFile(t, filepath.Join(tracked, "pre-commit"), "#!/bin/sh\n")
	runGit(t, dir, "add", TrackedHooksDir)
	runGit(t, dir, "commit", "--quiet", "-m", "hooks")
	linkHooksDir(t, dir, tracked)
	opts := Options{Root: dir}

	report, err := Install(ctx, opts)
	if err != nil || report.Snippet == "" {
		t.Fatalf("install: %v %s", err, levels(report))
	}
	if _, err := os.Lstat(filepath.Join(tracked, HookName)); err == nil {
		t.Fatal("install wrote into a tracked hooks directory through a link")
	}
	if status := runGit(t, dir, "status", "--short"); status != "" {
		t.Errorf("the tracked tree changed:\n%s", status)
	}

	// A body identical to vat's in the shared directory is still not vat's to
	// delete: it is reached through a link, so another clone may carry it.
	writeFile(t, filepath.Join(tracked, HookName), Body)
	runGit(t, dir, "add", TrackedHooksDir)
	runGit(t, dir, "commit", "--quiet", "-m", "team hook")
	if report, err = Remove(ctx, opts); err != nil {
		t.Fatalf("remove: %v %s", err, levels(report))
	}
	if _, err := os.Lstat(filepath.Join(tracked, HookName)); err != nil {
		t.Errorf("remove deleted a hook in a linked directory: %v", err)
	}
	if status := runGit(t, dir, "status", "--short"); status != "" {
		t.Errorf("the tracked tree changed:\n%s", status)
	}
}

func TestAHooksDirectoryLinkedInsideTheCommonDirectoryIsPrivate(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	inside := filepath.Join(dir, ".git", "own-hooks")
	if err := os.Mkdir(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	linkHooksDir(t, dir, inside)

	report, err := Install(ctx, Options{Root: dir})
	if err != nil || report.Snippet != "" || report.Warnings() != 0 {
		t.Fatalf("install: %v %s", err, levels(report))
	}
	if content, err := os.ReadFile(filepath.Join(inside, HookName)); err != nil || string(content) != Body {
		t.Fatalf("the private hook was not written: %v", err)
	}
	if report, err = Remove(ctx, Options{Root: dir}); err != nil || report.Warnings() != 0 {
		t.Fatalf("remove: %v %s", err, levels(report))
	}
	if _, err := os.Lstat(filepath.Join(inside, HookName)); err == nil {
		t.Error("vat's own private hook was not removed")
	}
}

func TestALinkedPostMergeIsNeverVats(t *testing.T) {
	ctx := context.Background()
	for _, testCase := range []struct {
		name   string
		target func(t *testing.T) string
	}{
		{"dangling", func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") }},
		{"to vat's own body", func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "shared-post-merge")
			writeFile(t, path, Body)
			return path
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			dir := newRepo(t)
			target := testCase.target(t)
			before, _ := os.ReadFile(target)
			writeFile(t, filepath.Join(dir, ".git", "hooks", "placeholder"), "")
			symlinkOrSkip(t, target, hookPath(dir))

			report, err := Install(ctx, Options{Root: dir})
			if err != nil || report.Snippet == "" || !strings.Contains(levels(report), HookName+"="+LevelInfo) {
				t.Fatalf("install: %v %s", err, levels(report))
			}
			if _, err := Remove(ctx, Options{Root: dir}); err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(hookPath(dir))
			if err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("the link was replaced or removed: %v", err)
			}
			if got, _ := os.Readlink(hookPath(dir)); got != target {
				t.Errorf("the link now points at %s", got)
			}
			if after, _ := os.ReadFile(target); string(after) != string(before) {
				t.Error("install or remove wrote through the link")
			}
		})
	}
}

func TestAHooksDirectoryThatCannotBeResolvedIsExternal(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	missing := filepath.Join(filepath.Dir(dir), filepath.Base(dir)+"-missing-hooks")
	linkHooksDir(t, dir, missing)

	report, err := Install(ctx, Options{Root: dir})

	if err != nil || report.Snippet == "" {
		t.Fatalf("install: %v %s", err, levels(report))
	}
	if _, err := os.Lstat(missing); err == nil {
		t.Error("install created the directory a dangling link names")
	}
	for _, item := range report.Items {
		if item.Subject == HookName && strings.Contains(item.Detail, "core.hooksPath") {
			t.Errorf("the message blames core.hooksPath, which is unset: %q", item.Detail)
		}
	}
}

func TestTheMessageForALinkedHooksDirectoryDoesNotBlameAnUnsetKey(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	shared := filepath.Join(t.TempDir(), "shared-hooks")
	writeFile(t, filepath.Join(shared, "placeholder"), "")
	linkHooksDir(t, dir, shared)

	report, err := Install(ctx, Options{Root: dir})

	if err != nil || report.Snippet == "" {
		t.Fatalf("install: %v %s", err, levels(report))
	}
	for _, item := range report.Items {
		if item.Subject == HookName && strings.Contains(item.Detail, "core.hooksPath") {
			t.Errorf("the message blames core.hooksPath, which is unset: %q", item.Detail)
		}
	}
	writeFile(t, filepath.Join(shared, HookName), Body)
	if report, err = Install(ctx, Options{Root: dir}); err != nil {
		t.Fatal(err)
	}
	for _, item := range report.Items {
		if item.Subject == HookName && strings.Contains(item.Detail, "core.hooksPath") {
			t.Errorf("the message blames core.hooksPath, which is unset: %q", item.Detail)
		}
	}
}
