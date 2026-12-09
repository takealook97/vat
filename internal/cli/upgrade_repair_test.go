package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/ui"
)

// fakeInstall stands in for the network, the installer and the new binary.
type fakeInstall struct {
	gobin        string // where `go env GOBIN` says binaries go
	version      string // what the installed binary's `version` prints
	installFails bool
	repairFails  bool
	calls        [][]string
	dirs         []string
}

func (f *fakeInstall) run(_ context.Context, dir, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	f.dirs = append(f.dirs, dir)
	switch {
	case name == "go" && len(args) > 0 && args[0] == "install":
		if f.installFails {
			return []byte("install failed"), errors.New("exit status 1")
		}
		return nil, nil
	case name == "go" && strings.Join(args, " ") == "env GOBIN":
		return []byte(f.gobin + "\n"), nil
	case len(args) == 1 && args[0] == "version":
		return []byte(f.version + "\n"), nil
	case len(args) > 0 && args[len(args)-1] == "repair":
		if f.repairFails {
			return []byte("repair: boom"), errors.New("exit status 1")
		}
		return []byte("OK repair"), nil
	}
	return nil, errors.New("unexpected command")
}

func (f *fakeInstall) repairs() [][]string {
	var found [][]string
	for _, call := range f.calls {
		if call[len(call)-1] == "repair" {
			found = append(found, call)
		}
	}
	return found
}

// setUpUpgrade installs the fake and returns it with the path the new binary
// sits at.
func setUpUpgrade(t *testing.T, newVersion string) (*fakeInstall, string) {
	t.Helper()
	base := t.TempDir()
	running := filepath.Join(base, "go", "bin", "vat")
	gobin := filepath.Join(base, "gobin")
	name := "vat"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	installed := filepath.Join(gobin, name)
	for _, path := range []string{running, installed} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("binary"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fake := &fakeInstall{gobin: gobin, version: newVersion}
	previous := [3]any{lookupLatestRelease, executablePath, runProgram}
	t.Cleanup(func() {
		lookupLatestRelease = previous[0].(func(context.Context) (string, error))
		executablePath = previous[1].(func() (string, error))
		runProgram = previous[2].(func(context.Context, string, string, ...string) ([]byte, error))
	})
	lookupLatestRelease = func(context.Context) (string, error) { return "v0.9.1", nil }
	executablePath = func() (string, error) { return running, nil }
	runProgram = fake.run
	// A different vat on PATH must never be the one that runs.
	decoy := t.TempDir()
	if err := os.WriteFile(filepath.Join(decoy, name), []byte("decoy"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", decoy+string(os.PathListSeparator)+os.Getenv("PATH"))
	return fake, installed
}

func runUpgrade(t *testing.T, cwd, root string, quiet bool) (int, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := &Env{
		Printer: ui.NewWith(&out, &errOut, false).WithQuiet(quiet), Now: testNow,
		Cwd: cwd, Root: root, ToolVersion: "v0.9.0", Quiet: quiet,
	}
	code := dispatch(context.Background(), env, Root(), []string{"upgrade"}, nil)
	return code, out.String() + errOut.String()
}

func TestUpgradeRunsTheVerifiedBinarysRepairOnce(t *testing.T) {
	for _, quiet := range []bool{false, true} {
		h := adoptedFixture(t)
		fake, installed := setUpUpgrade(t, "v0.9.1")

		code, output := runUpgrade(t, h.root, h.root, quiet)

		repairs := fake.repairs()
		if code != ExitOK || len(repairs) != 1 {
			t.Fatalf("exit %d, repairs %q\n%s", code, repairs, output)
		}
		if repairs[0][0] != installed {
			t.Errorf("ran %s, want the installer's destination %s", repairs[0][0], installed)
		}
		if quiet != (repairs[0][1] == "--quiet") {
			t.Errorf("quiet=%v, repair args %q", quiet, repairs[0])
		}
		if got := fake.dirs[len(fake.dirs)-1]; got != h.root {
			t.Errorf("repair ran in %s, want the unchanged working directory %s", got, h.root)
		}
	}
}

func TestUpgradeRunsNoRepairItCannotVerify(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		version string
		missing bool
	}{
		{"same version", "v0.9.0", false},
		{"older version", "v0.8.2", false},
		{"unreadable version", "vat dev", false},
		{"no binary where the installer writes", "v0.9.1", true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			h := adoptedFixture(t)
			fake, installed := setUpUpgrade(t, testCase.version)
			if testCase.missing {
				if err := os.Remove(installed); err != nil {
					t.Fatal(err)
				}
			}

			code, output := runUpgrade(t, h.root, h.root, false)

			if code != ExitOK || len(fake.repairs()) != 0 || !strings.Contains(output, "run vat repair in each workspace") {
				t.Errorf("exit %d, repairs %q\n%s", code, fake.repairs(), output)
			}
		})
	}
}

func TestUpgradeOutsideAWorkspaceRunsNoRepair(t *testing.T) {
	fake, _ := setUpUpgrade(t, "v0.9.1")
	outside := t.TempDir()

	code, output := runUpgrade(t, outside, "", false)

	if code != ExitOK || len(fake.repairs()) != 0 || !strings.Contains(output, "run vat repair in each workspace") {
		t.Errorf("exit %d, repairs %q\n%s", code, fake.repairs(), output)
	}
}

func TestAFailedInstallRunsNothingMore(t *testing.T) {
	h := adoptedFixture(t)
	fake, _ := setUpUpgrade(t, "v0.9.1")
	fake.installFails = true

	code, _ := runUpgrade(t, h.root, h.root, false)

	if code == ExitOK || len(fake.calls) != 1 {
		t.Errorf("exit %d, calls %q", code, fake.calls)
	}
}

func TestAFailedRepairIsReportedApartFromTheInstall(t *testing.T) {
	h := adoptedFixture(t)
	fake, _ := setUpUpgrade(t, "v0.9.1")
	fake.repairFails = true

	code, output := runUpgrade(t, h.root, h.root, false)

	if code != ExitFindings || !strings.Contains(output, "is installed, but its vat repair failed") ||
		!strings.Contains(output, "The upgrade succeeded") {
		t.Errorf("exit %d\n%s", code, output)
	}
}
