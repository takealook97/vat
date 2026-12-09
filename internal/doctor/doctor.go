// Package doctor judges an environment. It never repairs one.
//
// The separation matters: a tool that silently fixes what it finds teaches you
// nothing about why it broke, and on a machine holding credentials and
// unpushed work, "fixing" is how data is lost. doctor reports; you decide.
//
// Nothing here ever prints a secret. Findings about credentials are limited to
// existence, file permissions, and age.
package doctor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/takealook97/vat/internal/brain"
	"github.com/takealook97/vat/internal/changeset"
	"github.com/takealook97/vat/internal/fsx"
	"github.com/takealook97/vat/internal/gitx"
	"github.com/takealook97/vat/internal/manifest"
	"github.com/takealook97/vat/internal/workspace"
)

// Sections group findings in the order doctor reports them.
const (
	sectionTools        = "tools"
	sectionWorkspace    = "workspace"
	sectionRepositories = "repositories"
	sectionCredentials  = "credentials"
	sectionBrain        = "brain"
	subjectRecords      = "records"
	sectionChangesets   = "changesets"
	sectionRecovery     = "recovery"
	sectionNetwork      = "network"
)

// Status is the outcome of one check.
type Status string

const (
	// StatusOK means the check passed.
	StatusOK Status = "ok"
	// StatusWarn means something needs a human's attention but nothing is broken.
	StatusWarn Status = "warn"
	// StatusFail means the environment cannot be relied on.
	StatusFail Status = "fail"
)

// Finding is one observation.
type Finding struct {
	Section string `json:"section"`
	Subject string `json:"subject"`
	Status  Status `json:"status"`
	Detail  string `json:"detail,omitempty"`
	Fix     string `json:"fix,omitempty"`
}

// Report is a whole diagnosis.
type Report struct {
	Findings []Finding `json:"findings"`
	Failures int       `json:"failures"`
	Warnings int       `json:"warnings"`
}

// Options configure a run.
type Options struct {
	// Network permits read-only reachability checks.
	Network bool
	// Now is the reference time, injected for deterministic tests.
	Now time.Time
	// ToolVersion is the release this binary reports itself as, and
	// LatestVersion the newest one published. Both are supplied: the first so a
	// test can state it, the second because finding it needs the network. With
	// either missing the currency check says nothing.
	ToolVersion   string
	LatestVersion string
	// SecretMaxAgeDays reports credential material older than this. Static
	// long-lived secrets that are never rotated stop being an asset and become
	// a liability, and nothing else in a workspace tracks their age.
	SecretMaxAgeDays int
	// DriftedClaims names the active current-state claims whose evidence has
	// moved since it was observed.
	//
	// It is supplied rather than computed because answering it needs to resolve
	// a git revision, and this package is one the command layer assembles
	// rather than one that reaches sideways into `lint` for a second opinion.
	// Two commands deriving the same answer separately is how they come to
	// disagree about the same record.
	//
	// Left empty, the brain section says nothing about drift — which is what a
	// caller that did not ask the question should get, rather than a cheerful
	// report that nothing moved.
	DriftedClaims []string
}

// Run diagnoses the workspace and the machine it sits on.
func Run(ctx context.Context, ws *workspace.Workspace, opts Options) Report {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	var report Report
	add := func(findings ...Finding) { report.Findings = append(report.Findings, findings...) }

	add(checkTools(ctx)...)
	add(checkToolCurrency(opts.ToolVersion, opts.LatestVersion)...)
	add(checkWorkspace(ws)...)
	add(checkRepos(ctx, ws)...)
	add(checkSecrets(ws, now, opts.SecretMaxAgeDays)...)
	add(checkBrain(ws, now, opts.DriftedClaims)...)
	add(checkChangesets(ws, now)...)
	add(checkRecoverability(ctx, ws)...)
	add(checkHooks(ctx, ws)...)
	if opts.Network {
		add(checkNetwork(ctx)...)
	}

	for _, finding := range report.Findings {
		switch finding.Status {
		case StatusFail:
			report.Failures++
		case StatusWarn:
			report.Warnings++
		}
	}
	return report
}

