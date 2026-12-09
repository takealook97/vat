package hooks

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newRepo(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	global := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(global, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	runGit(t, dir, "init", "--quiet", ".")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func localValue(t *testing.T, dir, key string) string {
	t.Helper()
	out, _ := exec.Command("git", "-C", dir, "config", "--local", "--get", key).Output()
	return strings.TrimSpace(string(out))
}

func hookPath(dir string) string { return filepath.Join(dir, ".git", "hooks", HookName) }

func levels(report Report) string {
	parts := make([]string, 0, len(report.Items))
	for _, item := range report.Items {
		parts = append(parts, item.Subject+"="+item.Level)
	}
	return strings.Join(parts, " ")
}

func TestInstallCheckRemoveRoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	opts := Options{Root: dir}

	report, err := Check(ctx, opts)
	if err != nil || report.OptedIn || len(report.Items) != 1 || report.Items[0].Level != LevelInfo {
		t.Fatalf("check before install: %v %+v", err, report)
	}
	if report, err = Install(ctx, opts); err != nil || report.Warnings() != 0 || report.SessionStart == "" {
		t.Fatalf("install: %v %+v", err, report)
	}
	if report, err = Check(ctx, opts); err != nil || report.Warnings() != 0 || !report.OptedIn {
		t.Fatalf("check: %v %s", err, levels(report))
	}
	if report, err = Remove(ctx, opts); err != nil || report.Warnings() != 0 {
		t.Fatalf("remove: %v %s", err, levels(report))
	}
	if _, err := os.Stat(hookPath(dir)); err == nil {
		t.Error("the hook is still there")
	}
	if report, err = Remove(ctx, opts); err != nil || report.Warnings() != 0 {
		t.Fatalf("second remove: %v %s", err, levels(report))
	}
}

func TestCheckReportsMissingPrivateHookThroughCheckoutSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks may require elevated privileges on Windows")
	}
	dir := newRepo(t)
	runGit(t, dir, "config", "--local", OptInKey, OptInValue)
	alias := filepath.Join(t.TempDir(), "checkout")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	report, err := Check(context.Background(), Options{Root: alias})
	if err != nil {
		t.Fatal(err)
	}
	want := "missing from " + filepath.Dir(hookPath(alias)) + "; run vat hooks install"
	if len(report.Items) != 2 || report.Items[1].Detail != want {
		t.Fatalf("check through symlink: got %+v, want %q", report.Items, want)
	}
}

