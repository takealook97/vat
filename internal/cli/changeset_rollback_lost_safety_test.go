package cli

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/changeset"
)

func saveRecord(t *testing.T, h *workspaceFixture, id string, participants ...changeset.Participant) {
	t.Helper()
	set := changeset.Changeset{ID: id, Objective: "work " + id, Status: changeset.StatusOpen,
		OpenedAt: "2026-01-01", Repositories: participants}
	if err := changeset.Save(h.root, set); err != nil {
		t.Fatal(err)
	}
}

// listTree names every entry under dir, so a test can see a file appear.
func listTree(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		names = append(names, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	return names
}

func TestRollbackLostSkipsARecordWithTwoParticipantsOfOneName(t *testing.T) {
	h := adoptedFixture(t, "payments")
	head := strings.TrimSpace(gitOutput(t, h.path("payments"), "rev-parse", "HEAD"))
	saveRecord(t, h, "CS-0001",
		changeset.Participant{Name: "payments", RollbackPoint: head},
		changeset.Participant{Name: "payments", RollbackPoint: missingPoint})
	path := h.path(changeset.Path("CS-0001"))
	before := readFile(t, path)
	var report bulkReport
	if code := h.runJSON(&report, "changeset", "rollback-lost", "--reason", "attested", "--apply"); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if len(report.Written) != 0 || !strings.Contains(reasonOf(report.Skipped, "CS-0001", "payments"), "share a name") {
		t.Fatalf("report = %+v", report)
	}
	if readFile(t, path) != before {
		t.Fatal("the record was rewritten")
	}
}

func TestRollbackLostSkipsAParticipantWhoseDirectoryIsNotARepositoryOfItsOwn(t *testing.T) {
	h := adoptedFixture(t, "payments")
	h.mustRun("repo", "add", "hollow", "--origin", "https://example.invalid/hollow", "--no-clone")
	if err := os.MkdirAll(h.path("hollow", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	saveRecord(t, h, "CS-0001", changeset.Participant{Name: "hollow", RollbackPoint: missingPoint})
	var report bulkReport
	h.runJSON(&report, "changeset", "rollback-lost", "--reason", "attested", "--apply")
	if len(report.Written) != 0 || !strings.Contains(reasonOf(report.Skipped, "CS-0001", "hollow"), "not cloned") {
		t.Fatalf("report = %+v", report)
	}
}

// promisorFixture clones a repository the way a partial clone does and then
// removes every setting except the promisor flag on the remote, which is how a
// lookup can still fetch with nothing that looks like a filter.
func promisorFixture(t *testing.T) (*workspaceFixture, string) {
	t.Helper()
	h := adoptedFixture(t, "payments")
	upstream := h.upstream("payments")
	git(t, upstream, "config", "uploadpack.allowFilter", "true")
	blob := strings.TrimSpace(gitOutput(t, upstream, "rev-parse", "HEAD:README.md"))
	h.mustRun("repo", "add", "lazy", "--origin", "file://"+upstream, "--branch", "lazy", "--no-clone")
	git(t, h.root, "clone", "--quiet", "--filter=blob:none", "--no-checkout", "file://"+upstream, "lazy")
	git(t, h.path("lazy"), "config", "--unset", "remote.origin.partialclonefilter")
	return h, blob
}

func TestRollbackLostNeverLetsTheLookupFetchFromAPromisorRemote(t *testing.T) {
	h, blob := promisorFixture(t)
	objects := h.path("lazy", ".git", "objects")
	before := listTree(t, objects)
	saveRecord(t, h, "CS-0001", changeset.Participant{Name: "lazy", RollbackPoint: blob})
	var report bulkReport
	h.runJSON(&report, "changeset", "rollback-lost", "--reason", "attested")
	if len(report.Written) != 0 || !strings.Contains(reasonOf(report.Skipped, "CS-0001", "lazy"), "partial") {
		t.Fatalf("report = %+v", report)
	}
	if after := listTree(t, objects); strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("the preview wrote into the object directory:\nbefore %v\nafter %v", before, after)
	}
}

func TestObjectLookupDoesNotFetchLazily(t *testing.T) {
	h, blob := promisorFixture(t)
	objects := h.path("lazy", ".git", "objects")
	before := listTree(t, objects)
	_, _ = gitObjectLookup(context.Background(), h.path("lazy"), blob)
	if after := listTree(t, objects); strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("the lookup fetched:\nbefore %v\nafter %v", before, after)
	}
}