func checkTools(ctx context.Context) []Finding {
	findings := []Finding{}
	if !gitx.Available() {
		return append(findings, Finding{
			Section: sectionTools, Subject: "git", Status: StatusFail,
			Detail: "not found on PATH; vat cannot do anything without it",
		})
	}
	version, err := gitx.Version(ctx)
	if err != nil {
		findings = append(findings, Finding{
			Section: sectionTools, Subject: "git", Status: StatusWarn, Detail: err.Error(),
		})
	} else {
		findings = append(findings, Finding{
			Section: sectionTools, Subject: "git", Status: StatusOK, Detail: version,
		})
	}
	for _, tool := range []struct{ name, why string }{
		{"gh", "needed by `vat repo new` to create a remote repository"},
		{"sops", "needed to verify an encrypted credential repository"},
		{"age", "needed to decrypt credential material"},
	} {
		if _, err := exec.LookPath(tool.name); err != nil {
			findings = append(findings, Finding{
				Section: sectionTools, Subject: tool.name, Status: StatusWarn,
				Detail: "not installed — " + tool.why,
			})
			continue
		}
		findings = append(findings, Finding{
			Section: sectionTools, Subject: tool.name, Status: StatusOK,
		})
	}
	return findings
}

func checkWorkspace(ws *workspace.Workspace) []Finding {
	findings := []Finding{
		{Section: sectionWorkspace, Subject: manifest.FileName, Status: StatusOK,
			Detail: fmt.Sprintf("%s, %d archived",
				plural(len(ws.Manifest.Active()), "repository", "repositories"),
				len(ws.Manifest.Repos)-len(ws.Manifest.Active()))},
	}
	if !gitx.IsRepository(ws.Root) {
		findings = append(findings, Finding{
			Section: sectionWorkspace, Subject: "root repository", Status: StatusWarn,
			Detail: "the workspace root is not versioned, so the manifest has no history",
			Fix:    "git init",
		})
	}
	missing, err := ws.GitignoreDrift(ws.Manifest)
	switch {
	case err != nil:
		findings = append(findings, Finding{
			Section: sectionWorkspace, Subject: ".gitignore", Status: StatusWarn, Detail: err.Error(),
		})
	case len(missing) > 0:
		findings = append(findings, Finding{
			Section: sectionWorkspace, Subject: ".gitignore", Status: StatusFail,
			Detail: fmt.Sprintf("%s not excluded; a root commit would absorb them",
				strings.Join(missing, ", ")),
			Fix: "vat lint --fix",
		})
	default:
		findings = append(findings, Finding{
			Section: sectionWorkspace, Subject: ".gitignore", Status: StatusOK,
		})
	}
	return findings
}

