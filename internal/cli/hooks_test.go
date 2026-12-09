package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/hooks"
)

// isolateGitConfig keeps every test away from the machine's own git config:
// a global core.hooksPath there would change what install does, and a write
// that escaped would change the developer's real setup.
func isolateGitConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	global := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(global, nil, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return global
}

func hooksFixture(t *testing.T, repos ...string) *workspaceFixture {
	t.Helper()
	isolateGitConfig(t)
	return adoptedFixture(t, repos...)
}

func hookGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, _ := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(out))
}

func privateHook(h *workspaceFixture) string {
	return h.path(".git", "hooks", hooks.HookName)
}

func TestHooksInstallWritesAnExecutableLFHookInAFreshClone(t *testing.T) {
	h := hooksFixture(t)

	h.mustRun("hooks", "install")

	content, err := os.ReadFile(privateHook(h))
	if err != nil {
		t.Fatalf("hook not written: %v", err)
	}
	if string(content) != hooks.Body || strings.Contains(string(content), "\r") {
		t.Errorf("hook body is not vat's LF body:\n%s", content)
	}
	if info, _ := os.Stat(privateHook(h)); runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", info.Mode().Perm())
	}
	if got := hookGit(t, h.root, "config", "--local", "--get", "vat.hooks"); got != "managed" {
		t.Errorf("vat.hooks = %q", got)
	}
}

func TestHooksInstallTwiceChangesNothing(t *testing.T) {
	h := hooksFixture(t)
	h.mustRun("hooks", "install")
	before, _ := os.Stat(privateHook(h))
	config, _ := os.ReadFile(h.path(".git", "config"))

	output := h.mustRun("hooks", "install")

	after, _ := os.Stat(privateHook(h))
	again, _ := os.ReadFile(h.path(".git", "config"))
	if !before.ModTime().Equal(after.ModTime()) || string(config) != string(again) {
		t.Error("a second install rewrote something")
	}
	if !strings.Contains(output, "already installed") {
		t.Errorf("output does not say so:\n%s", output)
	}
}

func TestHooksInstallKeepsAHandWrittenHook(t *testing.T) {
	// Arrange
	h := hooksFixture(t)
	hand := "#!/bin/sh\necho mine\n"
	if err := os.MkdirAll(filepath.Dir(privateHook(h)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(privateHook(h), []byte(hand), 0o700); err != nil {
		t.Fatal(err)
	}
	beforeInfo, _ := os.Stat(privateHook(h))

	// Act
	output := h.mustRun("hooks", "install")

	// Assert
	content, _ := os.ReadFile(privateHook(h))
	info, _ := os.Stat(privateHook(h))
	if string(content) != hand || info.Mode() != beforeInfo.Mode() {
		t.Errorf("the hand-written hook changed: %q %v", content, info.Mode())
	}
	if !strings.Contains(output, "# vat:begin managed") || !strings.Contains(output, "# vat:end managed") {
		t.Errorf("the snippet was not printed:\n%s", output)
	}
	if got := hookGit(t, h.root, "config", "--local", "--get", "vat.hooks"); got != "managed" {
		t.Errorf("vat.hooks = %q, want managed", got)
	}
}

func TestHooksCheckReportsAMissingHook(t *testing.T) {
	h := hooksFixture(t)
	h.mustRun("hooks", "install")
	if err := os.Remove(privateHook(h)); err != nil {
		t.Fatal(err)
	}

	code, output := h.run("hooks", "check")

	if code != ExitFindings {
		t.Errorf("exit %d, want %d", code, ExitFindings)
	}
	if !strings.Contains(output, "WARN") || !strings.Contains(output, "post-merge") || !strings.Contains(output, "missing") {
		t.Errorf("no warning names the missing hook:\n%s", output)
	}
}

func TestHooksCheckWithoutOptInIsOneInfoLine(t *testing.T) {
	h := hooksFixture(t)

	code, output := h.run("hooks", "check")

	if code != ExitOK || strings.Count(strings.TrimSpace(output), "\n") != 0 || !strings.Contains(output, "INFO") {
		t.Errorf("exit %d, output:\n%s", code, output)
	}
}

func TestHooksCheckWritesNothing(t *testing.T) {
	h := hooksFixture(t)
	h.mustRun("hooks", "install")
	config, _ := os.ReadFile(h.path(".git", "config"))
	hooksBefore := snapshot(t, h.path(".git", "hooks"))

	h.mustRun("hooks", "check")
	h.runJSON(&hooks.Report{}, "hooks", "check")

	after, _ := os.ReadFile(h.path(".git", "config"))
	if string(config) != string(after) {
		t.Error("check changed the git config")
	}
	assertUnchanged(t, hooksBefore, snapshot(t, h.path(".git", "hooks")))
}

func trackHooksDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".githooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".githooks", "pre-commit"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", ".githooks")
	git(t, dir, "commit", "--quiet", "-m", "hooks")
}

