package cli

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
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

func TestRollbackLostReportsEveryRecordWhenOneVanishesMidRun(t *testing.T) {
	h := threeClosed(t)
	onGuardedSave(t, func(id string) {
		if id == "CS-0002" {
			if err := os.Remove(h.path(changeset.Path(id))); err != nil {
				t.Error(err)
			}
		}
	})
	var report bulkReport
	code := h.runJSONFailing(&report, "changeset", "rollback-lost", "--reason", "x", "--apply")
	if code == ExitOK {
		t.Fatal("exit 0 with a conflicted record")
	}
	if ids(report.Written) != "CS-0001,CS-0003" || ids(report.Conflicted) != "CS-0002" {
		t.Fatalf("report = %+v", report)
	}
}

func TestRollbackLostReportsARecordThatCannotBeWrittenAndCarriesOn(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory that refuses writes")
	}
	h := threeClosed(t)
	dir := filepath.Dir(h.path(changeset.Path("CS-0001")))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	onGuardedSave(t, func(id string) {
		mode := os.FileMode(0o755)
		if id == "CS-0002" {
			mode = 0o555
		}
		if err := os.Chmod(dir, mode); err != nil {
			t.Error(err)
		}
	})
	var report bulkReport
	if code := h.runJSONFailing(&report, "changeset", "rollback-lost", "--reason", "x", "--apply"); code == ExitOK {
		t.Fatal("exit 0 with a failed record")
	}
	if ids(report.Written) != "CS-0001,CS-0003" || ids(report.Errored) != "CS-0002" {
		t.Fatalf("report = %+v", report)
	}
}

func TestRollbackLostCountsWhatItDoesNotApplyToAndAdvisesTruthfully(t *testing.T) {
	h := rollbackFixture(t)
	var report bulkReport
	h.runJSON(&report, "changeset", "rollback-lost", "--reason", "x")
	if ids(report.NotApplicable) != "CS-0002,CS-0003" {
		t.Fatalf("not applicable = %+v", report.NotApplicable)
	}
	if reasonOf(report.NotApplicable, "CS-0003", "payments") != "already recorded" ||
		reasonOf(report.NotApplicable, "CS-0002", "payments") != "nothing lost" {
		t.Fatalf("reasons = %+v", report.NotApplicable)
	}
	text := strings.Join(strings.Fields(h.mustRun("changeset", "rollback-lost", "--reason", "x")), " ")
	for _, want := range []string{"1 return point(s): already recorded", "1 return point(s): nothing lost",
		"edit the record by hand and set rollback_lost on that participant"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	if strings.Contains(text, "single-id form") {
		t.Errorf("advice points at the same guard: %s", text)
	}
}

func TestRollbackLostJudgesAClonedRepositoryWhosePathEndsInASpace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot create a directory whose name ends in a space")
	}
	// Arrange: git prints a path with its trailing space and vat trims the
	// answer, so a judgment that compares two paths calls this clone uncloned.
	h := adoptedFixture(t, "payments")
	h.mustRun("repo", "add", "spaced", "--origin", "file://"+h.upstream("payments"),
		"--branch", "spaced", "--path", "spaced ", "--no-clone")
	git(t, h.root, "clone", "--quiet", "file://"+h.upstream("payments"), "spaced ")
	saveRecord(t, h, "CS-0001", changeset.Participant{Name: "spaced", RollbackPoint: missingPoint})

	// Act
	var report bulkReport
	code := h.runJSON(&report, "changeset", "rollback-lost", "--reason", "attested")

	// Assert
	if code != ExitOK || len(report.Written) != 1 || report.Written[0].Participant != "spaced" {
		t.Fatalf("exit %d, report = %+v", code, report)
	}
}

func TestRollbackLostNamesARecordWithDuplicateParticipantsEvenWhenNothingIsLost(t *testing.T) {
	// Arrange
	h := adoptedFixture(t, "payments")
	head := strings.TrimSpace(gitOutput(t, h.path("payments"), "rev-parse", "HEAD"))
	saveRecord(t, h, "CS-0001",
		changeset.Participant{Name: "payments", RollbackPoint: head},
		changeset.Participant{Name: "payments", RollbackPoint: head})

	// Act
	var report bulkReport
	code := h.runJSON(&report, "changeset", "rollback-lost", "--reason", "attested", "--apply")

	// Assert
	if code != ExitOK || len(report.Written) != 0 {
		t.Fatalf("exit %d, report = %+v", code, report)
	}
	if !strings.Contains(reasonOf(report.Skipped, "CS-0001", "payments"), "share a name") {
		t.Fatalf("the record is not named: %+v", report)
	}
}

func TestRollbackLostCountsAConflictInReturnPointsNotRecords(t *testing.T) {
	// Arrange: one record, two lost return points, and the record changes
	// between the read and the write.
	h := adoptedFixture(t, "payments", "ledger")
	saveRecord(t, h, "CS-0001",
		changeset.Participant{Name: "payments", RollbackPoint: missingPoint},
		changeset.Participant{Name: "ledger", RollbackPoint: missingPoint})
	onGuardedSave(t, func(id string) {
		if err := os.Remove(h.path(changeset.Path(id))); err != nil {
			t.Error(err)
		}
	})

	// Act
	code, output := h.run("changeset", "rollback-lost", "--reason", "attested", "--apply")

	// Assert
	if code != ExitFindings || !strings.Contains(output, "2 return point(s) changed while vat was writing; run again") {
		t.Fatalf("exit %d, output:\n%s", code, output)
	}
	if strings.Contains(output, "2 record(s)") {
		t.Fatalf("two return points of one record were counted as two records:\n%s", output)
	}
}