func checkRepos(ctx context.Context, ws *workspace.Workspace) []Finding {
	var findings []Finding
	for _, repo := range ws.Manifest.Active() {
		dir := ws.RepoPath(repo)
		if !fsx.IsDir(dir) {
			status := StatusWarn
			if repo.Required {
				status = StatusFail
			}
			findings = append(findings, Finding{
				Section: sectionRepositories, Subject: repo.Name, Status: status,
				Detail: "not cloned", Fix: "vat sync",
			})
			continue
		}
		if !gitx.IsRepository(dir) {
			findings = append(findings, Finding{
				Section: sectionRepositories, Subject: repo.Name, Status: StatusFail,
				Detail: "directory exists but holds no git repository",
			})
			continue
		}
		actual, err := gitx.RemoteURL(ctx, dir, "origin")
		if err != nil {
			// Nothing mismatches when there is no remote at all. Comparing the
			// empty string git reports against the placeholder `vat init
			// --adopt` recorded had doctor fail the environment over a value vat
			// wrote itself; `vat lint` drew this distinction from the start.
			status, detail := StatusFail, fmt.Sprintf(
				"no origin remote is configured, and the manifest names %s",
				gitx.Redact(repo.Origin))
			if manifest.IsLocalOrigin(repo.Origin) {
				status = StatusWarn
				detail = "no origin remote is configured, so it can never be fetched or pushed"
			}
			findings = append(findings, Finding{
				Section: sectionRepositories, Subject: repo.Name, Status: status, Detail: detail,
			})
			continue
		}
		if !gitx.SameRemote(actual, repo.Origin) {
			findings = append(findings, Finding{
				Section: sectionRepositories, Subject: repo.Name, Status: StatusFail,
				Detail: fmt.Sprintf("origin is %q, manifest says %q",
					gitx.Redact(actual), gitx.Redact(repo.Origin)),
			})
			continue
		}
		// A clone often keeps the URL a repository was renamed away from, so a
		// forge redirect and the old route both stay usable. The manifest
		// records one identity and that stays true — these are named, never
		// compared to it, and never rewritten. Reported so a migration can see
		// its own leftovers rather than being told the workspace is clean.
		if extra := otherRemotes(ctx, dir); len(extra) > 0 {
			// Reported at OK rather than as a new status value: the check
			// passed, and this is the context beside it. A fourth status would
			// be a change to what every consumer of `--json` switches on, for
			// an observation that faults nothing.
			findings = append(findings, Finding{
				Section: sectionRepositories, Subject: repo.Name, Status: StatusOK,
				Detail: "also has the remote " + strings.Join(extra, ", ") +
					"; the manifest names origin only",
			})
		}
		branch, err := gitx.CurrentBranch(ctx, dir)
		if err != nil {
			// A repository git cannot answer for is a finding, not a clean one.
			findings = append(findings, Finding{
				Section: sectionRepositories, Subject: repo.Name, Status: StatusFail,
				Detail: "git cannot read this repository",
			})
			continue
		}
		// Tracked modifications only. vat renders a contract into every
		// repository, so warning on untracked files warned about the file vat
		// itself had just written, in every repository of a new workspace.
		dirty, err := gitx.HasLocalModifications(ctx, dir)
		if err != nil {
			findings = append(findings, Finding{
				Section: sectionRepositories, Subject: repo.Name, Status: StatusFail,
				Detail: "git cannot read the working tree state",
			})
			continue
		}
		expected := repo.Branch(ws.Manifest.Workspace.DefaultBranch)
		detail := branch
		if branch == "" {
			detail = "detached HEAD"
		}
		status := StatusOK
		if branch != expected {
			status = StatusWarn
			detail += fmt.Sprintf(" (default is %s)", expected)
		}
		if dirty {
			status = StatusWarn
			detail += ", uncommitted changes"
		}
		findings = append(findings, Finding{
			Section: sectionRepositories, Subject: repo.Name, Status: status, Detail: detail,
		})
	}
	return findings
}

// checkSecrets inspects the credential repository without ever reading a value.
func checkSecrets(ws *workspace.Workspace, now time.Time, maxAgeDays int) []Finding {
	var credential *manifest.Repo
	for _, repo := range ws.Manifest.Active() {
		if repo.Role == manifest.RoleCredential {
			copied := repo
			credential = &copied
			break
		}
	}
	if credential == nil {
		return nil
	}
	dir := ws.RepoPath(*credential)
	if !fsx.IsDir(dir) {
		return []Finding{{
			Section: sectionCredentials, Subject: credential.Name, Status: StatusWarn,
			Detail: "not cloned", Fix: "vat sync",
		}}
	}

	findings := []Finding{}
	plaintext, encrypted, oldest := scanCredentialRepo(dir)

	if len(plaintext) > 0 {
		sort.Strings(plaintext)
		shown := plaintext
		if len(shown) > 5 {
			shown = shown[:5]
		}
		findings = append(findings, Finding{
			Section: sectionCredentials, Subject: credential.Name, Status: StatusFail,
			Detail: fmt.Sprintf("%s like unencrypted secrets: %s",
				plural(len(plaintext), "file looks", "files look"), strings.Join(shown, ", ")),
			Fix: "encrypt before committing; a private repository is not encryption",
		})
	}
	findings = append(findings, Finding{
		Section: sectionCredentials, Subject: "encrypted files", Status: StatusOK,
		Detail: fmt.Sprintf("%d tracked", encrypted),
	})
	findings = append(findings, checkCredentialPermissions(dir, credential.Name)...)

	if maxAgeDays > 0 && !oldest.IsZero() {
		age := int(now.Sub(oldest).Hours() / 24)
		if age > maxAgeDays {
			// Recovery procedures are usually documented; rotation almost never
			// is. An unrotated long-lived secret is the quiet half of a
			// credential system.
			findings = append(findings, Finding{
				Section: sectionCredentials, Subject: "rotation", Status: StatusWarn,
				Detail: fmt.Sprintf("oldest encrypted file last changed %d days ago (limit %d)",
					age, maxAgeDays),
				Fix: "rotate it, then re-encrypt; record the date so this check resets",
			})
		} else {
			findings = append(findings, Finding{
				Section: sectionCredentials, Subject: "rotation", Status: StatusOK,
				Detail: fmt.Sprintf("oldest change %d days ago", age),
			})
		}
	}
	return findings
}