func TestHooksInstallWritesNothingIntoATrackedHooksPath(t *testing.T) {
	h := hooksFixture(t)
	trackHooksDir(t, h.root)
	git(t, h.root, "config", "core.hooksPath", ".githooks")

	output := h.mustRun("hooks", "install")

	if _, err := os.Stat(h.path(".githooks", "post-merge")); err == nil {
		t.Error("vat wrote into a tracked hooks directory")
	}
	if _, err := os.Stat(privateHook(h)); err == nil {
		t.Error("vat wrote a private hook git would never run")
	}
	if !strings.Contains(output, "# vat:begin managed") {
		t.Errorf("the snippet was not printed:\n%s", output)
	}
}

func TestHooksInstallWritesNothingIntoAGlobalHooksPath(t *testing.T) {
	h := hooksFixture(t)
	shared := t.TempDir()
	git(t, h.root, "config", "--global", "core.hooksPath", shared)

	output := h.mustRun("hooks", "install")

	entries, _ := os.ReadDir(shared)
	if len(entries) != 0 {
		t.Errorf("vat wrote into a global hooks directory: %v", entries)
	}
	if !strings.Contains(output, "# vat:begin managed") {
		t.Errorf("the snippet was not printed:\n%s", output)
	}
}

func TestHooksInstallRecognisesATrackedHookHoldingTheSnippet(t *testing.T) {
	h := hooksFixture(t)
	if err := os.MkdirAll(h.path(".githooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.path(".githooks", "post-merge"), []byte("#!/bin/sh\necho team\n"+hooks.Snippet), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, h.root, "add", ".githooks")
	git(t, h.root, "commit", "--quiet", "-m", "hooks")
	git(t, h.root, "config", "core.hooksPath", ".githooks")

	output := h.mustRun("hooks", "install")

	if strings.Contains(output, "# vat:begin managed") || !strings.Contains(output, "already holds") {
		t.Errorf("a hook holding the block was not recognised:\n%s", output)
	}
	h.mustRun("hooks", "check")
}

func TestHooksInstallTrackedHooksSetsAndMarksOnlyWhereUnset(t *testing.T) {
	h := hooksFixture(t, "payments", "ledger")
	trackHooksDir(t, h.root)
	trackHooksDir(t, h.path("payments"))
	trackHooksDir(t, h.path("ledger"))
	git(t, h.path("ledger"), "config", "core.hooksPath", ".githooks")

	output := h.mustRun("hooks", "install", "--tracked-hooks")

	for _, dir := range []string{h.root, h.path("payments")} {
		if hookGit(t, dir, "config", "--local", "--get", "core.hooksPath") != ".githooks" ||
			hookGit(t, dir, "config", "--local", "--get", "vat.hooksPathSetBy") != "vat" {
			t.Errorf("%s was not set and marked", dir)
		}
	}
	if hookGit(t, h.path("ledger"), "config", "--local", "--get", "vat.hooksPathSetBy") != "" {
		t.Error("a repository that already had core.hooksPath was marked as vat's")
	}
	if !strings.Contains(output, "every hook") {
		t.Errorf("the output does not say what this enables:\n%s", output)
	}

	h.mustRun("hooks", "remove")

	if hookGit(t, h.path("payments"), "config", "--local", "--get", "core.hooksPath") != "" {
		t.Error("remove left the value vat set")
	}
	if hookGit(t, h.path("ledger"), "config", "--local", "--get", "core.hooksPath") != ".githooks" {
		t.Error("remove took a value vat never set")
	}
}

func TestHooksRemoveLeavesAnEditedHooksPath(t *testing.T) {
	h := hooksFixture(t)
	trackHooksDir(t, h.root)
	h.mustRun("hooks", "install", "--tracked-hooks")
	git(t, h.root, "config", "core.hooksPath", "elsewhere")

	code, output := h.run("hooks", "remove")

	if hookGit(t, h.root, "config", "--local", "--get", "core.hooksPath") != "elsewhere" {
		t.Error("remove changed a value somebody edited")
	}
	if code != ExitFindings || !strings.Contains(output, "left") {
		t.Errorf("exit %d, output:\n%s", code, output)
	}
}

func TestHooksRemoveDeletesOnlyAnUneditedHook(t *testing.T) {
	h := hooksFixture(t)
	h.mustRun("hooks", "install")
	h.mustRun("hooks", "remove")
	if _, err := os.Stat(privateHook(h)); err == nil {
		t.Error("remove left vat's own hook")
	}
	if hookGit(t, h.root, "config", "--local", "--get", "vat.hooks") != "" {
		t.Error("remove left the opt-in")
	}

	h.mustRun("hooks", "install")
	edited := hooks.Body + "echo mine\n"
	if err := os.WriteFile(privateHook(h), []byte(edited), 0o755); err != nil {
		t.Fatal(err)
	}
	code, output := h.run("hooks", "remove")
	content, _ := os.ReadFile(privateHook(h))
	if string(content) != edited {
		t.Error("remove deleted an edited hook")
	}
	if code != ExitFindings || !strings.Contains(output, "edited") {
		t.Errorf("exit %d, output:\n%s", code, output)
	}
}

func TestHooksRefuseARootThatIsNotARepository(t *testing.T) {
	h := hooksFixture(t)
	if err := os.RemoveAll(h.path(".git")); err != nil {
		t.Fatal(err)
	}

	code, output := h.run("hooks", "check")

	if code == ExitOK || !strings.Contains(output, "not a git repository") {
		t.Errorf("exit %d, output:\n%s", code, output)
	}
}

func TestDoctorIsUnchangedUntilTheCloneOptsIn(t *testing.T) {
	h := hooksFixture(t)
	_, never := h.run("doctor")
	var report struct {
		Findings []struct {
			Section string `json:"section"`
		} `json:"findings"`
	}
	h.runJSON(&report, "doctor")
	for _, finding := range report.Findings {
		if finding.Section == "hooks" {
			t.Error("doctor --json has a hooks finding for a clone that never opted in")
		}
	}
	if strings.Contains(never, "Hooks") {
		t.Errorf("doctor has a Hooks section for a clone that never opted in:\n%s", never)
	}

	h.mustRun("hooks", "install")
	_, opted := h.run("doctor")
	if !strings.Contains(opted, "Hooks") {
		t.Errorf("an opted-in clone gets no Hooks section:\n%s", opted)
	}
	h.mustRun("hooks", "remove")
	if _, removed := h.run("doctor"); removed != never {
		t.Errorf("doctor after remove differs from a clone that never opted in:\n%s\n---\n%s", never, removed)
	}
}

func TestHooksRefuseABinaryTheWorkspaceDoesNotAdmit(t *testing.T) {
	isolateGitConfig(t)
	h := pinned(t, ">=0.8.0 <0.9.0")
	gitState := func() string {
		hooksDir, err := os.ReadDir(h.path(".git", "hooks"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		names := make([]string, 0, len(hooksDir))
		for _, entry := range hooksDir {
			names = append(names, entry.Name())
		}
		return readFile(t, h.path(".git", "config")) + "\n" + strings.Join(names, ",")
	}
	before, beforeGit := snapshot(t, h.root), gitState()

	for _, args := range [][]string{{"hooks", "install"}, {"hooks", "check"}, {"hooks", "remove"}} {
		code, output := h.runAs("0.9.0", args...)

		if code == ExitOK || !strings.Contains(output, "vat repair") {
			t.Errorf("vat %s exit = %d under a vat the workspace does not admit:\n%s",
				strings.Join(args, " "), code, output)
		}
	}
	assertUnchanged(t, before, snapshot(t, h.root))
	if got := gitState(); got != beforeGit {
		t.Errorf("git config or hooks changed:\n%s\nwant\n%s", got, beforeGit)
	}
}
