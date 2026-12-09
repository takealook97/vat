package cli

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/takealook97/vat/internal/changeset"
	"github.com/takealook97/vat/internal/ui"
)

// bulkOutcome is one record's line in a bulk command's report.
type bulkOutcome struct {
	ID          string `json:"id"`
	Participant string `json:"participant,omitempty"`
	Objective   string `json:"objective,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// bulkReport is what a bulk changeset command did, or would do without --apply.
//
// Every record the command considered is in exactly one list. A record left out
// of the report would read as one the command never saw, which is the silent
// gap a bulk command must not open.
type bulkReport struct {
	Applied    bool          `json:"applied"`
	Written    []bulkOutcome `json:"written"`
	Skipped    []bulkOutcome `json:"skipped"`
	Conflicted []bulkOutcome `json:"conflicted"`
}

func newBulkReport(applied bool) bulkReport {
	return bulkReport{Applied: applied, Written: []bulkOutcome{}, Skipped: []bulkOutcome{}, Conflicted: []bulkOutcome{}}
}

// notCanonicalReason is why a record a save would rewrite is left alone.
const notCanonicalReason = "a save would rewrite more than the one field (a hand comment, hand formatting, or reordered keys); use the single-id form"

// bulkWrite applies one record's change through the read-compare-write guard,
// filing the outcome where it belongs.
func bulkWrite(root string, report *bulkReport, outcome bulkOutcome, updated changeset.Changeset, original []byte) error {
	err := changeset.SaveUnchanged(root, updated, original)
	switch {
	case err == nil:
		report.Written = append(report.Written, outcome)
	case errors.Is(err, changeset.ErrConflict):
		outcome.Reason = "changed on disk since it was read; the edit was kept"
		report.Conflicted = append(report.Conflicted, outcome)
	default:
		return err
	}
	return nil
}

// printBulkReport writes the report as text or JSON. writtenWord names what
// happened to a written record; without --apply the line says it would be.
// nothing is the line printed when the report is empty.
func printBulkReport(env *Env, report bulkReport, writtenWord, nothing string) error {
	if env.JSON {
		if err := emitJSON(env, report); err != nil {
			return err
		}
	} else {
		word := writtenWord
		if !report.Applied {
			word = "would be " + writtenWord
		}
		for _, item := range report.Written {
			env.Printer.Status(ui.LevelOK, bulkSubject(item), word+bulkDetail(item.Objective))
		}
		for _, item := range report.Skipped {
			env.Printer.Status(ui.LevelSkip, bulkSubject(item), "skipped: "+item.Reason)
		}
		for _, item := range report.Conflicted {
			env.Printer.Status(ui.LevelFail, bulkSubject(item), "conflicted: "+item.Reason)
		}
		if len(report.Written)+len(report.Skipped)+len(report.Conflicted) == 0 {
			env.Printer.Println(nothing)
		}
		if !report.Applied && len(report.Written) > 0 {
			env.Printer.Hint("Nothing was written. Run again with --apply to write.")
		}
	}
	if len(report.Conflicted) > 0 {
		return findingsErrorf("%d record(s) changed while vat was writing; run again", len(report.Conflicted))
	}
	return nil
}

func bulkSubject(item bulkOutcome) string {
	if item.Participant == "" {
		return item.ID
	}
	return item.ID + " · " + item.Participant
}

func bulkDetail(objective string) string {
	if objective == "" {
		return ""
	}
	return ": " + objective
}

func runChangesetRecordBulk(env *Env, set *flag.FlagSet, knowledge *changesetKnowledge, closedBefore string, apply bool) error {
	if set.NArg() != 0 {
		return usageErrorf("--closed-before settles every matching changeset and takes no identifier")
	}
	if err := knowledge.validate(set, false); err != nil {
		return err
	}
	if knowledge.hasKnowledge {
		return usageErrorf("--closed-before records only --no-record; knowledge links are specific to one changeset")
	}
	if !knowledge.hasReason {
		return usageErrorf("--closed-before requires --no-record \"<reason>\"")
	}
	cutoff, err := parseCalendarDate(closedBefore)
	if err != nil {
		return usageErrorf("--closed-before %q is not a date of the form YYYY-MM-DD", closedBefore)
	}
	ws, err := env.Workspace()
	if err != nil {
		return err
	}
	snapshots, err := changeset.ReadAll(ws.Root)
	if err != nil {
		return err
	}
	reason := strings.TrimSpace(*knowledge.reason)
	report := newBulkReport(apply)
	for _, snapshot := range snapshots {
		outcome := bulkOutcome{ID: snapshot.ID}
		if snapshot.Err != nil {
			outcome.Reason = "could not be read: " + snapshot.Err.Error()
			report.Skipped = append(report.Skipped, outcome)
			continue
		}
		record := snapshot.Set
		outcome.Objective = record.Objective
		if len(record.Knowledge) > 0 || strings.TrimSpace(record.NoRecordReason) != "" {
			continue
		}
		closedAt, dateErr := parseCalendarDate(record.ClosedAt)
		if dateErr == nil && !closedAt.Before(cutoff) {
			continue
		}
		switch {
		case record.Status != changeset.StatusClosed:
			outcome.Reason = fmt.Sprintf("status is %s, not closed", record.Status)
		case dateErr != nil:
			outcome.Reason = fmt.Sprintf("closed_at %q is not a date of the form YYYY-MM-DD", record.ClosedAt)
		case !snapshot.Canonical():
			outcome.Reason = notCanonicalReason
		}
		if outcome.Reason != "" {
			report.Skipped = append(report.Skipped, outcome)
			continue
		}
		if !apply {
			report.Written = append(report.Written, outcome)
			continue
		}
		updated := changeset.WithKnowledge(record, nil, reason)
		if err := bulkWrite(ws.Root, &report, outcome, updated, snapshot.Bytes); err != nil {
			return err
		}
	}
	return printBulkReport(env, report, "settled", "No closed changeset before that date is unsettled.")
}

// parseCalendarDate reads a date strictly: time.Parse already refuses a day
// that does not exist, and the explicit length refuses a date with trailing
// text a lenient reader would ignore.
func parseCalendarDate(value string) (time.Time, error) {
	const layout = "2006-01-02"
	if len(value) != len(layout) {
		return time.Time{}, fmt.Errorf("%q is not YYYY-MM-DD", value)
	}
	parsed, err := time.Parse(layout, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse date: %w", err)
	}
	return parsed, nil
}