// checkCredentialPermissions reports credential material any other user on the
// machine can read.
//
// Encryption is the primary defence and this is the second one: a decryption
// key or an unencrypted leftover sitting at 0644 is readable by every account
// on a shared machine. Only the mode is reported, never a file's contents.
func checkCredentialPermissions(dir, name string) []Finding {
	if runtime.GOOS == "windows" {
		// Windows has no POSIX permission bits; os.Chmod there toggles a
		// read-only attribute, so a mode would describe an attribute rather
		// than an access control. docs/SECURITY_MODEL.md says so.
		return nil
	}
	var exposed []string
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil //nolint:nilerr // an unreadable entry is reported elsewhere
		}
		if info.IsDir() {
			if info.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode().Perm()&0o077 == 0 {
			return nil
		}
		if !looksLikeKeyMaterial(info.Name()) {
			return nil
		}
		relative, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			relative = info.Name()
		}
		exposed = append(exposed, fmt.Sprintf("%s (%o)", relative, info.Mode().Perm()))
		return nil
	})
	if len(exposed) == 0 {
		return []Finding{{
			Section: sectionCredentials, Subject: "permissions", Status: StatusOK,
			Detail: "no key material is readable by other users",
		}}
	}
	sort.Strings(exposed)
	shown := exposed
	if len(shown) > 5 {
		shown = shown[:5]
	}
	return []Finding{{
		Section: sectionCredentials, Subject: "permissions", Status: StatusFail,
		Detail: fmt.Sprintf("%s readable by other users: %s",
			plural(len(exposed), "file is", "files are"), strings.Join(shown, ", ")),
		Fix: fmt.Sprintf("chmod 600 what is listed above, inside %s", name),
	}}
}

// keyMaterialNames are the files whose exposure actually matters: private keys
// and anything holding a decrypted value. Ciphertext at 0644 is not a finding —
// that is what encryption is for.
var keyMaterialNames = []string{
	".key", ".pem", "id_rsa", "id_ed25519", "id_ecdsa", ".age", "keys.txt",
	".env", "credentials.json", "service-account.json",
}

func looksLikeKeyMaterial(name string) bool {
	for _, marker := range encryptedMarkers {
		if strings.Contains(name, marker) {
			return false
		}
	}
	for _, marker := range keyMaterialNames {
		if strings.Contains(name, marker) {
			return true
		}
	}
	return false
}

// plaintextSecretNames are file names that should never appear in a credential
// repository, because their conventional content is an unencrypted secret.
var plaintextSecretNames = []string{
	".env", ".env.local", ".env.production", "id_rsa", "id_ed25519",
	"credentials.json", "service-account.json", ".npmrc", ".pypirc",
}

var encryptedMarkers = []string{".sops.", ".enc.", ".age", ".gpg", ".asc"}

func scanCredentialRepo(dir string) (plaintext []string, encrypted int, oldest time.Time) {
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil //nolint:nilerr // an unreadable entry is reported by other checks
		}
		if info.IsDir() {
			if info.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		name := info.Name()
		isEncrypted := false
		for _, marker := range encryptedMarkers {
			if strings.Contains(name, marker) {
				isEncrypted = true
				break
			}
		}
		if isEncrypted {
			encrypted++
			if oldest.IsZero() || info.ModTime().Before(oldest) {
				oldest = info.ModTime()
			}
			return nil
		}
		for _, suspicious := range plaintextSecretNames {
			if name == suspicious || strings.HasPrefix(name, suspicious+".") {
				rel, _ := filepath.Rel(dir, path)
				plaintext = append(plaintext, rel)
				return nil
			}
		}
		return nil
	})
	return plaintext, encrypted, oldest
}

