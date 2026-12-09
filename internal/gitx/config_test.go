package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func configRepo(t *testing.T) string {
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
	if out, err := exec.Command("git", "-C", dir, "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("init: %v %s", err, out)
	}
	return dir
}

func TestLocalConfigRoundTripAndScopes(t *testing.T) {
	ctx := context.Background()
	dir := configRepo(t)

	if _, set, err := LocalConfig(ctx, dir, "vat.example"); err != nil || set {
		t.Fatalf("unset key: %v %v", set, err)
	}
	if err := SetLocalConfig(ctx, dir, "vat.example", "one"); err != nil {
		t.Fatal(err)
	}
	if value, set, err := LocalConfig(ctx, dir, "vat.example"); err != nil || !set || value != "one" {
		t.Fatalf("got %q %v %v", value, set, err)
	}
	if err := UnsetLocalConfig(ctx, dir, "vat.example"); err != nil {
		t.Fatal(err)
	}
	if err := UnsetLocalConfig(ctx, dir, "vat.example"); err != nil {
		t.Errorf("unsetting an absent key: %v", err)
	}

	if out, err := exec.Command("git", "-C", dir, "config", "--global", "vat.example", "global").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, set, _ := LocalConfig(ctx, dir, "vat.example"); set {
		t.Error("a global value was read as local")
	}
	if value, set, err := EffectiveConfig(ctx, dir, "vat.example"); err != nil || !set || value != "global" {
		t.Errorf("effective: %q %v %v", value, set, err)
	}
}

func TestHooksAndCommonDirectoriesAreAbsolute(t *testing.T) {
	ctx := context.Background()
	dir := configRepo(t)

	common, err := GitCommonDir(ctx, dir)
	if err != nil || !filepath.IsAbs(common) || filepath.Base(common) != ".git" {
		t.Errorf("common dir %q %v", common, err)
	}
	hooks, err := HooksDir(ctx, dir)
	if err != nil || hooks != filepath.Join(common, "hooks") {
		t.Errorf("hooks dir %q %v", hooks, err)
	}
	if err := SetLocalConfig(ctx, dir, "core.hooksPath", "custom"); err != nil {
		t.Fatal(err)
	}
	if hooks, err = HooksDir(ctx, dir); err != nil || hooks != filepath.Join(dir, "custom") {
		t.Errorf("hooks dir with core.hooksPath %q %v", hooks, err)
	}
}

func TestConfigFailuresAreErrorsNotAbsence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	if _, _, err := LocalConfig(ctx, dir, "vat.example"); err == nil {
		t.Error("reading local config outside a repository was not an error")
	}
	if err := UnsetLocalConfig(ctx, dir, "vat.example"); err == nil {
		t.Error("unset outside a repository was not an error")
	}
	if _, err := GitCommonDir(ctx, dir); err == nil {
		t.Error("common dir outside a repository was not an error")
	}
	if _, err := HooksDir(ctx, dir); err == nil {
		t.Error("hooks dir outside a repository was not an error")
	}
}
