// Package changeset records the completion evidence for a change that spans
// several repositories.
//
// Choosing many repositories over one costs you the atomic commit. The usual
// answer is to hope: each repository is committed separately, the combination
// is verified once by hand, and six weeks later nobody can say which revisions
// were ever tested together or what to roll back. A changeset is the record
// that pays that cost back — the revision bundle, the check that passed on each
// one, and the point each repository can return to.
package changeset

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/takealook97/vat/internal/fsx"
)

// Status is where a changeset sits in its lifecycle.
type Status string

const (
	// StatusOpen means repositories are mid-change and nothing is proven.
	StatusOpen Status = "open"
	// StatusVerified means every repository's canonical checks passed at a
	// recorded revision.
	StatusVerified Status = "verified"
	// StatusClosed means the change was accepted and released.
	StatusClosed Status = "closed"
	// StatusRolledBack means the change was reverted using the recorded
	// rollback points.
	StatusRolledBack Status = "rolled_back"
	// StatusAbandoned means the work stopped without shipping.
	StatusAbandoned Status = "abandoned"
)

// Open reports whether the changeset still represents unfinished work.
func (s Status) Open() bool { return s == StatusOpen || s == StatusVerified }

// CheckRun is one canonical check, its outcome, and when it ran.
type CheckRun struct {
	Command  string `yaml:"command" json:"command"`
	Status   string `yaml:"status" json:"status"`
	RanAt    string `yaml:"ran_at,omitempty" json:"ran_at,omitempty"`
	Revision string `yaml:"revision,omitempty" json:"revision,omitempty"`
	Detail   string `yaml:"detail,omitempty" json:"detail,omitempty"`
	// Output is the tail of what a failing check printed.
	//
	// Detail is its first line, which for most runners is a progress bar. A
	// record that can prove a check failed but cannot say which test, which
	// assertion, or which file has kept the half of the evidence nobody needs:
	// the failure was already visible in the exit code. Recorded only for a
	// failure, bounded, and marked when it was cut.
	Output string `yaml:"output,omitempty" json:"output,omitempty"`
}

// Passed reports whether the check succeeded.
func (c CheckRun) Passed() bool { return c.Status == "pass" }

// WorkspaceParticipant is the name the workspace root answers to.
//
// The control plane is a repository too: it holds the manifest, the roles, the
// skills, and the generated contracts every governed repository reads. A
// contract change that spans it and two products used to be recordable only in
// part, and the revision nothing could roll back to was the one describing what
// the others were verified against. It cannot collide with a repository name,
// because a name beginning with "." is refused by the manifest.
const WorkspaceParticipant = "."

// Participant is one repository's part in the change.
type Participant struct {
	// Name is a repository in the manifest, or WorkspaceParticipant for the
	// workspace root itself.
	Name string `yaml:"name" json:"name"`
	// RollbackPoint is the revision before the change began. Recorded at
	// enrolment, because after the change lands it can no longer be observed.
	RollbackPoint string `yaml:"rollback_point,omitempty" json:"rollback_point,omitempty"`
	// RollbackLost says why RollbackPoint no longer resolves, when it does not.
	//
	// A rewritten history is sometimes deliberate, and then the loss is a fact
	// the workspace can only acknowledge. Without a place to say so the lint
	// finding stayed red for good, and a finding that is always red teaches
	// everybody to read past the next one. RollbackPoint is kept beside it: it
	// is the evidence of what was lost.
	RollbackLost string `yaml:"rollback_lost,omitempty" json:"rollback_lost,omitempty"`
	// Revision is the revision the checks were verified against.
	Revision string     `yaml:"revision,omitempty" json:"revision,omitempty"`
	Branch   string     `yaml:"branch,omitempty" json:"branch,omitempty"`
	Checks   []CheckRun `yaml:"checks,omitempty" json:"checks,omitempty"`
	Notes    string     `yaml:"notes,omitempty" json:"notes,omitempty"`
	// LandedOn is the ref the verified revision was found to be an ancestor of,
	// and LandedAt is when that was observed. Verifying a revision proves the
	// checks passed on it; it says nothing about whether that revision ever
	// reached the branch the repository ships from. Recording the two
	// separately is what stops "we tested it" from being read as "we shipped
	// it" six weeks later.
	LandedOn string `yaml:"landed_on,omitempty" json:"landed_on,omitempty"`
	LandedAt string `yaml:"landed_at,omitempty" json:"landed_at,omitempty"`
	// Review is the forge's own record — a pull request, a merge request, a
	// change. It is evidence, never the gate: every forge names it differently
	// and vat refuses to depend on any of them.
	Review string `yaml:"review,omitempty" json:"review,omitempty"`
	// Unverifiable says why no check ran, when none did.
	//
	// An empty check list means two different things — nobody has verified this
	// yet, and there is nothing here that can be verified — and the record said
	// neither. A repository that declares no canonical checks is a decision a
	// workspace may take deliberately; the completion record has to show that it
	// did, rather than leaving a gap that reads as work in progress.
	Unverifiable string `yaml:"unverifiable,omitempty" json:"unverifiable,omitempty"`
}