func checkBrain(ws *workspace.Workspace, now time.Time, driftedClaims []string) []Finding {
	root, ok := ws.BrainPath()
	if !ok || !fsx.IsDir(root) {
		return nil
	}
	// A repository declared as the brain but never initialised has nothing to
	// judge yet. Judging it anyway reported an empty review queue and its
	// projections as "out of date", and pointed at `vat brain build` — which
	// writes an index into a directory that is not a brain and leaves this
	// section reporting healthy. A diagnostic that can be made to certify a
	// state by following its own advice is worse than one that says nothing.
	if !brain.IsBrain(root) {
		return []Finding{{
			Section: sectionBrain, Subject: filepath.Base(root), Status: StatusWarn,
			Detail: "declared as the knowledge repository but has no records yet",
			Fix:    "vat brain init",
		}}
	}
	conflicts := checkBrainPolicy(ws, root)
	store, err := brain.Load(root)
	if err != nil {
		return append(conflicts, Finding{
			Section: sectionBrain, Subject: subjectRecords, Status: StatusFail, Detail: err.Error(),
		})
	}
	policy := brain.CheckPolicy{
		StaleAfterDays: ws.Manifest.Policy.Brain.StaleAfterDays,
		ReviewSLADays:  ws.Manifest.Policy.Brain.ReviewSLADays,
		PromotionGate:  ws.Manifest.Policy.Gates.BrainPromote,
	}
	working := len(store.WorkingSet())
	detail := fmt.Sprintf("%d in the working set, %d citable", working, len(store.Answerable()))
	if archived := len(store.Records) - working; archived > 0 {
		detail += fmt.Sprintf(", %d archived", archived)
	}
	findings := make([]Finding, 0, len(conflicts)+1)
	findings = append(findings, conflicts...)
	findings = append(findings, Finding{
		Section: sectionBrain, Subject: subjectRecords, Status: StatusOK, Detail: detail,
	})
	// A record vat cannot parse is invisible to every other rule about it, so
	// saying nothing here would report a clean knowledge layer that is not one.
	if len(store.Malformed) > 0 {
		findings = append(findings, Finding{
			Section: sectionBrain, Subject: subjectRecords, Status: StatusFail,
			Detail: fmt.Sprintf("%d could not be read as records; run `vat brain check` for the list",
				len(store.Malformed)),
		})
	}

	queue := brain.ReviewQueue(store, policy, now)
	overdue := 0
	for _, item := range queue {
		if item.Overdue {
			overdue++
		}
	}
	switch {
	case overdue > 0:
		findings = append(findings, Finding{
			Section: sectionBrain, Subject: "review queue", Status: StatusWarn,
			Detail: fmt.Sprintf("%d of %d past the %d-day window",
				overdue, len(queue), policy.ReviewSLADays),
			Fix: "vat brain review",
		})
	case len(queue) > 0:
		findings = append(findings, Finding{
			Section: sectionBrain, Subject: "review queue", Status: StatusOK,
			Detail: fmt.Sprintf("%s, none overdue", plural(len(queue), "item", "items")),
		})
	default:
		findings = append(findings, Finding{
			Section: sectionBrain, Subject: "review queue", Status: StatusOK, Detail: "empty",
		})
	}

	// A claim whose evidence moved is still citable — a revision moving is not a
	// claim becoming false — so this is a warning about work outstanding, not a
	// verdict on the record. Saying nothing was the defect: one workspace held
	// 46 of these, the worst 213 commits behind, and read as healthy.
	if len(driftedClaims) > 0 {
		findings = append(findings, Finding{
			Section: sectionBrain, Subject: "evidence", Status: StatusWarn,
			Detail: fmt.Sprintf("%s pinned to evidence that has moved since it was observed",
				plural(len(driftedClaims), "claim", "claims")),
			Fix: "vat brain review --drifted",
		})
	}

	drifted, err := brain.Drift(store, brain.CheckPolicy{StaleAfterDays: ws.Manifest.Policy.Brain.StaleAfterDays})
	if err == nil && len(drifted) > 0 {
		findings = append(findings, Finding{
			Section: sectionBrain, Subject: "generated files", Status: StatusWarn,
			Detail: strings.Join(drifted, ", ") + " out of date",
			Fix:    "vat brain build",
		})
	}
	// Separate from drift because the repair is: a build will not touch these,
	// so telling somebody to run one would send them round a loop.
	unmanaged, err := brain.Unmanaged(store.Root)
	if err == nil && len(unmanaged) > 0 {
		findings = append(findings, Finding{
			Section: sectionBrain, Subject: "generated files", Status: StatusWarn,
			Detail: strings.Join(unmanaged, ", ") + " not written by vat; left alone",
			Fix:    "move or delete it, then `vat brain build`",
		})
	}
	return findings
}

