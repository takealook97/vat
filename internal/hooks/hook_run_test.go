package hooks

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// hookEnv is a temporary repository with vat's hook installed and a PATH that
// holds git and, when asked, a fake vat that records how it was called.
type hookEnv struct {
	t      *testing.T
	repo   string
	bin    string // holds git only
	fake   string // holds the fake vat
	log    string
	global string
}

const fakeVat = `#!/bin/sh
echo "$*" >> "$VAT_TEST_LOG"
env | grep -E '^GIT_(DIR|INDEX_FILE|WORK_TREE)=' >> "$VAT_TEST_LOG.env"
if [ "$1 $2" = "repair --help" ]; then exit "${VAT_TEST_HELP_EXIT:-0}"; fi
exit "${VAT_TEST_REPAIR_EXIT:-0}"
`

func newHookEnv(t *testing.T) *hookEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the hook is run by Git for Windows' own sh; CI on Windows is what proves it")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh on this machine to run the hook with")
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	base := t.TempDir()
	e := &hookEnv{
		t: t, repo: filepath.Join(base, "repo"), bin: filepath.Join(base, "bin"),
		fake: filepath.Join(base, "fake"), log: filepath.Join(base, "calls"),
		global: filepath.Join(base, "gitconfig"),
	}
	for _, dir := range []string{e.repo, e.bin, e.fake} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(gitPath, filepath.Join(e.bin, "git")); err != nil {
		t.Skipf("cannot link git: %v", err)
	}
	// The fake needs these; the hook itself needs only git.
	for _, tool := range []string{"env", "grep"} {
		found, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("no %s for the fake vat", tool)
		}
		if err := os.Symlink(found, filepath.Join(e.fake, tool)); err != nil {
			t.Skipf("cannot link %s: %v", tool, err)
		}
	}
	if err := os.WriteFile(filepath.Join(e.fake, "vat"), []byte(fakeVat), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.global, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", e.global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("HOME", base)
	e.git("init", "--quiet", "--initial-branch", "main", ".")
	e.git("config", "user.name", "test")
	e.git("config", "user.email", "test@example.com")
	return e
}

func (e *hookEnv) git(args ...string) string {
	e.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = e.repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (e *hookEnv) gitExecPath() string {
	return e.git("--exec-path")
}

// path builds PATH: git always, the fake vat only when withVat.
func (e *hookEnv) path(withVat bool) string {
	if withVat {
		return e.fake + string(os.PathListSeparator) + e.bin
	}
	return e.bin
}

// runHook runs the hook body with sh in the repository, as git would.
func (e *hookEnv) runHook(withVat bool, extra ...string) (int, string) {
	e.t.Helper()
	script := filepath.Join(e.t.TempDir(), "post-merge")
	if err := os.WriteFile(script, []byte(Body), 0o755); err != nil {
		e.t.Fatal(err)
	}
	cmd := exec.Command("sh", script)
	cmd.Dir = e.repo
	cmd.Env = append([]string{
		"PATH=" + e.path(withVat),
		"HOME=" + filepath.Dir(e.global),
		"GIT_CONFIG_GLOBAL=" + e.global,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_EXEC_PATH=" + e.gitExecPath(),
		"VAT_TEST_LOG=" + e.log,
	}, extra...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		e.t.Fatalf("run hook: %v", err)
	}
	return code, stderr.String()
}

func (e *hookEnv) calls() []string {
	content, _ := os.ReadFile(e.log)
	text := strings.TrimSpace(string(content))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func (e *hookEnv) optIn() { e.git("config", "--local", OptInKey, OptInValue) }

func TestTheHookRunsRepairWithExactlyTheseArguments(t *testing.T) {
	e := newHookEnv(t)
	e.optIn()

	code, stderr := e.runHook(true)

	calls := e.calls()
	if code != 0 || len(calls) != 2 || calls[0] != "repair --help" || calls[1] != "repair --quiet --keep-requires" {
		t.Errorf("exit %d, calls %q, stderr %q", code, calls, stderr)
	}
}

func TestTheHookDoesNothingWhenAGuardStopsIt(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		optIn   bool
		withVat bool
		env     []string
		want    int // calls expected
	}{
		{"vat started the merge", true, true, []string{"VAT_ACTIVE=1"}, 0},
		{"vat is not on PATH", true, false, nil, 0},
		{"the clone has not opted in", false, true, nil, 0},
		{"the vat on PATH has no repair", true, true, []string{"VAT_TEST_HELP_EXIT=2"}, 1},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			e := newHookEnv(t)
			if testCase.optIn {
				e.optIn()
			}

			code, _ := e.runHook(testCase.withVat, testCase.env...)

			calls := e.calls()
			if code != 0 || len(calls) != testCase.want {
				t.Errorf("exit %d, calls %q", code, calls)
			}
			for _, call := range calls {
				if strings.HasPrefix(call, "repair --quiet") {
					t.Errorf("repair ran: %q", calls)
				}
			}
		})
	}
}

func TestTheHookIgnoresAGlobalOptIn(t *testing.T) {
	e := newHookEnv(t)
	e.git("config", "--global", OptInKey, OptInValue)

	_, _ = e.runHook(true)

	if calls := e.calls(); len(calls) != 0 {
		t.Errorf("a global vat.hooks ran repair: %q", calls)
	}
}

func TestTheHookHidesGitsRepositoryVariablesFromVat(t *testing.T) {
	e := newHookEnv(t)
	e.optIn()

	_, _ = e.runHook(true, "GIT_DIR=.git", "GIT_INDEX_FILE=.git/index")

	seen, _ := os.ReadFile(e.log + ".env")
	if len(strings.TrimSpace(string(seen))) != 0 {
		t.Errorf("vat saw git's repository variables:\n%s", seen)
	}
	if len(e.calls()) != 2 {
		t.Errorf("calls %q", e.calls())
	}
}

func TestAFailedRepairPrintsOneLineAndTheHookStillSucceeds(t *testing.T) {
	e := newHookEnv(t)
	e.optIn()

	code, stderr := e.runHook(true, "VAT_TEST_REPAIR_EXIT=1")

	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if code != 0 || len(lines) != 1 || !strings.Contains(lines[0], "merge succeeded") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestARealMergeRunsTheHookAndDoesNotDependOnIt(t *testing.T) {
	e := newHookEnv(t)
	e.optIn()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(e.repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a", "a\n")
	e.git("add", "a")
	e.git("commit", "--quiet", "-m", "a")
	e.git("checkout", "--quiet", "-b", "topic")
	write("b", "b\n")
	e.git("add", "b")
	e.git("commit", "--quiet", "-m", "b")
	e.git("checkout", "--quiet", "main")
	report, err := Install(t.Context(), Options{Root: e.repo})
	if err != nil || report.Warnings() != 0 {
		t.Fatalf("install: %v %+v", err, report)
	}

	cmd := exec.Command("git", "merge", "--quiet", "--no-edit", "topic")
	cmd.Dir = e.repo
	cmd.Env = append(os.Environ(), "PATH="+e.path(true)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"VAT_TEST_LOG="+e.log, "VAT_TEST_REPAIR_EXIT=1")
	out, err := cmd.CombinedOutput()

	if err != nil {
		t.Fatalf("the merge failed: %v\n%s", err, out)
	}
	if _, statErr := os.Stat(filepath.Join(e.repo, "b")); statErr != nil {
		t.Error("the merge result is missing")
	}
	if calls := e.calls(); len(calls) != 2 || calls[1] != "repair --quiet --keep-requires" {
		t.Errorf("the hook did not run repair: %q", calls)
	}
}
