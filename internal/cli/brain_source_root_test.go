package cli

import (
	"strings"
	"testing"

	"github.com/takealook97/vat/internal/brain"
)

// The first pass proved the resolver inside lint only. These drive creation and
// promotion through the CLI and then lint, because the defect was the two
// disagreeing: a record the brain commands accepted and lint then called unknown.
func TestBrainRecordCitingTheWorkspaceNamePassesLint(t *testing.T) {
	h := brainFixture(t, "payments")
	git(t, h.root, "add", "-A")
	git(t, h.root, "commit", "--quiet", "-m", "adopt")
	h.mustRun("brain", "new", "gap", "--title", "Root pin", "--claim", "current-state", "--owner", "acme", "--source-path", "vat.yaml")
	h.mustRun("brain", "promote", "G-0001")
	store, err := brain.Load(h.path("brain"))
	if err != nil {
		t.Fatal(err)
	}
	record := store.ByID()["G-0001"]
	if record.Status != brain.StatusActive || !strings.HasPrefix(record.SourceRef, "acme@") {
		t.Fatalf("record = %+v", record.Metadata)
	}
	output := h.mustRun("lint", "--only", "brain/source-repo-unknown")
	if strings.Contains(output, "G-0001") {
		t.Fatalf("lint disagrees with creation: %s", output)
	}
}

func TestBrainRecordCitingARepositoryNamedLikeTheWorkspaceUsesTheRepository(t *testing.T) {
	h := brainFixture(t, "acme")
	h.mustRun("brain", "new", "gap", "--title", "Repo pin", "--claim", "current-state", "--owner", "acme", "--source-path", "README.md")
	store, err := brain.Load(h.path("brain"))
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(gitOutput(t, h.path("acme"), "rev-parse", "HEAD"))
	if got := store.ByID()["G-0001"].SourceRef; got != "acme@"+head+":README.md" {
		t.Fatalf("source_ref = %q, want the repository's revision %s", got, head)
	}
	output := h.mustRun("lint", "--only", "brain/source-repo-unknown")
	if strings.Contains(output, "G-0001") {
		t.Fatalf("lint: %s", output)
	}
}
