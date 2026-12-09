package changeset

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/takealook97/vat/internal/fsx"
)

// The commands that settle many records at once write a whole record to change
// one field. A whole-record save drops a hand-written comment and reorders
// hand-reordered keys, and a person who edited the record has no reason to
// expect a bulk command to rewrite their edit. So a record is written only when
// the save would reproduce it byte for byte apart from that one field, and only
// when nobody changed it between the read and the write.

// ErrConflict is returned when a record changed on disk after it was read.
var ErrConflict = errors.New("changed on disk since it was read")

// Snapshot is one record as it was read, with the bytes it was read from.
type Snapshot struct {
	// ID is the identifier the file name gives, which is all that is known of
	// a record that did not load.
	ID string
	// Set is the decoded record; meaningful only when Err is nil.
	Set Changeset
	// Bytes is what was on disk when it was read.
	Bytes []byte
	// Err says why the record could not be loaded.
	Err error
}

// Canonical reports whether Save would write the record back exactly as it is
// on disk. A record with a hand comment, hand formatting or reordered keys is
// not, and a bulk save of it would rewrite more than the field it means to set.
func (s Snapshot) Canonical() bool {
	if s.Err != nil {
		return false
	}
	encoded, err := Encode(s.Set)
	return err == nil && bytes.Equal(encoded, s.Bytes)
}

// ReadAll reads every record in the workspace, oldest identifier first.
//
// Unlike LoadAll it does not stop at the first record that fails to load: a
// bulk command reports that record as skipped and settles the others, because
// one unreadable file is no reason to leave the rest of a workspace unsettled.
func ReadAll(root string) ([]Snapshot, error) {
	entries, err := os.ReadDir(filepath.Join(root, Dir))
	if os.IsNotExist(err) {
		return []Snapshot{}, nil
	}
	if err != nil {
		return nil, err
	}
	snapshots := make([]Snapshot, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		snapshots = append(snapshots, read(root, strings.TrimSuffix(entry.Name(), ".yaml")))
	}
	sort.SliceStable(snapshots, func(i, j int) bool {
		return numeric(snapshots[i].ID) < numeric(snapshots[j].ID)
	})
	return snapshots, nil
}

// Read reads one record and the bytes it was read from.
func Read(root, id string) Snapshot {
	return read(root, id)
}

func read(root, id string) Snapshot {
	if !ValidID(id) {
		return Snapshot{ID: id, Err: fmt.Errorf("%w: %s is not of the form CS-0001", ErrInvalidID, id)}
	}
	data, err := os.ReadFile(filepath.Join(root, Path(id)))
	if os.IsNotExist(err) {
		return Snapshot{ID: id, Err: fmt.Errorf("%w: %s", ErrNotFound, id)}
	}
	if err != nil {
		return Snapshot{ID: id, Err: fmt.Errorf("read changeset %s: %w", id, err)}
	}
	set, err := decode(id, data)
	return Snapshot{ID: id, Set: set, Bytes: data, Err: err}
}

// SaveUnchanged writes set only when the record on disk still holds the bytes
// it was read from, and returns ErrConflict otherwise, leaving the edit that
// arrived in between in place. A record that vanished or cannot be read now is
// a record that changed since it was read, so it is a conflict too.
//
// The replacement is encoded and staged first and the comparison runs right
// before the rename, so the only edit that can still be lost is one that lands
// between that comparison and the rename.
func SaveUnchanged(root string, set Changeset, original []byte) error {
	if set.ID == "" {
		return fmt.Errorf("a changeset needs an id")
	}
	if !ValidID(set.ID) {
		return fmt.Errorf("%w: %s is not of the form CS-0001", ErrInvalidID, set.ID)
	}
	encoded, err := Encode(set)
	if err != nil {
		return err
	}
	path := filepath.Join(root, Path(set.ID))
	return fsx.WriteFileAtomicChecked(path, encoded, fsx.DefaultFileMode, func() error {
		afterStaging(set.ID)
		current, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("%s: %w (%w)", set.ID, ErrConflict, err)
		}
		if !bytes.Equal(current, original) {
			return fmt.Errorf("%s: %w", set.ID, ErrConflict)
		}
		return nil
	})
}

// afterStaging runs once the replacement is staged and before the comparison;
// a test uses it to land an edit in the one place no fixture can reach.
var afterStaging = func(string) {}
