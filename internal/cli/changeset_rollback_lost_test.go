package cli

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/takealook97/vat/internal/changeset"
)

const missingPoint = "0123456789abcdef0123456789abcdef01234567"

func rollbackFixture(t *testing.T) *workspaceFixture {
	t.Helper()
	h := adoptedFixture(t, "payments")
	head := strings.TrimSpace(gitOutput(t, h.path("payments"), "rev-parse", "HEAD"))
	origin := "file://" + h.upstream("payments")
	h.mustRun("repo", "add", "shallow", "--origin", origin, "--branch", "release", "--no-clone")
	h.mustRun("repo", "add", "partial", "--origin", origin, "--branch", "stable", "--no-clone")
	h.mustRun("repo", "add", "ghost", "--origin", "https://example.invalid/ghost", "--no-clone")
	git(t, h.root, "clone", "--quiet", "--depth", "1", origin, "shallow")
	git(t, h.root, "clone", "--quiet", origin, "partial")
	git(t, h.path("partial"), "config", "remote.origin.partialclonefilter", "blob:none")
	record := func(id string, participants ...changeset.Participant) {
		set := changeset.Changeset{ID: id, Objective: "work " + id, Status: changeset.StatusOpen,
			OpenedAt: "2026-01-01", Repositories: participants}
		if err := changeset.Save(h.root, set); err != nil {
			t.Fatal(err)
		}
	}
	record("CS-0001",
		changeset.Participant{Name: "payments", RollbackPoint: missingPoint},
		changeset.Participant{Name: "shallow", RollbackPoint: missingPoint},
		changeset.Participant{Name: "partial", RollbackPoint: missingPoint},
		changeset.Participant{Name: "ghost", RollbackPoint: missingPoint})
	record("CS-0002",
		changeset.Participant{Name: "payments", RollbackPoint: head},
		changeset.Participant{Name: "payments-abbrev", RollbackPoint: "0123456"})
	record("CS-0003", changeset.Participant{Name: "payments", RollbackPoint: missingPoint, RollbackLost: "said before"})
	record("CS-0004", changeset.Participant{Name: "payments", RollbackPoint: missingPoint})
	path := h.path(changeset.Path("CS-0004"))
	writeFile(t, path, strings.Replace(readFile(t, path), "status: open\n", "status: open # by hand\n", 1))
	return h
}

func outcomes(items []bulkOutcome) string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.ID+"/"+item.Participant)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func reasonOf(items []bulkOutcome, id, participant string) string {
	for _, item := range items {
		if item.ID == id && item.Participant == participant {
			return item.Reason
		}
	}
	return ""
}

func TestRollbackLostListsOnlyWhatACompleteCloneIsMissing(t *testing.T) {
	h := rollbackFixture(t)
	before := snapshot(t, h.root)
	var report rollbackReportProbe
	if code := h.runJSON(&report.bulkReport, "changeset", "rollback-lost", "--reason", "force-pushed in March"); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	assertUnchanged(t, before, snapshot(t, h.root))
	if outcomes(report.Written) != "CS-0001/payments" || report.Applied {
		t.Fatalf("written = %s", outcomes(report.Written))
	}
	reasons := map[string]string{}
	for _, key := range [][2]string{{"CS-0001", "shallow"}, {"CS-0001", "partial"}, {"CS-0001", "ghost"}, {"CS-0002", "payments-abbrev"}, {"CS-0004", "payments"}} {
		reason := reasonOf(report.Skipped, key[0], key[1])
		if reason == "" {
			t.Errorf("%v not skipped: %+v", key, report.Skipped)
		}
		for other, seen := range reasons {
			if seen == reason && !strings.HasPrefix(reason, "a save") {
				t.Errorf("%v and %s share a reason %q", key, other, reason)
			}
		}
		reasons[key[0]+"/"+key[1]] = reason
	}
	if !strings.Contains(reasons["CS-0001/shallow"], "shallow") || !strings.Contains(reasons["CS-0001/partial"], "partial") ||
		!strings.Contains(reasons["CS-0001/ghost"], "not cloned") || !strings.Contains(reasons["CS-0002/payments-abbrev"], "not a repository") {
		t.Errorf("reasons = %v", reasons)
	}
	text := h.mustRun("changeset", "rollback-lost", "--reason", "x")
	if !strings.Contains(text, "would be recorded") || !strings.Contains(text, "--apply") {
		t.Fatal(text)
	}
}

// rollbackReportProbe keeps the decode target named for what it holds.
type rollbackReportProbe struct{ bulkReport }

