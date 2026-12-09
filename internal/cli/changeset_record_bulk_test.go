package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/changeset"
)

// bulkFixture writes records straight through Save, which is how every record
// a released vat wrote looks on disk.
func bulkFixture(t *testing.T) *workspaceFixture {
	t.Helper()
	h := adoptedFixture(t, "payments")
	closed := func(id, closedAt string) changeset.Changeset {
		return changeset.Changeset{ID: id, Objective: "work " + id, Status: changeset.StatusClosed,
			OpenedAt: "2025-12-01", ClosedAt: closedAt, Acceptance: "passes",
			Repositories: []changeset.Participant{{Name: "payments", RollbackPoint: "abc"}}}
	}
	withKnowledge := closed("CS-0003", "2026-01-05")
	withKnowledge.Knowledge = []string{"D-0001"}
	withReason := closed("CS-0004", "2026-01-05")
	withReason.NoRecordReason = "already said"
	open := closed("CS-0005", "")
	open.Status = changeset.StatusOpen
	abandoned := closed("CS-0006", "2026-01-01")
	abandoned.Status = changeset.StatusAbandoned
	for _, set := range []changeset.Changeset{
		closed("CS-0001", "2026-01-10"), closed("CS-0002", "2026-02-01"), withKnowledge, withReason,
		open, abandoned, closed("CS-0007", "soon"), closed("CS-0008", "2026-01-03"), closed("CS-0009", "2026-01-03"),
	} {
		if err := changeset.Save(h.root, set); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(id, from, to string) {
		path := h.path(changeset.Path(id))
		writeFile(t, path, strings.Replace(readFile(t, path), from, to, 1))
	}
	edit("CS-0008", "status: closed\n", "status: closed # closed by hand after the review\n")
	edit("CS-0009", "objective: work CS-0009\n", "")
	edit("CS-0009", "status: closed\n", "status: closed\nobjective: work CS-0009\n")
	writeFile(t, h.path(changeset.Path("CS-0010")), "id: CS-0010\nsurprise: true\n")
	return h
}

func ids(items []bulkOutcome) string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.ID)
	}
	return strings.Join(out, ",")
}

func TestRecordClosedBeforeListsWithoutWriting(t *testing.T) {
	h := bulkFixture(t)
	before := snapshot(t, h.root)
	output := h.mustRun("changeset", "record", "--closed-before", "2026-02-01", "--no-record", "predates knowledge tracking")
	output = strings.Join(strings.Fields(output), " ")
	for _, want := range []string{"CS-0001 would be settled: work CS-0001", `CS-0007 skipped: closed_at "soon"`, "CS-0008 skipped: a save would rewrite", "CS-0009 skipped: a save would rewrite", "CS-0010 skipped: could not be read", "--apply"} {
		if !strings.Contains(output, want) {
			t.Errorf("missing %q in:\n%s", want, output)
		}
	}
	for _, absent := range []string{"CS-0002", "CS-0003", "CS-0004", "CS-0005", "CS-0006"} {
		if strings.Contains(output, absent) {
			t.Errorf("%s listed line by line:\n%s", absent, output)
		}
	}
	for _, count := range []string{"2 changeset(s): not closed", "1 changeset(s): closed on or after the date",
		"1 changeset(s): already has knowledge", "1 changeset(s): already has a reason"} {
		if !strings.Contains(output, count) {
			t.Errorf("missing count line %q in:\n%s", count, output)
		}
	}
	assertUnchanged(t, before, snapshot(t, h.root))
}