func checkChangesets(ws *workspace.Workspace, now time.Time) []Finding {
	sets, err := changeset.LoadAll(ws.Root)
	if err != nil {
		return []Finding{{
			Section: sectionChangesets, Subject: "records", Status: StatusWarn, Detail: err.Error(),
		}}
	}
	if len(sets) == 0 {
		return nil
	}
	open, stale := 0, 0
	limit := ws.Manifest.Policy.Changeset.MaxOpenDays
	for _, set := range sets {
		if !set.Status.Open() {
			continue
		}
		open++
		if limit > 0 && set.AgeDays(now) > limit {
			stale++
		}
	}
	status := StatusOK
	detail := fmt.Sprintf("%d open of %d", open, len(sets))
	if stale > 0 {
		status = StatusWarn
		detail += fmt.Sprintf(", %d past the %d-day limit", stale, limit)
	}
	return []Finding{{
		Section: sectionChangesets, Subject: "open work", Status: status, Detail: detail,
	}}
}

func checkNetwork(ctx context.Context) []Finding {
	findings := []Finding{}
	if _, err := exec.LookPath("gh"); err == nil {
		cmd := exec.CommandContext(ctx, "gh", "auth", "status")
		if err := cmd.Run(); err != nil {
			findings = append(findings, Finding{
				Section: sectionNetwork, Subject: "github auth", Status: StatusWarn,
				Detail: "not authenticated", Fix: "gh auth login",
			})
		} else {
			findings = append(findings, Finding{
				Section: sectionNetwork, Subject: "github auth", Status: StatusOK,
			})
		}
	}
	findings = append(findings, Finding{
		Section: sectionNetwork, Subject: "platform", Status: StatusOK,
		Detail: fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH),
	})
	return findings
}

// checkRecoverability answers the one question a backup exists to answer: if
// this machine stopped working now, what would be gone.
//
// vat deliberately does not take backups. Where an archive should go, how it is
// encrypted, and who holds the key are organisational facts this tool owns none
// of, and writing outside the workspace root is the boundary the whole thing
// rests on — it is also, exactly, the defect that retracted three releases. So
// this reports and stops, the way the rest of doctor does.
//
// For a git repository the question has a precise form: does its history exist
// anywhere other than here. A commit no remote has, and a stash, are the two
// states where the answer is no.
func checkRecoverability(ctx context.Context, ws *workspace.Workspace) []Finding {
	var findings []Finding
	exposed, inspected := 0, 0
	for _, repo := range ws.Manifest.Active() {
		dir := ws.RepoPath(repo)
		if !gitx.IsRepository(dir) {
			continue
		}
		inspected++
		unpushed, err := gitx.UnpushedCommits(ctx, dir)
		if err != nil {
			// Saying nothing here would report a repository as recoverable
			// because vat could not tell, which is the one answer this check
			// must never give by accident.
			findings = append(findings, Finding{
				Section: sectionRecovery, Subject: repo.Name, Status: StatusWarn,
				Detail: "git could not say whether any commit exists only here",
			})
			exposed++
			continue
		}
		stashes, err := gitx.StashCount(ctx, dir)
		if err != nil {
			// Zero here would be indistinguishable from "no stashes", which is
			// the one answer this check must never give by accident — and a
			// stash is invisible to git status, so nothing else would mention
			// it. The line above says exactly this about unpushed commits.
			findings = append(findings, Finding{
				Section: sectionRecovery, Subject: repo.Name, Status: StatusWarn,
				Detail: "git could not say whether any stash exists only here",
			})
			exposed++
			continue
		}
		if unpushed == 0 && stashes == 0 {
			continue
		}
		exposed++
		findings = append(findings, Finding{
			Section: sectionRecovery, Subject: repo.Name, Status: StatusWarn,
			Detail: describeExposure(unpushed, stashes),
			Fix:    "push the branch, or accept that this machine is the only copy",
		})
	}
	// Asserting that every repository is safe having looked at none of them is
	// a vacuous truth that reads as an assurance.
	if inspected == 0 {
		return findings
	}
	if exposed == 0 {
		findings = append(findings, Finding{
			Section: sectionRecovery, Subject: "git history", Status: StatusOK,
			Detail: fmt.Sprintf("all %d cloned repositories have their commits on a remote", inspected),
		})
	}
	return findings
}

