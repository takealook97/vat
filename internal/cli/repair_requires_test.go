package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// modes records every path's permission bits outside .git, which snapshot
// does not, so a test can assert a blocked run changed no mode either.
func modes(t *testing.T, root string) map[string]fs.FileMode {
	t.Helper()
	out := map[string]fs.FileMode{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		out[path] = info.Mode()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertModesUnchanged(t *testing.T, before, after map[string]fs.FileMode) {
	t.Helper()
	for path, mode := range after {
		if before[path] != mode {
			t.Errorf("%s mode %v, was %v", path, mode, before[path])
		}
	}
}

// pendingManifest reports whether --check output plans a change to vat.yaml.
func pendingManifest(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "would change") && strings.Contains(line, "vat.yaml") {
			return true
		}
	}
	return false
}

func TestRepairWritesNothingWhenTheRequiresTextCannotBeRewritten(t *testing.T) {
	for _, c := range []struct{ name, block, form string }{
		{"flow mapping", "requires: {vat: '>=0.8.0 <0.9.0'}\n", "flow mapping"},
		{"anchored scalar", "requires:\n  vat: &range '>=0.8.0 <0.9.0'\n", "anchor"},
		{"quoted key", "requires:\n  \"vat\": '>=0.8.0 <0.9.0'\n", "`vat: <constraint>`"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := adoptedFixture(t, "payments")
			writeFile(t, h.path("vat.yaml"), readFile(t, h.path("vat.yaml"))+c.block)
			// A later step must have work, or a run that wrongly carried on
			// would look the same as one that stopped.
			if err := os.Remove(h.path("CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
			before, beforeModes := snapshot(t, h.root), modes(t, h.root)

			for _, args := range [][]string{{"repair", "--check"}, {"repair"}} {
				code, output := h.runAs("0.9.0", args...)

				if code == ExitOK {
					t.Errorf("vat %s exit 0:\n%s", strings.Join(args, " "), output)
				}
				for _, want := range []string{c.form, "'>=0.8.0 <0.10.0'", "nothing was written"} {
					if !strings.Contains(output, want) {
						t.Errorf("vat %s does not say %q:\n%s", strings.Join(args, " "), want, output)
					}
				}
				if pendingManifest(output) {
					t.Errorf("vat %s plans a manifest change it cannot make:\n%s", strings.Join(args, " "), output)
				}
			}
			assertUnchanged(t, before, snapshot(t, h.root))
			assertModesUnchanged(t, beforeModes, modes(t, h.root))
		})
	}
}

func TestRepairKeepsTheManifestsPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no POSIX permission bits to preserve")
	}
	h := pinned(t, ">=0.8.0 <0.9.0")
	if err := os.Chmod(h.path("vat.yaml"), 0o600); err != nil {
		t.Fatal(err)
	}

	if code, output := h.runAs("0.9.0", "repair"); code != ExitOK {
		t.Fatalf("exit %d:\n%s", code, output)
	}

	info, err := os.Stat(h.path("vat.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("vat.yaml is %v after widening, want -rw-------", info.Mode().Perm())
	}
	if !strings.Contains(readFile(t, h.path("vat.yaml")), "<0.10.0") {
		t.Error("the range was not widened")
	}
}

func TestRepairRefusesALinkedManifest(t *testing.T) {
	h := pinned(t, ">=0.8.0 <0.9.0")
	target := filepath.Join(t.TempDir(), "vat.yaml")
	content := readFile(t, h.path("vat.yaml"))
	writeFile(t, target, content)
	if err := os.Remove(h.path("vat.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, h.path("vat.yaml")); err != nil {
		t.Skipf("this platform cannot create a symbolic link without privilege: %v", err)
	}
	if err := os.Remove(h.path("CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	before, beforeModes := snapshot(t, h.root), modes(t, h.root)

	code, output := h.runAs("0.9.0", "repair")

	if code == ExitOK || !strings.Contains(output, "symbolic link") {
		t.Errorf("exit %d:\n%s", code, output)
	}
	info, err := os.Lstat(h.path("vat.yaml"))
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v", err)
	}
	if got := readFile(t, target); got != content {
		t.Errorf("repair wrote through the link:\n%s", got)
	}
	assertUnchanged(t, before, snapshot(t, h.root))
	assertModesUnchanged(t, beforeModes, modes(t, h.root))
}