// LossRecorded reports whether the record explains why its way back is gone.
// Whitespace is not an explanation, and counting it would let the field silence
// a finding without saying anything.
func (p Participant) LossRecorded() bool {
	return strings.TrimSpace(p.RollbackLost) != ""
}

// OutputLimit is how many bytes of a failing check's output a record keeps.
//
// Large enough for a traceback and the assertion above it; small enough that a
// changeset stays a record rather than a log. A run that printed more is cut
// from the front, because the end of a failing command is where it says why.
const OutputLimit = 4000

// TruncationNotice is written above output that was cut, so a reader never
// mistakes a fragment for the whole.
const TruncationNotice = "[earlier output omitted]"

// Tail returns the last OutputLimit bytes of text, marked when anything was
// dropped. It cuts on a line boundary so the first kept line is a whole one.
func Tail(text string) string {
	trimmed := strings.TrimRight(text, "\n")
	if trimmed == "" {
		return ""
	}
	if len(trimmed) <= OutputLimit {
		return trimmed
	}
	cut := trimmed[len(trimmed)-OutputLimit:]
	if newline := strings.IndexByte(cut, '\n'); newline >= 0 {
		cut = cut[newline+1:]
	}
	return TruncationNotice + "\n" + cut
}

// Landed reports whether the verified revision was observed on the branch this
// repository ships from.
func (p Participant) Landed() bool { return p.LandedOn != "" }

// Verified reports whether every recorded check for this repository passed and
// the revision they ran against is known.
func (p Participant) Verified() bool {
	if p.Revision == "" || len(p.Checks) == 0 {
		return false
	}
	for _, check := range p.Checks {
		if !check.Passed() {
			return false
		}
	}
	return true
}

// Changeset is the whole record.
type Changeset struct {
	ID        string   `yaml:"id" json:"id"`
	Objective string   `yaml:"objective" json:"objective"`
	Status    Status   `yaml:"status" json:"status"`
	OpenedAt  string   `yaml:"opened_at" json:"opened_at"`
	ClosedAt  string   `yaml:"closed_at,omitempty" json:"closed_at,omitempty"`
	NonGoals  []string `yaml:"non_goals,omitempty" json:"non_goals,omitempty"`
	Contracts []string `yaml:"contracts,omitempty" json:"contracts,omitempty"`
	// Acceptance is the one end-to-end outcome that proves the pieces work
	// together. Per-repository checks passing is not the same thing.
	Acceptance   string        `yaml:"integration_acceptance,omitempty" json:"integration_acceptance,omitempty"`
	Repositories []Participant `yaml:"repositories" json:"repositories"`
	// LandingWaived records that closing went ahead without landing evidence.
	//
	// The rule that reports the gap keys on this rather than on absent
	// landed_on, because absence means two different things: a gate somebody
	// waived, and a changeset closed by a vat that did not yet record landing
	// at all. Keying on absence reported every historical changeset in every
	// workspace, forever, with nothing anyone could do about it.
	LandingWaived bool `yaml:"landing_waived,omitempty" json:"landing_waived,omitempty"`
	// Decisions links the reasoning that authorised the work, independently
	// of what completing it taught the workspace.
	Decisions []string `yaml:"decisions,omitempty" json:"decisions,omitempty"`
	// Knowledge links the records the work produced, so an authorising
	// decision cannot stand in for the update half of the work.
	Knowledge []string `yaml:"knowledge,omitempty" json:"knowledge,omitempty"`
	// NoRecordReason distinguishes a deliberate absence of knowledge from
	// forgetting the update half of the work.
	NoRecordReason string `yaml:"no_record_reason,omitempty" json:"no_record_reason,omitempty"`
	ApprovedBy     string `yaml:"approved_by,omitempty" json:"approved_by,omitempty"`
	Notes          string `yaml:"notes,omitempty" json:"notes,omitempty"`
}