func TestCheckWarnsForEachBrokenPiece(t *testing.T) {
	ctx := context.Background()
	for _, testCase := range []struct {
		name   string
		break_ func(t *testing.T, dir string)
		want   string
	}{
		{"no vat block", func(t *testing.T, dir string) {
			if err := os.WriteFile(hookPath(dir), []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "does not hold"},
		{"not executable", func(t *testing.T, dir string) {
			if runtime.GOOS == "windows" {
				t.Skip("Windows has no executable bit")
			}
			if err := os.Chmod(hookPath(dir), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "not executable"},
		{"hooks path moved", func(t *testing.T, dir string) {
			runGit(t, dir, "config", "--local", PathSetByKey, PathSetByValue)
			runGit(t, dir, "config", "--local", "core.hooksPath", "other")
		}, "now"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			dir := newRepo(t)
			if _, err := Install(ctx, Options{Root: dir}); err != nil {
				t.Fatal(err)
			}
			testCase.break_(t, dir)

			report, err := Check(ctx, Options{Root: dir})

			if err != nil || report.Warnings() == 0 {
				t.Fatalf("no warning: %v %s", err, levels(report))
			}
			found := false
			for _, item := range report.Items {
				found = found || (item.Level == LevelWarn && strings.Contains(item.Detail, testCase.want))
			}
			if !found {
				t.Errorf("no warning says %q: %+v", testCase.want, report.Items)
			}
		})
	}
}

func TestCheckAcceptsAMarkedHooksPathStillAsVatSetIt(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "config", "--local", OptInKey, OptInValue)
	runGit(t, dir, "config", "--local", PathSetByKey, PathSetByValue)
	runGit(t, dir, "config", "--local", "core.hooksPath", TrackedHooksDir)

	report, err := Check(context.Background(), Options{Root: dir})

	if err != nil || !strings.Contains(levels(report), "core.hooksPath=ok") {
		t.Errorf("%v %s", err, levels(report))
	}
}

func TestInstallTrackedHooksSkipsARepositoryWithoutThem(t *testing.T) {
	dir := newRepo(t)
	other := newRepo(t)
	report, err := Install(context.Background(), Options{
		Root: dir, TrackedHooks: true, Repositories: []Repository{{Name: "other", Dir: other}},
	})
	if err != nil || report.Warnings() != 0 {
		t.Fatalf("%v %s", err, levels(report))
	}
	if localValue(t, other, "core.hooksPath") != "" {
		t.Error("core.hooksPath set where nothing is tracked")
	}
}

func TestCommandsFailOutsideARepository(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	if _, err := Install(ctx, Options{Root: dir}); err == nil {
		t.Error("install outside a repository succeeded")
	}
	if _, err := Check(ctx, Options{Root: dir}); err == nil {
		t.Error("check outside a repository succeeded")
	}
	if _, err := Remove(ctx, Options{Root: dir}); err == nil {
		t.Error("remove outside a repository succeeded")
	}
}

func TestBrokenRepositoriesAreReportedNotFatal(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	missing := filepath.Join(t.TempDir(), "gone")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(missing))
	opts := Options{Root: dir, TrackedHooks: true, Repositories: []Repository{{Name: "gone", Dir: missing}}}

	install, err := Install(ctx, opts)
	if err != nil || install.Warnings() == 0 {
		t.Errorf("install: %v %s", err, levels(install))
	}
	check, err := Check(ctx, opts)
	if err != nil || check.Warnings() == 0 {
		t.Errorf("check: %v %s", err, levels(check))
	}
	remove, err := Remove(ctx, opts)
	if err != nil || remove.Warnings() == 0 {
		t.Errorf("remove: %v %s", err, levels(remove))
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestInstallLeavesExistingHooksAndForeignDirectories(t *testing.T) {
	ctx := context.Background()

	handWritten := newRepo(t)
	writeFile(t, hookPath(handWritten), "#!/bin/sh\n")
	report, err := Install(ctx, Options{Root: handWritten})
	if err != nil || report.Snippet == "" {
		t.Errorf("hand-written: %v %+v", err, report)
	}

	ours := newRepo(t)
	writeFile(t, hookPath(ours), Body)
	if report, err = Install(ctx, Options{Root: ours}); err != nil || report.Snippet != "" {
		t.Errorf("vat's own: %v %+v", err, report)
	}

	elsewhere := newRepo(t)
	runGit(t, elsewhere, "config", "core.hooksPath", "shared")
	if report, err = Install(ctx, Options{Root: elsewhere}); err != nil || report.Snippet == "" {
		t.Errorf("hooksPath without block: %v %+v", err, report)
	}
	writeFile(t, filepath.Join(elsewhere, "shared", HookName), "#!/bin/sh\r\n"+strings.ReplaceAll(Snippet, "\n", "\r\n"))
	if report, err = Install(ctx, Options{Root: elsewhere}); err != nil || report.Snippet != "" {
		t.Errorf("hooksPath with block: %v %+v", err, report)
	}
	if _, err := os.Stat(hookPath(elsewhere)); err == nil {
		t.Error("a private hook was written that git would never run")
	}
}

func TestTrackedHooksAndTheirRemoval(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	writeFile(t, filepath.Join(dir, TrackedHooksDir, "pre-commit"), "#!/bin/sh\n")
	runGit(t, dir, "add", TrackedHooksDir)
	runGit(t, dir, "commit", "--quiet", "-m", "hooks")
	preset := newRepo(t)
	runGit(t, preset, "config", "core.hooksPath", TrackedHooksDir)
	opts := Options{Root: dir, TrackedHooks: true, Repositories: []Repository{{Name: "preset", Dir: preset}}}

	report, err := Install(ctx, opts)
	if err != nil || localValue(t, dir, "core.hooksPath") != TrackedHooksDir ||
		localValue(t, dir, PathSetByKey) != PathSetByValue || localValue(t, preset, PathSetByKey) != "" {
		t.Fatalf("install: %v %s", err, levels(report))
	}
	if report.Snippet == "" {
		t.Error("the root now runs tracked hooks, so the block must be printed")
	}

	runGit(t, dir, "config", "--local", "core.hooksPath", "moved")
	if report, err = Remove(ctx, opts); err != nil || report.Warnings() != 1 || localValue(t, dir, "core.hooksPath") != "moved" {
		t.Fatalf("remove after an edit: %v %s", err, levels(report))
	}
	runGit(t, dir, "config", "--local", "core.hooksPath", TrackedHooksDir)
	if report, err = Remove(ctx, opts); err != nil || localValue(t, dir, "core.hooksPath") != "" ||
		localValue(t, dir, PathSetByKey) != "" || localValue(t, preset, "core.hooksPath") != TrackedHooksDir {
		t.Fatalf("remove: %v %s", err, levels(report))
	}
}

func TestRemoveLeavesAnEditedHook(t *testing.T) {
	dir := newRepo(t)
	writeFile(t, hookPath(dir), Body+"echo mine\n")

	report, err := Remove(context.Background(), Options{Root: dir})

	if err != nil || report.Warnings() != 1 {
		t.Errorf("%v %s", err, levels(report))
	}
	if _, err := os.Stat(hookPath(dir)); err != nil {
		t.Error("an edited hook was removed")
	}
}

func TestCheckWarnsWhenAnotherScopeOverridesTheHooksPathVatSet(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	if _, err := Install(ctx, Options{Root: dir}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "custom", HookName), Body)
	runGit(t, dir, "config", "--local", PathSetByKey, PathSetByValue)
	runGit(t, dir, "config", "--local", "core.hooksPath", TrackedHooksDir)
	runGit(t, dir, "config", "--local", "extensions.worktreeConfig", "true")
	runGit(t, dir, "config", "--worktree", "core.hooksPath", "custom")

	report, err := Check(ctx, Options{Root: dir})

	if err != nil {
		t.Fatal(err)
	}
	var warned bool
	for _, item := range report.Items {
		if item.Subject == "core.hooksPath" && item.Level == LevelWarn &&
			strings.Contains(item.Detail, "local") && strings.Contains(item.Detail, "custom") {
			warned = true
		}
	}
	if !warned {
		t.Errorf("an overridden hooks path passed: %+v", report.Items)
	}
}
