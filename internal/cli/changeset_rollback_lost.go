package cli

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/takealook97/vat/internal/changeset"
	"github.com/takealook97/vat/internal/gitx"
	"github.com/takealook97/vat/internal/workspace"
)

// vat lists what this clone no longer holds; the person states what happened.
// The command never decides a return point is lost on weaker evidence than an
// object lookup that answered "missing" in a complete clone: a shallow or
// partial clone lacks objects that exist upstream, an abbreviated id can be
// ambiguous, and a lookup that failed for another reason has said nothing.

func changesetRollbackLostCommand() *Command {
	return &Command{
		Name:    "rollback-lost",
		Summary: "Record return points a person attests are lost, for every changeset at once",
		Usage:   `vat changeset rollback-lost [<id>] --reason "<text>" [--apply]`,
		Long: `List every recorded return point this clone no longer holds, and with
--apply write the person's reason into rollback_lost for each.

A point is listed only when its repository is cloned here, the clone is neither
shallow nor partial, the point is a full object id, and the object lookup
answers that it is missing. Anything vat cannot judge is reported as skipped
with why, never as lost. Without --apply nothing is written.`,
		Run: runChangesetRollbackLost,
	}
}

// objectIDPattern is a full SHA-1 or SHA-256 object name. An abbreviation can
// stop resolving because it became ambiguous, which says nothing about loss.
var objectIDPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// objectLookup answers whether a full object id is present in a repository.
// A variable so a test can make the lookup fail the way a broken repository
// would, which no fixture produces reliably.
var objectLookup = gitObjectLookup

// gitObjectLookup returns (false, nil) only for the one answer that means
// missing: `git cat-file -e` exiting 1 with nothing on stderr.
func gitObjectLookup(ctx context.Context, dir, oid string) (bool, error) {
	_, err := gitx.RunNoLazyFetch(ctx, dir, "cat-file", "-e", oid)
	if err == nil {
		return true, nil
	}
	var commandErr *gitx.CommandError
	var exitErr *exec.ExitError
	if errors.As(err, &commandErr) && errors.As(err, &exitErr) &&
		exitErr.ExitCode() == 1 && strings.TrimSpace(commandErr.Stderr) == "" {
		return false, nil
	}
	return false, fmt.Errorf("look up %s: %w", oid, err)
}

// incompleteClone says why a clone cannot prove an object is gone, or "".
func incompleteClone(ctx context.Context, dir string) (string, error) {
	shallow, err := gitx.Run(ctx, dir, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return "", fmt.Errorf("check for a shallow clone: %w", err)
	}
	if shallow == "true" {
		return "a shallow clone lacks history that exists upstream", nil
	}
	filters, err := configLines(ctx, dir, "--get-regexp", `^(remote\..*\.partialclonefilter|extensions\.partialclone)$`)
	if err != nil {
		return "", err
	}
	// A promisor remote makes a missing object fetchable even with no filter
	// configured. The boolean read accepts every spelling git does.
	promisors, err := configLines(ctx, dir, "--bool", "--get-regexp", `^remote\..*\.promisor$`)
	if err != nil {
		return "", err
	}
	if filters != "" || strings.Contains(promisors, " true") {
		return "a partial clone fetches objects on demand, so a missing one may exist upstream", nil
	}
	return "", nil
}

