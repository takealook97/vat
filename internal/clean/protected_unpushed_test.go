package clean_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/takealook97/vat/internal/clean"
)

// A protected branch is never removed, so commits that exist only on it are
// the one thing clean must still say out loud.
func TestAProtectedBranchWithUnpushedCommitsIsUnlanded(t *testing.T) {
	cases := []struct {
		name    string
		branch  string
		pattern string
		apply   bool
	}{
		{name: "built-in name, plan", branch: "dev"},
		{name: "built-in name, apply", branch: "dev", apply: true},
		{name: "keep pattern, plan", branch: "keepme-1", pattern: "keepme-*"},
		{name: "keep pattern, apply", branch: "keepme-1", pattern: "keepme-*", apply: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			f := newFixture(t)
			if tc.pattern != "" {
				git(t, f.root, "config", "--add", "vat.cleanKeepBranch", tc.pattern)
			}
			tip := f.topic(tc.branch)

			// Act
			report := f.run(clean.Options{Apply: tc.apply}, nil)

			// Assert
			got := item(report, clean.KindBranch, tc.branch)
			if got.State != clean.StateUnlanded || got.Reason != "1 commits on no remote-tracking ref" {
				t.Errorf("%s = %+v", tc.branch, got)
			}
			if report.Clean() {
				t.Errorf("the report is clean with work only on this machine: %+v", report)
			}
			if !hasRef(f.root, "refs/heads/"+tc.branch) || git(t, f.root, "rev-parse", tc.branch) != tip {
				t.Errorf("%s was removed or moved", tc.branch)
			}
		})
	}
}

// A protected branch is long-lived by design; listing every pushed but
// unmerged one would make clean fail forever in any workspace with an
// integration branch.
func TestAPushedProtectedBranchThatHasNotLandedIsNotListed(t *testing.T) {
	for _, apply := range []bool{false, true} {
		// Arrange
		f := newFixture(t)
		f.topic("dev")
		git(t, f.root, "push", "--quiet", "origin", "dev")

		// Act
		report := f.run(clean.Options{Apply: apply}, nil)

		// Assert
		if got := item(report, clean.KindBranch, "dev"); got != (clean.Item{}) {
			t.Errorf("apply=%v: dev = %+v", apply, got)
		}
		if !report.Clean() {
			t.Errorf("apply=%v: not clean: %+v", apply, report)
		}
		if !hasRef(f.root, "refs/heads/dev") {
			t.Errorf("apply=%v: dev was removed", apply)
		}
	}
}

// The tracking-ref count needs only local refs, so a landing target that
// cannot be judged must not hide work that exists only on this machine.
func TestAProtectedBranchWithUnpushedCommitsIsUnlandedWhenLandingIsBlocked(t *testing.T) {
	// Arrange
	f := newFixture(t)
	f.topic("dev")

	// Act
	report := f.run(clean.Options{Remote: "nowhere"}, nil)

	// Assert
	got := item(report, clean.KindBranch, "dev")
	if got.State != clean.StateUnlanded || got.Reason != "1 commits on no remote-tracking ref" {
		t.Errorf("dev = %+v", got)
	}
}

// A graft changes what a revision walk sees, so the count could be made to
// read zero; the repository's git items are blocked, protected ones included.
func TestAProtectedBranchUnderAGraftsFileIsBlocked(t *testing.T) {
	for _, pushed := range []bool{false, true} {
		// Arrange
		f := newFixture(t)
		f.topic("dev")
		if pushed {
			git(t, f.root, "push", "--quiet", "origin", "dev")
		}
		grafts := filepath.Join(f.root, ".git", "info", "grafts")
		if err := os.MkdirAll(filepath.Dir(grafts), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(grafts, []byte(git(t, f.root, "rev-list", "--parents", "-n", "1", "main")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Act
		report := f.run(clean.Options{}, nil)

		// Assert
		got := item(report, clean.KindBranch, "dev")
		if got.State != clean.StateBlocked || got.Reason != "a grafts file rewrites its history, so nothing here is judged landed" {
			t.Errorf("pushed=%v: dev = %+v", pushed, got)
		}
	}
}