// Dir is the workspace directory holding changesets.
const Dir = "changesets"

// SchemaURL is where the published JSON Schema for this record version lives.
// It is written into every record vat saves. The schema version is in the
// filename, so this URL does not move when a version 2 is published beside it.
const SchemaURL = "https://raw.githubusercontent.com/takealook97/vat/main/schemas/vat-changeset-v1.schema.json"

var idPattern = regexp.MustCompile(`^CS-(\d+)$`)

// ErrNotFound is returned when no changeset exists for an identifier.
var ErrNotFound = errors.New("no such changeset")

// ErrInvalidID is returned for an identifier that is not of the form CS-0001.
var ErrInvalidID = errors.New("invalid changeset id")

// ValidID reports whether an identifier is safe to build a path from.
//
// The identifier is pasted into a filename and the file is then written whole.
// An unchecked "../../../x" escapes the workspace entirely — through `Load`
// from a command-line argument, and through `Save` from the `id:` field of a
// changeset somebody committed. Writing outside the root is the boundary the
// whole tool rests on, and the defect that retracted three releases.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// Path returns the file a changeset lives in, relative to the workspace root.
// It is meaningful only for an identifier ValidID accepts; callers reach it
// through Load and Save, which check first.
func Path(id string) string { return filepath.Join(Dir, id+".yaml") }

// Load reads one changeset from the workspace root.
func Load(root, id string) (Changeset, error) {
	if !ValidID(id) {
		return Changeset{}, fmt.Errorf("%w: %s is not of the form CS-0001", ErrInvalidID, id)
	}
	path := filepath.Join(root, Path(id))
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		// The absolute path is dropped: the identifier is what the user typed
		// and the only part they can act on.
		return Changeset{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if err != nil {
		return Changeset{}, fmt.Errorf("read changeset %s: %w", id, err)
	}
	return decode(id, data)
}

func decode(id string, data []byte) (Changeset, error) {
	var parsed Changeset
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&parsed); err != nil {
		return Changeset{}, fmt.Errorf("parse %s: %w", Path(id), err)
	}
	// The identifier decides where the next Save writes. A file whose id
	// disagrees with its own name would be read as one changeset and written
	// back as another, silently overwriting it.
	if parsed.ID != id {
		return Changeset{}, fmt.Errorf("%w: %s declares id %q", ErrInvalidID, Path(id), parsed.ID)
	}
	return parsed, nil
}

// LoadAll reads every changeset in the workspace, newest identifier first.
func LoadAll(root string) ([]Changeset, error) {
	dir := filepath.Join(root, Dir)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []Changeset{}, nil
	}
	if err != nil {
		return nil, err
	}
	sets := []Changeset{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".yaml")
		set, err := Load(root, id)
		if err != nil {
			return nil, err
		}
		sets = append(sets, set)
	}
	sort.SliceStable(sets, func(i, j int) bool {
		return numeric(sets[i].ID) > numeric(sets[j].ID)
	})
	return sets, nil
}

func numeric(id string) int {
	match := idPattern.FindStringSubmatch(id)
	if match == nil {
		return 0
	}
	value, err := strconv.Atoi(match[1])
	if err != nil {
		return 0
	}
	return value
}

// NextID returns the next unused changeset identifier.
func NextID(root string) (string, error) {
	sets, err := LoadAll(root)
	if err != nil {
		return "", err
	}
	highest := 0
	for _, set := range sets {
		if value := numeric(set.ID); value > highest {
			highest = value
		}
	}
	return fmt.Sprintf("CS-%04d", highest+1), nil
}