func TestRecordClosedBeforeApplySettlesOnlyCandidates(t *testing.T) {
	h := bulkFixture(t)
	before := snapshot(t, h.root)
	var report bulkReport
	if code := h.runJSON(&report, "changeset", "record", "--closed-before", "2026-02-01", "--no-record", "predates knowledge tracking", "--apply"); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if ids(report.Written) != "CS-0001" || ids(report.Skipped) != "CS-0007,CS-0008,CS-0009,CS-0010" || ids(report.NotApplicable) != "CS-0002,CS-0003,CS-0004,CS-0005,CS-0006" || len(report.Conflicted) != 0 || !report.Applied {
		t.Fatalf("report = %+v", report)
	}
	settled, err := changeset.Load(h.root, "CS-0001")
	if err != nil || settled.NoRecordReason != "predates knowledge tracking" {
		t.Fatalf("settled = %+v %v", settled, err)
	}
	after := snapshot(t, h.root)
	delete(before, h.path(changeset.Path("CS-0001")))
	delete(after, h.path(changeset.Path("CS-0001")))
	assertUnchanged(t, before, after)
	// lint stops at a record it cannot read, which is that record's own finding.
	if err := os.Remove(h.path(changeset.Path("CS-0010"))); err != nil {
		t.Fatal(err)
	}
	lint := h.mustRun("lint", "--only", "changeset/closed-unrecorded")
	if strings.Contains(lint, "CS-0001") {
		t.Fatalf("still reported: %s", lint)
	}
	var again bulkReport
	h.runJSON(&again, "changeset", "record", "--closed-before", "2026-02-01", "--no-record", "predates knowledge tracking", "--apply")
	if len(again.Written) != 0 {
		t.Fatalf("second apply settled %s", ids(again.Written))
	}
}

func TestRecordClosedBeforeRefusesBadInvocations(t *testing.T) {
	for name, args := range map[string][]string{
		"blank reason":  {"--closed-before", "2026-02-01", "--no-record", " "},
		"no reason":     {"--closed-before", "2026-02-01"},
		"bad date":      {"--closed-before", "2026-02-30", "--no-record", "x"},
		"trailing text": {"--closed-before", "2026-02-01x", "--no-record", "x"},
		"with id":       {"CS-0001", "--closed-before", "2026-02-01", "--no-record", "x"},
		"knowledge":     {"--closed-before", "2026-02-01", "--knowledge", "D-0001"},
		"apply alone":   {"CS-0001", "--no-record", "x", "--apply"},
	} {
		t.Run(name, func(t *testing.T) {
			h := adoptedFixture(t, "payments")
			code, output := h.run(append([]string{"changeset", "record"}, args...)...)
			if code != ExitUsage {
				t.Fatalf("exit %d: %s", code, output)
			}
		})
	}
}

func TestRecordClosedBeforeWithNoRecordsSaysSo(t *testing.T) {
	h := adoptedFixture(t, "payments")
	output := h.mustRun("changeset", "record", "--closed-before", "2026-02-01", "--no-record", "x")
	if !strings.Contains(output, "No closed changeset before that date is unsettled.") {
		t.Fatal(output)
	}
	var report bulkReport
	h.runJSON(&report, "changeset", "record", "--closed-before", "2026-02-01", "--no-record", "x")
	raw, _ := json.Marshal(report)
	if string(raw) != `{"applied":false,"written":[],"skipped":[],"conflicted":[],"errored":[],"not_applicable":[]}` {
		t.Fatal(string(raw))
	}
}

func TestBulkWriteKeepsAnEditThatArrivedAfterTheRead(t *testing.T) {
	h := bulkFixture(t)
	snapshot := changeset.Read(h.root, "CS-0001")
	path := filepath.Join(h.root, changeset.Path("CS-0001"))
	edited := string(snapshot.Bytes) + "# a person's later note\n"
	writeFile(t, path, edited)
	report := newBulkReport(true)
	updated := changeset.WithKnowledge(snapshot.Set, nil, "x")
	bulkWrite(h.root, &report, bulkOutcome{ID: "CS-0001"}, updated, snapshot.Bytes)
	if ids(report.Conflicted) != "CS-0001" || readFile(t, path) != edited {
		t.Fatalf("report = %+v", report)
	}
}

