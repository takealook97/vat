package changeset

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func goldenSet() Changeset {
	return Changeset{
		ID: "CS-0007", Objective: "Move cancellation: to v2", Status: StatusClosed,
		OpenedAt: "2026-01-02", ClosedAt: "2026-02-03", NonGoals: []string{"refunds"},
		Acceptance: "cancel then refund passes",
		Repositories: []Participant{
			{Name: ".", RollbackPoint: "0123456789abcdef0123456789abcdef01234567", Revision: "89abcdef0123456789abcdef0123456789abcdef",
				Checks: []CheckRun{{Command: "make test", Status: "pass", RanAt: "2026-02-01T10:00:00Z"}}, LandedOn: "origin/main"},
			{Name: "payments", RollbackPoint: "fedcba9876543210fedcba9876543210fedcba98", RollbackLost: "history rewritten",
				Unverifiable: "no checks", Notes: "multi\nline"},
		},
		Decisions: []string{"D-0001"}, Knowledge: []string{"D-0002"},
	}
}

// testdata/save-golden.yaml was written by Save at 1199d5e, before Save went
// through Encode. A byte of difference would make every record written by a
// released version fail the bulk commands' round trip.
func TestSaveOutputIsByteIdenticalToTheReleasedWriter(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "save-golden.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := Save(root, goldenSet()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, Path("CS-0007")))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("Save output drifted:\n%s", got)
	}
	snapshot := Read(root, "CS-0007")
	if snapshot.Err != nil || !snapshot.Canonical() {
		t.Fatalf("a saved record does not round-trip: %v", snapshot.Err)
	}
}

func TestSnapshotIsNotCanonicalAfterAHandEdit(t *testing.T) {
	root := t.TempDir()
	if err := Save(root, goldenSet()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, Path("CS-0007"))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edits := map[string]string{
		"comment":   strings.Replace(string(data), "status: closed\n", "status: closed # by hand\n", 1),
		"reordered": strings.Replace(strings.Replace(string(data), "status: closed\n", "", 1), "id: CS-0007\n", "status: closed\nid: CS-0007\n", 1),
	}
	for name, edited := range edits {
		if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
		if snapshot := Read(root, "CS-0007"); snapshot.Err != nil || snapshot.Canonical() {
			t.Errorf("%s: err=%v canonical=%v", name, snapshot.Err, snapshot.Canonical())
		}
	}
}

func TestReadAllKeepsGoingPastAnUnreadableRecord(t *testing.T) {
	root := t.TempDir()
	if err := Save(root, goldenSet()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, Path("CS-0002")), []byte("id: CS-0002\nsurprise: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, Dir, "notes.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	snapshots, err := ReadAll(root)
	if err != nil || len(snapshots) != 2 {
		t.Fatalf("%v %+v", err, snapshots)
	}
	if snapshots[0].ID != "CS-0002" || snapshots[0].Err == nil || snapshots[0].Canonical() {
		t.Fatalf("unreadable: %+v", snapshots[0])
	}
	if snapshots[1].Err != nil {
		t.Fatal(snapshots[1].Err)
	}
	if empty, err := ReadAll(t.TempDir()); err != nil || len(empty) != 0 {
		t.Fatalf("no directory: %v %v", empty, err)
	}
	for _, id := range []string{"../x", "CS-0099"} {
		if Read(root, id).Err == nil {
			t.Errorf("%s read without error", id)
		}
	}
}

func TestSaveUnchangedRefusesARecordEditedSinceItWasRead(t *testing.T) {
	root := t.TempDir()
	if err := Save(root, goldenSet()); err != nil {
		t.Fatal(err)
	}
	snapshot := Read(root, "CS-0007")
	path := filepath.Join(root, Path("CS-0007"))
	edited := append(append([]byte{}, snapshot.Bytes...), "# later\n"...)
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	changed := snapshot.Set
	changed.Notes = "x"
	if err := SaveUnchanged(root, changed, snapshot.Bytes); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(edited) {
		t.Fatal("conflict overwrote the edit")
	}
	if err := SaveUnchanged(root, changed, edited); err != nil {
		t.Fatal(err)
	}
	if err := SaveUnchanged(t.TempDir(), changed, edited); err == nil {
		t.Fatal("missing file saved")
	}
}

func TestSaveUnchangedKeepsAnEditThatLandsWhileTheReplacementIsStaged(t *testing.T) {
	// Arrange
	root := t.TempDir()
	if err := Save(root, goldenSet()); err != nil {
		t.Fatal(err)
	}
	snapshot := Read(root, "CS-0007")
	path := filepath.Join(root, Path("CS-0007"))
	edited := append(append([]byte{}, snapshot.Bytes...), "# written while vat staged its copy\n"...)
	original := afterStaging
	t.Cleanup(func() { afterStaging = original })
	afterStaging = func(string) {
		if err := os.WriteFile(path, edited, 0o644); err != nil {
			t.Error(err)
		}
	}
	changed := snapshot.Set
	changed.Notes = "x"

	// Act
	err := SaveUnchanged(root, changed, snapshot.Bytes)

	// Assert
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(edited) {
		t.Fatal("the edit that landed during staging was overwritten")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("directory holds %v; a temporary file was left", entries)
	}
}