// Save writes a changeset atomically.
func Save(root string, set Changeset) error {
	if set.ID == "" {
		return fmt.Errorf("a changeset needs an id")
	}
	// The identifier decides where this is written, and it arrives from the
	// `id:` field of a file on disk. A changeset committed with a traversing id
	// would otherwise place its next save outside the workspace.
	if !ValidID(set.ID) {
		return fmt.Errorf("%w: %s is not of the form CS-0001", ErrInvalidID, set.ID)
	}
	encoded, err := Encode(set)
	if err != nil {
		return err
	}
	path := filepath.Join(root, Path(set.ID))
	return fsx.WriteFileAtomic(path, encoded, fsx.DefaultFileMode)
}

// header opens every record vat writes.
//
// A modeline first, so the record carries the means of validating itself to
// any tool that reads YAML — the format is published for readers that are not
// vat, and a reader that is not a person needs more than prose.
const header = "# yaml-language-server: $schema=" + SchemaURL + "\n" +
	"# vat changeset — the revision bundle, the evidence, and the way back.\n" +
	"# Written by `vat changeset`. Safe to edit by hand; `vat lint` checks it.\n"

// Encode returns the exact bytes Save writes for a changeset.
//
// It is exported so a command that rewrites many records can ask, before it
// writes, whether a save would change anything beyond the field it means to
// set. The guard and the writer share this one function so they cannot drift.
func Encode(set Changeset) ([]byte, error) {
	encoded, err := yaml.Marshal(set)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", set.ID, err)
	}
	return append([]byte(header), encoded...), nil
}

// New builds an empty changeset.
func New(id, objective string, now time.Time) Changeset {
	return Changeset{
		ID:        id,
		Objective: objective,
		Status:    StatusOpen,
		OpenedAt:  now.Format(openedLayout),
	}
}

// WithParticipant returns a copy of the changeset with a repository added or
// replaced. The receiver is never mutated.
func WithParticipant(set Changeset, participant Participant) Changeset {
	repos := make([]Participant, len(set.Repositories), len(set.Repositories)+1)
	copy(repos, set.Repositories)
	for i := range repos {
		if repos[i].Name == participant.Name {
			repos[i] = participant
			out := set
			out.Repositories = repos
			return out
		}
	}
	repos = append(repos, participant)
	out := set
	out.Repositories = repos
	return out
}

// Participant returns the named repository's record.
func (c Changeset) Participant(name string) (Participant, bool) {
	for _, participant := range c.Repositories {
		if participant.Name == name {
			return participant, true
		}
	}
	return Participant{}, false
}

// FullyVerified reports whether every participating repository has passing
// checks recorded against a known revision.
func (c Changeset) FullyVerified() bool {
	if len(c.Repositories) == 0 {
		return false
	}
	for _, participant := range c.Repositories {
		if !participant.Verified() {
			return false
		}
	}
	return true
}

// FullyLanded reports whether every participating repository's verified
// revision was observed on the branch it ships from.
//
// Verification and landing are deliberately separate questions. Checks passing
// on a revision proves the combination works; it says nothing about whether
// that revision ever reached anyone else's default branch. A changeset closed
// on the first without the second is a claim that outran its evidence.
func (c Changeset) FullyLanded() bool {
	if len(c.Repositories) == 0 {
		return false
	}
	for _, participant := range c.Repositories {
		if !participant.Landed() {
			return false
		}
	}
	return true
}

// AgeDays returns how long the changeset has been open.
func (c Changeset) AgeDays(now time.Time) int {
	opened, err := time.Parse(openedLayout, c.OpenedAt)
	if err != nil {
		return 0
	}
	return int(now.Sub(opened).Hours() / 24)
}

// RollbackPlan returns the ordered instructions to undo the change, or an error
// naming the repositories whose rollback point was never recorded. A repository
// whose record explains that its way back is lost gets a line saying so in
// place of a reset, and the plan for the others stands.
//
// The plan is generated rather than written down because it is only correct if
// it matches what was actually verified, and a hand-written one drifts the
// moment a repository is added.
func (c Changeset) RollbackPlan() ([]string, error) {
	var missing []string
	var steps []string
	// Undo in reverse enrolment order: consumers first, then the contract they
	// depend on, so no window exists where a consumer expects an interface that
	// is already gone.
	for i := len(c.Repositories) - 1; i >= 0; i-- {
		participant := c.Repositories[i]
		// A reset to a point the record says no longer resolves would fail, or
		// land somewhere other than where the change started. The line stays a
		// comment so pasting the whole plan into a shell cannot act on it.
		if participant.LossRecorded() {
			steps = append(steps, fmt.Sprintf("# %s: the way back is lost, no reset is planned: %s",
				participant.Name, oneLine(participant.RollbackLost)))
			continue
		}
		if participant.RollbackPoint == "" {
			missing = append(missing, participant.Name)
			continue
		}
		steps = append(steps, fmt.Sprintf("git -C %s reset --hard %s   # was %s",
			participant.Name, participant.RollbackPoint, shortOr(participant.Revision, "unverified")))
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("no rollback point recorded for: %s", strings.Join(missing, ", "))
	}
	return steps, nil
}

func shortOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	if len(value) > 12 {
		return value[:12]
	}
	return value
}

// openedLayout is the one shape opened_at is written and read in. Named so the
// writer and the reader cannot drift apart, which is how a date became
// unreadable and an age became a silent zero.
const openedLayout = "2006-01-02"

// Validate reports structural problems in a changeset.
func Validate(set Changeset, requireRollbackPoint bool) []string {
	var problems []string
	if !idPattern.MatchString(set.ID) {
		problems = append(problems, fmt.Sprintf("id %q is not of the form CS-0001", set.ID))
	}
	if strings.TrimSpace(set.Objective) == "" {
		problems = append(problems, "objective is empty")
	}
	// AgeDays cannot answer for a date it could not read, so it returns zero —
	// and zero reads as a fact. One malformed line made a changeset permanently
	// new and invisible to changeset/open-too-long, which is the rule that
	// finds cross-repo work somebody abandoned.
	if _, err := time.Parse(openedLayout, strings.TrimSpace(set.OpenedAt)); err != nil {
		problems = append(problems, fmt.Sprintf(
			"opened_at %q is not a date this format reads; write it as YYYY-MM-DD", set.OpenedAt))
	}
	switch set.Status {
	case StatusOpen, StatusVerified, StatusClosed, StatusRolledBack, StatusAbandoned:
	default:
		problems = append(problems, fmt.Sprintf("unknown status %q", set.Status))
	}
	if len(set.Repositories) == 0 {
		problems = append(problems, "no repositories enrolled; a changeset with one repository is just a commit")
	}
	seen := map[string]bool{}
	for _, participant := range set.Repositories {
		if participant.Name == "" {
			problems = append(problems, "a participating repository has no name")
			continue
		}
		if seen[participant.Name] {
			problems = append(problems, fmt.Sprintf("%s is enrolled twice", participant.Name))
		}
		seen[participant.Name] = true
		// A recorded loss is the explanation for a missing point, and the plan
		// already accepts it; validation that disagreed would leave lint and
		// show red over a record the tool itself treats as complete.
		if requireRollbackPoint && participant.RollbackPoint == "" && !participant.LossRecorded() {
			problems = append(problems,
				fmt.Sprintf("%s has no rollback_point; it cannot be undone", participant.Name))
		}
	}
	if set.Status == StatusClosed {
		if set.Acceptance == "" {
			problems = append(problems,
				"closed without integration_acceptance; per-repository checks do not prove the pieces work together")
		}
		if !set.FullyVerified() {
			problems = append(problems, "closed while some repository has no passing checks at a recorded revision")
		}
	}
	return problems
}

// WithKnowledge returns a copy with de-duplicated knowledge links appended or
// a reason for producing none recorded. Completion evidence is preserved.
func WithKnowledge(set Changeset, knowledge []string, reason string) Changeset {
	out := set
	if len(knowledge) > 0 {
		out.NoRecordReason = ""
		out.Knowledge = make([]string, 0, len(set.Knowledge)+len(knowledge))
		seen := map[string]bool{}
		for _, ids := range [][]string{set.Knowledge, knowledge} {
			for _, id := range ids {
				if !seen[id] {
					out.Knowledge = append(out.Knowledge, id)
					seen[id] = true
				}
			}
		}
	}
	if reason != "" && len(out.Knowledge) == 0 {
		out.NoRecordReason = reason
	}
	return out
}

// oneLine folds a free-text reason onto a single line. The reason is printed
// after a comment marker, and a comment ends at the first line break, so any
// newline, carriage return, or other control character left in it would start
// a line a shell would run when the plan is pasted.
func oneLine(text string) string {
	spaced := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	return strings.Join(strings.Fields(spaced), " ")
}