// configLines runs `git config` and returns its output; exit 1 means no match.
func configLines(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := gitx.Run(ctx, dir, append([]string{"config"}, args...)...)
	var exitErr *exec.ExitError
	if err != nil && (!errors.As(err, &exitErr) || exitErr.ExitCode() != 1) {
		return "", fmt.Errorf("check for a partial clone: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// isOwnRepository is true only when dir is the top level of a repository of its
// own. An empty .git directory passes gitx.IsRepository, and git then answers
// for the enclosing workspace, whose objects say nothing about this participant.
//
// Git is asked how far up the top level is, not where it is. Comparing two
// paths breaks on one that Git prints with a trailing space, which the trimmed
// answer no longer matches; "no way up" has no path to get wrong.
func isOwnRepository(ctx context.Context, dir string) bool {
	if !gitx.IsRepository(dir) {
		return false
	}
	up, err := gitx.Run(ctx, dir, "rev-parse", "--show-cdup")
	return err == nil && up == ""
}

// judgeReturnPoint returns "" when the point is definitively missing from a
// complete clone, and otherwise the reason it cannot be called lost. present
// is true when the point resolves, which is not a skip but no candidate.
func judgeReturnPoint(ctx context.Context, ws *workspace.Workspace, participant changeset.Participant) (reason string, present bool) {
	dir, governed := ws.ParticipantDir(participant.Name)
	if !governed {
		return "not a repository in the manifest", false
	}
	if !isOwnRepository(ctx, dir) {
		return "not cloned here, so its history cannot be read", false
	}
	if !objectIDPattern.MatchString(participant.RollbackPoint) {
		return fmt.Sprintf("return point %q is not a full object id", participant.RollbackPoint), false
	}
	incomplete, err := incompleteClone(ctx, dir)
	if err != nil {
		return "could not tell whether the clone is complete: " + err.Error(), false
	}
	if incomplete != "" {
		return incomplete, false
	}
	found, err := objectLookup(ctx, dir, participant.RollbackPoint)
	if err != nil {
		return "the object lookup failed, which is not an answer: " + err.Error(), false
	}
	return "", found
}

func runChangesetRollbackLost(ctx context.Context, env *Env, args []string) error {
	set := newFlagSet("changeset rollback-lost")
	reasonFlag := set.String("reason", "", "what happened to the return points, in your words")
	apply := set.Bool("apply", false, "write; without it the command only lists")
	if err := parseFlags(set, args); err != nil {
		return err
	}
	if set.NArg() > 1 {
		return usageErrorf("expected at most one changeset identifier")
	}
	reason := strings.TrimSpace(*reasonFlag)
	if reason == "" {
		return usageErrorf("--reason requires a non-empty statement of what happened")
	}
	ws, err := env.Workspace()
	if err != nil {
		return err
	}
	var snapshots []changeset.Snapshot
	if set.NArg() == 1 {
		snapshot := changeset.Read(ws.Root, set.Arg(0))
		if errors.Is(snapshot.Err, changeset.ErrNotFound) || errors.Is(snapshot.Err, changeset.ErrInvalidID) {
			return usageErrorf("%v", snapshot.Err)
		}
		snapshots = []changeset.Snapshot{snapshot}
	} else if snapshots, err = changeset.ReadAll(ws.Root); err != nil {
		return err
	}
	report := newBulkReport(*apply)
	for _, snapshot := range snapshots {
		if snapshot.Err != nil {
			report.Skipped = append(report.Skipped, bulkOutcome{ID: snapshot.ID, Reason: "could not be read: " + snapshot.Err.Error()})
			continue
		}
		rollbackLostRecord(ctx, ws, &report, snapshot, reason, *apply)
	}
	return printBulkReport(env, report, "recorded", "No recorded return point is missing from this clone.", "return point(s)", "return point(s)")
}

// rollbackLostRecord judges every participant of one readable record and, with apply,
// writes all of its losses in one save so the guard compares once.
func rollbackLostRecord(ctx context.Context, ws *workspace.Workspace, report *bulkReport, snapshot changeset.Snapshot, reason string, apply bool) {
	updated := snapshot.Set
	var lost []bulkOutcome
	if len(snapshot.Set.Repositories) == 0 {
		report.NotApplicable = append(report.NotApplicable, bulkOutcome{ID: snapshot.ID, Reason: "no return point recorded"})
	}
	for _, participant := range snapshot.Set.Repositories {
		outcome := bulkOutcome{ID: snapshot.ID, Participant: participant.Name}
		if participant.RollbackPoint == "" || participant.RollbackLost != "" {
			outcome.Reason = "no return point recorded"
			if participant.RollbackPoint != "" {
				outcome.Reason = "already recorded"
			}
			report.NotApplicable = append(report.NotApplicable, outcome)
			continue
		}
		skip, present := judgeReturnPoint(ctx, ws, participant)
		switch {
		case present:
			outcome.Reason = "nothing lost"
			report.NotApplicable = append(report.NotApplicable, outcome)
		case skip != "":
			outcome.Reason = skip
			report.Skipped = append(report.Skipped, outcome)
		case !present:
			lost = append(lost, outcome)
			participant.RollbackLost = reason
			updated = changeset.WithParticipant(updated, participant)
		}
	}
	// A duplicated name is named whether or not anything here is lost: the
	// person editing the record needs to know it cannot be settled by name.
	if name := duplicateName(snapshot.Set.Repositories); name != "" {
		if len(lost) == 0 {
			lost = []bulkOutcome{{ID: snapshot.ID, Participant: name}}
		}
		for _, outcome := range lost {
			outcome.Reason = duplicateNameReason
			report.Skipped = append(report.Skipped, outcome)
		}
		return
	}
	if len(lost) == 0 {
		return
	}
	if !snapshot.Canonical() {
		for _, outcome := range lost {
			outcome.Reason = notCanonicalRollbackLostReason
			report.Skipped = append(report.Skipped, outcome)
		}
		return
	}
	if !apply {
		report.Written = append(report.Written, lost...)
		return
	}
	err := saveGuarded(ws.Root, updated, snapshot.Bytes)
	for _, outcome := range lost {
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
}

// duplicateNameReason is why a record with two participants of one name is not
// written: the update helper addresses a participant by name, so a write could
// land on the entry that was not judged.
const duplicateNameReason = "two participants share a name, so the write could land on the wrong one; edit the record by hand"

// duplicateName returns the first name two participants share, or "".
func duplicateName(participants []changeset.Participant) string {
	seen := make(map[string]bool, len(participants))
	for _, participant := range participants {
		if seen[participant.Name] {
			return participant.Name
		}
		seen[participant.Name] = true
	}
	return ""
}
