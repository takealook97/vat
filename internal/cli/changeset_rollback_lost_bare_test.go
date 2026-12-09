package cli

import (
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/changeset"
)

// A bare repository has no working tree, so git answers no top level for it
// and an empty --show-cdup says nothing about whose objects these are.
func TestRollbackLostSkipsAParticipantWhoseRepositoryIsBare(t *testing.T) {
	cases := map[string]func(t *testing.T, h *workspaceFixture){
		"by layout": func(t *testing.T, h *workspaceFixture) {
			h.mustRun("repo", "add", "bare", "--origin", "https://example.invalid/bare", "--no-clone")
			git(t, h.root, "init", "--quiet", "--bare", h.path("bare", ".git"))
		},
		"by core.bare": func(t *testing.T, h *workspaceFixture) {
			origin := "file://" + h.upstream("payments")
			h.mustRun("repo", "add", "bare", "--origin", origin, "--no-clone")
			git(t, h.root, "clone", "--quiet", origin, "bare")
			git(t, h.path("bare"), "config", "core.bare", "true")
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := adoptedFixture(t, "payments")
			arrange(t, h)
			saveRecord(t, h, "CS-0001", changeset.Participant{Name: "bare", RollbackPoint: missingPoint})
			path := h.path(changeset.Path("CS-0001"))
			before := readFile(t, path)

			// Act
			var report bulkReport
			code := h.runJSON(&report, "changeset", "rollback-lost", "--reason", "attested", "--apply")

			// Assert
			if code != ExitOK || len(report.Written) != 0 ||
				!strings.Contains(reasonOf(report.Skipped, "CS-0001", "bare"), "not cloned") {
				t.Fatalf("exit %d, report = %+v", code, report)
			}
			if readFile(t, path) != before {
				t.Fatal("the record was rewritten")
			}
		})
	}
}

func TestRollbackLostSkipsARecordWithTwoUnnamedParticipants(t *testing.T) {
	// Arrange
	h := adoptedFixture(t, "payments")
	saveRecord(t, h, "CS-0001",
		changeset.Participant{}, changeset.Participant{},
		changeset.Participant{Name: "payments", RollbackPoint: missingPoint})
	path := h.path(changeset.Path("CS-0001"))
	before := readFile(t, path)

	// Act
	var report bulkReport
	code := h.runJSON(&report, "changeset", "rollback-lost", "--reason", "attested", "--apply")

	// Assert
	if code != ExitOK || len(report.Written) != 0 {
		t.Fatalf("exit %d, report = %+v", code, report)
	}
	named := false
	for _, outcome := range report.Skipped {
		named = named || (outcome.ID == "CS-0001" && strings.Contains(outcome.Reason, "share a name"))
	}
	if !named {
		t.Fatalf("the record is not named: %+v", report)
	}
	if readFile(t, path) != before {
		t.Fatal("the record was rewritten")
	}
}
