package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// vat is installed several ways and each one owns the binary differently. A
// tool that overwrites itself under a package manager's prefix leaves that
// manager describing a file it no longer wrote, so the upgrade has to be
// performed by whoever installed it — which means recognising who that was.
func TestTheUpgradeCommandFollowsHowTheBinaryWasInstalled(t *testing.T) {
	for _, testCase := range []struct {
		name string
		path string
		want string
	}{
		{"homebrew cellar", "/opt/homebrew/Cellar/vat/0.6.2/bin/vat", "brew"},
		{"homebrew intel prefix", "/usr/local/Cellar/vat/0.6.2/bin/vat", "brew"},
		{"linuxbrew", "/home/linuxbrew/.linuxbrew/Cellar/vat/0.6.2/bin/vat", "brew"},
		{"go install", "/Users/someone/go/bin/vat", "go"},
		{"unpacked archive", "/Users/someone/Downloads/vat_darwin_arm64/vat", ""},
		{"system path", "/usr/bin/vat", ""},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Act
			name, args, ok := upgradeCommandFor(testCase.path)

			// Assert
			if testCase.want == "" {
				if ok {
					t.Errorf("an install vat cannot account for was answered with %q %v", name, args)
				}
				return
			}
			if !ok {
				t.Fatalf("%s was not recognised", testCase.path)
			}
			if name != testCase.want {
				t.Errorf("command = %q, want %q", name, testCase.want)
			}
			if len(args) == 0 {
				t.Error("the command carries no arguments, so it would upgrade nothing")
			}
		})
	}
}

// `brew upgrade vat` resolves against the tap only while it is tapped. Naming
// it in full costs nothing and removes the one way this upgrades a different
// formula that happens to share the name.
func TestTheBrewUpgradeNamesTheTapInFull(t *testing.T) {
	// Act
	_, args, ok := upgradeCommandFor("/opt/homebrew/Cellar/vat/0.6.2/bin/vat")

	// Assert
	if !ok {
		t.Fatal("a Homebrew install was not recognised")
	}
	if !strings.Contains(strings.Join(args, " "), "takealook97/tap/vat") {
		t.Errorf("args = %v; they do not name the tap the formula comes from", args)
	}
}

// A Homebrew or `go install` binary is often reached through a link on PATH
// whose own directory says nothing about the installer. Classifying the link's
// path instead of its target reports a recognisable install as unknown.
func TestUpgradeResolvesASymlinkedBinary(t *testing.T) {
	// Arrange
	base := t.TempDir()
	target := filepath.Join(base, "go", "bin", "vat")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := os.WriteFile(target, []byte("binary"), 0o755); err != nil {
		t.Fatalf("write: %v", err)
	}
	linkDir := filepath.Join(base, "links")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatalf("create: %v", err)
	}
	link := filepath.Join(linkDir, "vat")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this platform cannot create a symbolic link here: %v", err)
	}

	// Act
	name, _, ok := upgradeCommandFor(resolveExecutable(link))

	// Assert
	if !ok || name != "go" {
		t.Errorf("a link to %s was classified as %q (recognised %v), want go", target, name, ok)
	}
}

func TestUpgradeClassifiesAnUnresolvablePathAsGiven(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "go", "bin", "vat")
	if got := resolveExecutable(missing); got != missing {
		t.Errorf("resolveExecutable(%q) = %q, want the path unchanged", missing, got)
	}
}