// threeClosed saves three closed, canonical records that every bulk command
// would settle.
func threeClosed(t *testing.T) *workspaceFixture {
	t.Helper()
	h := adoptedFixture(t, "payments")
	for _, id := range []string{"CS-0001", "CS-0002", "CS-0003"} {
		set := changeset.Changeset{ID: id, Objective: "work " + id, Status: changeset.StatusClosed,
			OpenedAt: "2025-12-01", ClosedAt: "2026-01-10", Acceptance: "passes",
			Repositories: []changeset.Participant{{Name: "payments", RollbackPoint: missingPoint}}}
		if err := changeset.Save(h.root, set); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func onGuardedSave(t *testing.T, hook func(id string)) {
	t.Helper()
	original := beforeGuardedSave
	t.Cleanup(func() { beforeGuardedSave = original })
	beforeGuardedSave = hook
}

func TestRecordClosedBeforeReportsEveryRecordWhenOneVanishesMidRun(t *testing.T) {
	h := threeClosed(t)
	onGuardedSave(t, func(id string) {
		if id == "CS-0002" {
			if err := os.Remove(h.path(changeset.Path(id))); err != nil {
				t.Error(err)
			}
		}
	})
	var report bulkReport
	code := h.runJSONFailing(&report, "changeset", "record", "--closed-before", "2026-02-01", "--no-record", "x", "--apply")
	if code == ExitOK {
		t.Fatal("exit 0 with a conflicted record")
	}
	if ids(report.Written) != "CS-0001,CS-0003" || ids(report.Conflicted) != "CS-0002" {
		t.Fatalf("report = %+v", report)
	}
}

func TestRecordClosedBeforeReportsARecordThatCannotBeWrittenAndCarriesOn(t *testing.T) {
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
	code := h.runJSONFailing(&report, "changeset", "record", "--closed-before", "2026-02-01", "--no-record", "x", "--apply")
	if code == ExitOK {
		t.Fatal("exit 0 with a failed record")
	}
	if ids(report.Written) != "CS-0001,CS-0003" || ids(report.Errored) != "CS-0002" || report.Errored[0].Reason == "" {
		t.Fatalf("report = %+v", report)
	}
}

func TestRecordClosedBeforeNamesGuardSkipsWithAdviceThatDoesNotLoop(t *testing.T) {
	h := bulkFixture(t)
	output := strings.Join(strings.Fields(h.mustRun("changeset", "record", "--closed-before", "2026-02-01", "--no-record", "x")), " ")
	if !strings.Contains(output, "CS-0008 skipped: a save would rewrite more than the one field") ||
		!strings.Contains(output, "use `vat changeset record <id>` for it") || strings.Contains(output, "single-id form") {
		t.Fatalf("advice: %s", output)
	}
}

// runJSONFailing is runJSON for a run that is expected to exit non-zero. The
// whole of stdout must be the one document: a sentence after it would break
// every reader that parses the stream.
func (h *workspaceFixture) runJSONFailing(target any, args ...string) int {
	h.t.Helper()
	code, stdout, _ := h.runSplit(args...)
	if err := json.Unmarshal([]byte(stdout), target); err != nil {
		h.t.Fatalf("stdout of %v is not one JSON document: %v\n%s", args, err, stdout)
	}
	return code
}

func TestBulkCommandsPrintOneJSONDocumentWhenARecordConflicts(t *testing.T) {
	for name, args := range map[string][]string{
		"record --closed-before": {"changeset", "record", "--closed-before", "2026-02-01", "--no-record", "x", "--apply"},
		"rollback-lost":          {"changeset", "rollback-lost", "--reason", "x", "--apply"},
	} {
		t.Run(name, func(t *testing.T) {
			h := threeClosed(t)
			onGuardedSave(t, func(id string) {
				if id == "CS-0002" {
					if err := os.Remove(h.path(changeset.Path(id))); err != nil {
						t.Error(err)
					}
				}
			})
			code, stdout, _ := h.runSplit(args...)
			if code != ExitFindings {
				t.Fatalf("exit = %d, want %d", code, ExitFindings)
			}
			if !json.Valid([]byte(stdout)) {
				t.Fatalf("stdout is not one JSON document:\n%s", stdout)
			}
		})
	}
}

func TestBulkCommandsStillSumUpAFailureInText(t *testing.T) {
	h := threeClosed(t)
	onGuardedSave(t, func(id string) {
		if id == "CS-0002" {
			if err := os.Remove(h.path(changeset.Path(id))); err != nil {
				t.Error(err)
			}
		}
	})
	code, output := h.run("changeset", "record", "--closed-before", "2026-02-01", "--no-record", "x", "--apply")
	if code != ExitFindings || !strings.Contains(output, "1 record(s) changed while vat was writing; run again") {
		t.Fatalf("exit %d, output:\n%s", code, output)
	}
}