func TestRollbackLostApplyWritesTheReasonAndSilencesLint(t *testing.T) {
	h := rollbackFixture(t)
	if _, out := h.run("lint", "--only", "changeset/rollback-point-missing"); !strings.Contains(out, "CS-0001 · payments") {
		t.Fatalf("precondition: %s", out)
	}
	untouched := map[string]string{}
	for _, id := range []string{"CS-0002", "CS-0003", "CS-0004"} {
		untouched[id] = readFile(t, h.path(changeset.Path(id)))
	}
	var report bulkReport
	if code := h.runJSON(&report, "changeset", "rollback-lost", "--reason", "  force-pushed in March ", "--apply"); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if outcomes(report.Written) != "CS-0001/payments" {
		t.Fatalf("written = %+v", report)
	}
	set, err := changeset.Load(h.root, "CS-0001")
	if err != nil {
		t.Fatal(err)
	}
	for _, participant := range set.Repositories {
		want := ""
		if participant.Name == "payments" {
			want = "force-pushed in March"
		}
		if participant.RollbackLost != want || participant.RollbackPoint != missingPoint {
			t.Errorf("%s = %+v", participant.Name, participant)
		}
	}
	for id, data := range untouched {
		if readFile(t, h.path(changeset.Path(id))) != data {
			t.Errorf("%s changed", id)
		}
	}
	assertV082Keys(t, readFile(t, h.path(changeset.Path("CS-0001"))))
	if _, out := h.run("lint", "--only", "changeset/rollback-point-missing"); strings.Contains(out, "CS-0001 · payments") {
		t.Fatalf("still reported: %s", out)
	}
}

// assertV082Keys fails on any key a v0.8.2 reader would refuse: the command
// fills an existing field and must never add one.
func assertV082Keys(t *testing.T, data string) {
	t.Helper()
	var doc struct {
		Top   map[string]any   `yaml:",inline"`
		Repos []map[string]any `yaml:"repositories"`
	}
	if err := yaml.Unmarshal([]byte(data), &doc); err != nil {
		t.Fatal(err)
	}
	allowedTop := " id objective status opened_at closed_at non_goals contracts integration_acceptance landing_waived decisions knowledge no_record_reason approved_by notes "
	allowedRepo := " name rollback_point rollback_lost revision branch checks notes landed_on landed_at review unverifiable "
	for key := range doc.Top {
		if !strings.Contains(allowedTop, " "+key+" ") {
			t.Errorf("new top-level key %q", key)
		}
	}
	for _, repo := range doc.Repos {
		for key := range repo {
			if !strings.Contains(allowedRepo, " "+key+" ") {
				t.Errorf("new participant key %q", key)
			}
		}
	}
}

func TestRollbackLostLimitsToOneChangesetAndRefusesBadInvocations(t *testing.T) {
	h := rollbackFixture(t)
	var report bulkReport
	h.runJSON(&report, "changeset", "rollback-lost", "CS-0002", "--reason", "x")
	if len(report.Written) != 0 || outcomes(report.Skipped) != "CS-0002/payments-abbrev" {
		t.Fatalf("report = %+v", report)
	}
	for name, args := range map[string][]string{
		"blank reason": {"--reason", " "},
		"no reason":    {},
		"two ids":      {"CS-0001", "CS-0002", "--reason", "x"},
		"unknown id":   {"CS-0099", "--reason", "x"},
		"invalid id":   {"../x", "--reason", "x"},
	} {
		if code, output := h.run(append([]string{"changeset", "rollback-lost"}, args...)...); code != ExitUsage {
			t.Errorf("%s: exit %d: %s", name, code, output)
		}
	}
}

func TestRollbackLostTreatsAFailedLookupAsNoAnswer(t *testing.T) {
	h := rollbackFixture(t)
	original := objectLookup
	t.Cleanup(func() { objectLookup = original })
	objectLookup = func(context.Context, string, string) (bool, error) {
		return false, errors.New("object store unreadable")
	}
	before := readFile(t, h.path(changeset.Path("CS-0001")))
	var report bulkReport
	h.runJSON(&report, "changeset", "rollback-lost", "CS-0001", "--reason", "x", "--apply")
	if len(report.Written) != 0 || !strings.Contains(reasonOf(report.Skipped, "CS-0001", "payments"), "lookup failed") {
		t.Fatalf("report = %+v", report)
	}
	if readFile(t, h.path(changeset.Path("CS-0001"))) != before {
		t.Fatal("record changed")
	}
}

func TestRollbackLostReportsAnUnreadableRecordAndNothingToDo(t *testing.T) {
	h := adoptedFixture(t, "payments")
	if out := h.mustRun("changeset", "rollback-lost", "--reason", "x"); !strings.Contains(out, "No recorded return point is missing") {
		t.Fatal(out)
	}
	writeFile(t, h.path(changeset.Path("CS-0001")), "id: CS-0001\nsurprise: 1\n")
	var report bulkReport
	h.runJSON(&report, "changeset", "rollback-lost", "--reason", "x")
	if !strings.Contains(reasonOf(report.Skipped, "CS-0001", ""), "could not be read") {
		t.Fatalf("report = %+v", report)
	}
}

func TestGitObjectLookupSeparatesMissingFromFailure(t *testing.T) {
	h := adoptedFixture(t, "payments")
	head := strings.TrimSpace(gitOutput(t, h.path("payments"), "rev-parse", "HEAD"))
	ctx := context.Background()
	if found, err := gitObjectLookup(ctx, h.path("payments"), head); !found || err != nil {
		t.Fatalf("head: %v %v", found, err)
	}
	if found, err := gitObjectLookup(ctx, h.path("payments"), missingPoint); found || err != nil {
		t.Fatalf("missing: %v %v", found, err)
	}
	if _, err := gitObjectLookup(ctx, t.TempDir(), missingPoint); err == nil {
		t.Fatal("a directory that is not a repository answered")
	}
}
