package cli

import (
	"errors"
	"flag"
	"fmt"
	"sort"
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
// gap a bulk command must not open. NotApplicable holds the records the command
// does not apply to; the text report counts them by reason instead of listing
// each, because a workspace carries hundreds of them.
type bulkReport struct {
	Applied       bool          `json:"applied"`
	Written       []bulkOutcome `json:"written"`
	Skipped       []bulkOutcome `json:"skipped"`
	Conflicted    []bulkOutcome `json:"conflicted"`
	Errored       []bulkOutcome `json:"errored"`
	NotApplicable []bulkOutcome `json:"not_applicable"`
}

func newBulkReport(applied bool) bulkReport {
	return bulkReport{Applied: applied, Written: []bulkOutcome{}, Skipped: []bulkOutcome{},
		Conflicted: []bulkOutcome{}, Errored: []bulkOutcome{}, NotApplicable: []bulkOutcome{}}
}

// notCanonicalPrefix is why a record a save would rewrite is left alone. Each
// command appends the way forward that does not run the same guard.
const notCanonicalPrefix = "a save would rewrite more than the one field (a hand comment, hand formatting, or reordered keys); "

const (
	notCanonicalRecordReason       = notCanonicalPrefix + "use `vat changeset record <id>` for it"
	notCanonicalRollbackLostReason = notCanonicalPrefix + "edit the record by hand and set rollback_lost on that participant"
)

// beforeGuardedSave runs just before the guarded save; a test uses it to change
// a record at the one moment no fixture can otherwise reach.
var beforeGuardedSave = func(string) {}

// saveGuarded is the one way a bulk command writes a record.
func saveGuarded(root string, updated changeset.Changeset, original []byte) error {
	beforeGuardedSave(updated.ID)
	return changeset.SaveUnchanged(root, updated, original)
}

// bulkWrite applies one record's change through the read-compare-write guard,
// filing the outcome where it belongs. A failure is the record's own: the
// caller carries on with the next one.
func bulkWrite(root string, report *bulkReport, outcome bulkOutcome, updated changeset.Changeset, original []byte) {
	err := saveGuarded(root, updated, original)
	switch {
	case err == nil:
		report.Written = append(report.Written, outcome)
	case errors.Is(err, changeset.ErrConflict):
		outcome.Reason = "changed on disk since it was read; the edit was kept"
		report.Conflicted = append(report.Conflicted, outcome)
	default:
		outcome.Reason = err.Error()
		report.Errored = append(report.Errored, outcome)
	}
}

// printBulkReport writes the report as text or JSON. writtenWord names what
// happened to a written record; without --apply the line says it would be.
// nothing is the line printed when the report is empty. unit names what the
// failure sentence counts: a record for one command, a return point for the
// other, because that is what each of them writes.
func printBulkReport(env *Env, report bulkReport, writtenWord, nothing, noun, unit string) error {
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
		for _, item := range report.Errored {
			env.Printer.Status(ui.LevelFail, bulkSubject(item), "failed: "+item.Reason)
		}
		if len(report.Written)+len(report.Skipped)+len(report.Conflicted)+len(report.Errored) == 0 {
			env.Printer.Println(nothing)
		}
		printNotApplicable(env, report.NotApplicable, noun)
		if !report.Applied && len(report.Written) > 0 {
			env.Printer.Hint("Nothing was written. Run again with --apply to write.")
		}
	}
	return bulkFailure(env, report, unit)
}

// bulkFailure is the findings error for a report that holds a conflicted or an
// errored record, or nil. The summary sentence belongs to text output: under
// --json the same facts are in the document, and the error message would be
// printed to stdout after it, so the stream would no longer be one document.
func bulkFailure(env *Env, report bulkReport, unit string) error {
	conflicted, errored := len(report.Conflicted), len(report.Errored)
	if conflicted == 0 && errored == 0 {
		return nil
	}
	if env.JSON {
		return findingsErrorf("")
	}
	switch {
	case conflicted > 0 && errored > 0:
		return findingsErrorf("%d %s changed while vat was writing and %d could not be written; run again",
			conflicted, unit, errored)
	case conflicted > 0:
		return findingsErrorf("%d %s changed while vat was writing; run again", conflicted, unit)
	}
	return findingsErrorf("%d %s could not be written", errored, unit)
}

// printNotApplicable prints one count line per reason, in a stable order.
func printNotApplicable(env *Env, items []bulkOutcome, noun string) {
	counts := map[string]int{}
	for _, item := range items {
		counts[item.Reason]++
	}
	reasons := make([]string, 0, len(counts))
	for reason := range counts {
		reasons = append(reasons, reason)
	}
	sort.Strings(reasons)
	for _, reason := range reasons {
		env.Printer.Println(fmt.Sprintf("%d %s: %s", counts[reason], noun, reason))
	}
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
		closedAt, dateErr := parseCalendarDate(record.ClosedAt)
		switch {
		case len(record.Knowledge) > 0:
			outcome.Reason = "already has knowledge"
		case strings.TrimSpace(record.NoRecordReason) != "":
			outcome.Reason = "already has a reason"
		case record.Status != changeset.StatusClosed:
			outcome.Reason = "not closed"
		case dateErr == nil && !closedAt.Before(cutoff):
			outcome.Reason = "closed on or after the date"
		}
		if outcome.Reason != "" {
			report.NotApplicable = append(report.NotApplicable, outcome)
			continue
		}
		switch {
		case dateErr != nil:
			outcome.Reason = fmt.Sprintf("closed_at %q is not a date of the form YYYY-MM-DD", record.ClosedAt)
		case !snapshot.Canonical():
			outcome.Reason = notCanonicalRecordReason
		}
		if outcome.Reason != "" {
			report.Skipped = append(report.Skipped, outcome)
			continue
		}
		if !apply {
			report.Written = append(report.Written, outcome)
			continue
		}
		bulkWrite(ws.Root, &report, outcome, changeset.WithKnowledge(record, nil, reason), snapshot.Bytes)
	}
	return printBulkReport(env, report, "settled", "No closed changeset before that date is unsettled.", "changeset(s)", "record(s)")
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