func describeExposure(unpushed, stashes int) string {
	switch {
	case unpushed > 0 && stashes > 0:
		return fmt.Sprintf("%s and %s exist only on this machine",
			plural(unpushed, "commit", "commits"), plural(stashes, "stash", "stashes"))
	case unpushed > 0:
		return plural(unpushed, "commit exists", "commits exist") + " only on this machine"
	default:
		return plural(stashes, "stash exists", "stashes exist") + " only on this machine"
	}
}

// plural renders a count with the right noun form.
//
// doctor is the command whose entire job is careful reporting, and it read
// "1 file(s) look like unencrypted secrets" and "1 commits exist only on this
// machine" — the second in the recovery section, which is the most alarming
// thing this tool prints. A report that cannot count to one is a report people
// stop reading closely.
func plural(count int, singular, many string) string {
	if count == 1 {
		return fmt.Sprintf("%d %s", count, singular)
	}
	return fmt.Sprintf("%d %s", count, many)
}

// otherRemotes returns the remotes a clone has besides origin. An error is
// reported as none: the remote list is context a reader may find useful, and
// failing the environment over it would make a diagnosis out of a diagnosis.
func otherRemotes(ctx context.Context, dir string) []string {
	names, err := gitx.RemoteNames(ctx, dir)
	if err != nil {
		return nil
	}
	var extra []string
	for _, name := range names {
		if name != "origin" {
			extra = append(extra, name)
		}
	}
	return extra
}

// subjectPolicyConflict names a value the brain's marker and vat.yaml both set,
// differently.
const subjectPolicyConflict = "policy-conflict"

// checkBrainPolicy reports every policy value the brain's marker declares
// that vat.yaml contradicts. vat.yaml wins every one — the marker policy is for
// a brain no workspace governs — but a marker saying 30 days under a manifest
// saying 90 is a reader being told two things, and the one they read first is
// the one in the directory they are standing in.
//
// Only keys the marker declares are compared. A marker without a policy block
// is the normal case for a workspace brain and has nothing to disagree with.
func checkBrainPolicy(ws *workspace.Workspace, root string) []Finding {
	marker := filepath.Join(ws.Rel(root), brain.MarkerFile)
	declared, err := brain.ReadMarkerPolicy(root)
	if err != nil {
		return []Finding{{
			Section: sectionBrain, Subject: subjectPolicyConflict, Status: StatusWarn,
			Detail: fmt.Sprintf("the policy in %s cannot be read, and vat.yaml governs this brain regardless: %v", marker, err),
			Fix:    fmt.Sprintf("correct or remove the policy block in %s", marker),
		}}
	}
	workspaceValues := map[string]any{
		brain.PolicyPromotionGate:        ws.Manifest.Policy.Gates.BrainPromote,
		brain.PolicyStaleAfterDays:       ws.Manifest.Policy.Brain.StaleAfterDays,
		brain.PolicyReviewSLADays:        ws.Manifest.Policy.Brain.ReviewSLADays,
		brain.PolicyRequirePromotionGate: ws.Manifest.Policy.Brain.RequirePromotionGate,

		brain.PolicyRequireExternalEvidence: ws.Manifest.Policy.Brain.RequireExternalEvidence,
	}
	var findings []Finding
	for _, key := range declared.Keys() {
		want := workspaceValues[key]
		if declared[key] == want {
			continue
		}
		findings = append(findings, Finding{
			Section: sectionBrain, Subject: subjectPolicyConflict, Status: StatusWarn,
			Detail: fmt.Sprintf("%s: %s says %v, %s says %v; %s wins",
				key, manifest.FileName, want, marker, declared[key], manifest.FileName),
			Fix: fmt.Sprintf("make %s in %s match %s, or remove it", key, marker, manifest.FileName),
		})
	}
	return findings
}
