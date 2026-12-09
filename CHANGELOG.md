# Changelog

Notable changes to `vat`. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

- `vat clean` reports a protected branch that is checked out in no worktree and
  holds commits on no remote-tracking ref as `unlanded`, with the count, and
  fails until they are pushed. It counted unpushed commits only at the `HEAD`
  of a kept tree, so such a branch was not listed and the run could pass. A
  protected branch that is pushed but not merged into the landing target stays
  unlisted, because a protected name is long-lived by design. In a repository
  with a non-empty `info/grafts` file such a branch is listed as `blocked`,
  like the repository's other branches.

## [0.9.0] - 2026-12-09

### Added

- `vat repair` runs every repair that needs no judgement, so the diagnosis
  commands can stay read-only: widening `requires.vat`, brain expiry and
  archive, the managed `.gitignore` region, the harness render, and the brain
  projections, in that order. Each step writes only when the bytes differ, so a
  second run changes no file. It never stages, commits, pushes, changes a
  branch, or touches a remote, and it does not act on the findings that need a
  person; it counts them per rule. `--check` writes nothing, creates no lock
  file, and exits `1` when any step has work.
- A binary newer than a workspace's `requires.vat` may open that workspace only
  through `vat repair`; commands that open no workspace, such as `vat version`,
  still run. Repair widens only the upper bound of the form `>=A <B`, only when
  `B` starts the running minor line (`>=0.8.0 <0.9.0` becomes `>=0.8.0 <0.10.0`
  under 0.9), and changes no other byte of `vat.yaml`. It never adds a range,
  never moves the lower bound, never rewrites a `vat.yaml` that is a symbolic
  link, and keeps the file's permission bits. When the range does not admit the
  running binary and either repair may not widen it or `--keep-requires` is
  given, it writes nothing in any step and exits `1`. Under `--keep-requires`
  the message says the range does not admit the running version; otherwise it
  says why the range cannot be widened, and names the range to set by hand when
  the text on disk is the obstacle. With a binary the range admits,
  `--keep-requires` leaves the range alone and the other steps run. SPEC 4.4
  states the rule.
- `vat hooks install | check | remove`. A clone opts in to running
  `vat repair --quiet --keep-requires` after every merge; nothing is installed
  unless `install` is run, and the opt-in is the local git config key
  `vat.hooks=managed`, which no commit carries. `install` writes one
  `post-merge` hook only into the clone's own private hooks directory, never
  into a tracked or shared one, never over a hook somebody else wrote, and
  never through anything that is not a regular file; otherwise it prints the
  block to add by hand. The hook only calls repair and always exits `0`.
  `check` writes nothing and names a `core.hooksPath` that another scope
  overrides. `remove` removes only what `install` wrote and nobody edited.
  `--tracked-hooks` also points `core.hooksPath` at a tracked `.githooks/`
  where no scope sets it. `vat doctor` shows a Hooks section only in a clone
  that opted in. docs/HARNESS.md no longer says vat installs no hooks: it
  generates no runtime hooks, and this git hook is the one it installs, on
  request. Known limits, none of which writes where it should not: a
  `core.hooksPath` that climbs through a symbolic link with `..` is resolved
  lexically, so `install` prints the snippet for the wrong directory and
  `check` can misjudge it; a hooks directory linked to itself gets a raw read
  warning and no snippet; a value that comes from an included local file is
  called another scope.
- `vat clean` removes what finished work left behind and judges that the rest
  has landed. Without `--apply` it prints a plan and writes nothing, not even a
  remote-tracking ref. `--apply` fetches, then removes landed linked worktrees,
  landed local branches and their remote counterparts, and the containers,
  networks and images of compose projects wholly inside the workspace on a
  local engine. `--data` adds ignored files in removed worktrees and the
  projects' volumes, and is not recoverable. `--remote <name>` names the remote
  whose branches count as landed. It never removes an unpushed commit, an
  unmerged branch, a stash, a dirty tree, a protected branch, a branch that
  moved on the remote, a locked or missing worktree, or a docker resource it
  cannot place inside the workspace. It reports what it leaves that is unlanded
  or that it could not judge, and exits `1` while unlanded work remains. Its
  stated limits: commits reachable only from a reflog are not judged; a partial
  clone, by its configuration in any of its worktrees or worktree configuration
  files, is not judged and its items are `blocked`, because a lookup there
  could fetch; a volume that does not say whose it is is `retained`; a resource
  on a non-local engine is never cleaned; the docker inventory is read again
  before each removal, and a change made in the one docker command between that
  reading and the removal is not seen; once one container of a project is
  blocked, nothing more of that project is removed; a workspace root that is
  itself a linked worktree has its main tree's findings reported at the
  workspace root. Every git command it runs has `core.fsmonitor=false`, so a
  plan starts no file-system monitor; other vat commands that read status still
  start one, as `git status` does. **clean** is a row in the vocabulary table
  of docs/METHODOLOGY.md.
- `vat changeset record --closed-before <YYYY-MM-DD> --no-record "<reason>"`
  settles every closed changeset closed before that date that has neither
  knowledge nor a reason, and `vat changeset rollback-lost [<id>] --reason
  "<text>"` records return points a person attests are lost, judged only in a
  complete clone of its own and with a lookup that never fetches. Both list
  what they would write and write nothing without `--apply`, skip a record
  whose bytes differ from what vat would write for it, report a record that
  changed since it was read as conflicted, and carry on after one record
  fails. Neither is run by repair or a hook: the reason is the person's own
  statement about each record. Known limits: when the changesets directory is
  renamed away while a record is being saved, the save reports a conflict but
  can leave a temporary file in the moved directory and an empty directory
  under the old name; a record with no participants is counted as one return
  point.
- `vat repo list --json` rows carry `workspace_default_branch` and
  `effective_branch`, the repository's override when present and otherwise
  the workspace default. Every existing key and value is unchanged.
- `scripts/compat-check.sh` builds v0.6.5, v0.7.0, v0.8.0 and v0.8.2 from their
  tags, writes a workspace with each, and checks that the candidate prints what
  v0.8.2 prints apart from a commented list of permitted differences, that a
  range below the candidate is refused naming `vat repair`, and that older
  binaries the range admits still read a repaired workspace. It is run before a
  release and is not part of `make check`; CONTRIBUTING.md says how.

### Changed

- Upgrading from 0.8: the `vat upgrade` of 0.8.2 does not know about
  `vat repair`. After the first upgrade to 0.9, run `vat repair` once by hand
  in each workspace. Until then, every other command that opens a workspace
  whose `requires.vat` range does not admit 0.9 refuses it, exits `1`, and
  says to run `vat repair`. From 0.9 on, `vat upgrade` runs the new binary's
  repair itself after it installs a newer version, as described below.
- On a workspace with no `requires.vat` range, repair rebuilds the brain
  projections in this binary's format, as `vat brain build` does. A binary
  older than 0.8.0 then reports `brain/generated-drift` on `brain/CURRENT.md`
  and `brain/graph.json` until it rebuilds them. That is the projection format
  of 0.8.0, not a new one. Setting `requires.vat` is the remedy: repair writes
  nothing that a binary the range admits cannot read.
- CONTRIBUTING.md gains design rule 9: a rule added in a release does not
  report an error on records written before it. It enters as a warning for one
  minor version, or ships with a `vat repair` step that satisfies it.
- The too-new refusal names `vat repair` as the way to adopt the running
  version, where it told the reader to widen `requires.vat` by hand. Its exit
  code is still `1`.
- `vat upgrade`, after a successful install, runs the newly installed binary's
  `vat repair` in the current workspace, but only when that binary, found
  where the installer put it and not through PATH, answers `version --short`
  with a well-formed version newer than the running one. Anything else prints
  the hint to run `vat repair` in each workspace. A failed repair is reported
  apart from the install and exits `1`.

### Fixed

- `vat upgrade` recognises a Homebrew or `go install` binary reached through a
  symbolic link on PATH. It classified the link's own location and could not
  tell how the binary was installed.
- `changeset/closed-unlanded` says "closed without landing evidence" when the
  record names no unlanded participant, instead of ending the sentence on an
  empty list.
- A brain record whose `source_ref` names the workspace itself (its
  `workspace.name`) resolves to the root instead of being reported as a
  repository the manifest does not know. A `source_external` record that names
  the workspace lints as it did in 0.8.2.
- `brain/unreferenced` no longer reports a linked worktree of the brain's own
  repository as a second, unreferenced brain.
- `workspace/gitignore-drift` reports a managed `.gitignore` region holding an
  entry the roster does not, not only one missing an entry; `vat lint --fix`
  and `vat repair` rewrite it.
- Git commands vat runs no longer inherit the repository-local variables of a
  calling git process, such as `GIT_DIR` from a hook, which could point them at
  the wrong repository.

## [0.8.2] - 2026-11-19

### Fixed

- The manifest lock is an operating-system file lock (`flock` on Unix,
  `LockFileEx` on Windows) instead of a file whose age decided whether its holder
  was dead. Two commands could both take a lock they judged abandoned when its
  holder was only suspended, because file systems offer no compare-and-delete to
  make removing it safe. The kernel releases the lock when the holder exits, so
  a killed command never blocks the workspace and nothing guesses. The lock file
  is now left in place after a command finishes.

## [0.8.1] - 2026-11-13

### Added

- A changeset participant can record `rollback_lost`, a reason its
  `rollback_point` no longer resolves, such as a rewritten history.
  `changeset/rollback-point-missing` told the reader to record why the way back
  was lost, and the record had no field for it, so the finding stayed red for
  good. A non-blank reason silences that finding; a reason recorded for a point
  that still resolves is reported by the new warning
  `changeset/rollback-lost-but-present`. `rollback_point` stays in the record as
  the evidence of what was lost. The field is optional, so the completion record
  stays at version 1; an older vat rejects a record that sets it.

### Fixed

- `vat changeset undo-plan` no longer prints `git reset --hard` for a
  participant whose `rollback_lost` is set. It prints a `#` line naming the
  repository and the reason, folded onto one line so a multiline reason cannot
  start a line a shell would run, and keeps the plan for the others.
- `vat lint` checks the workspace-root participant `.` for a missing or falsely
  lost return point. The check looked participants up in `repos:`, which never
  lists the root, so it skipped `.` silently. A root participant whose point
  is gone now fails `changeset/rollback-point-missing` where it passed before.

## [0.8.0] - 2026-11-12

### Added

- `graph.json` nodes carry `claim_kind`, `date`, `promoted_via`,
  `source_external`, `source_url`, `source_quote`, and `extensions` (the
  record's undefined header keys), each omitted when absent. Graph
  `schema_version` stays 2: these are optional fields. An extension value JSON
  cannot hold is reported as `brain/record-malformed` and left out. Run
  `vat brain build` after upgrading; a committed graph drifts until rebuilt.
- Records about systems outside the workspace can carry `source_url` and
  `source_quote`, and `vat brain new` writes them with `--source-url` and
  `--source-quote`. Two `vat brain check` rules judge them without opening the
  address: `brain/external-source-url` (a malformed address, or one carrying
  user information) and `brain/external-evidence-missing` (an external record
  lacking either field, only under the new opt-in
  `policy.brain.require_external_evidence`). A `source_url` previously kept as
  an extension key reads as the field unchanged. An older vat rejects a
  manifest that sets the new policy key.
- `vat brain promote` records the gate it passed as `promoted_via` (`auto`,
  `manual`, or `agent`). With an identity configured, `auto` wrote
  `reviewed_by` just as `manual` did, so a record could not say which gate
  promoted it. Records promoted earlier stay valid without the field.
  `brain.PromoteRequest` gains `PromotionGate`; callers that leave it empty keep
  the gate their `RequireReviewer` and `AgentGate` describe.
- `--brain-dir <dir>` and standalone brains: `vat brain` works on a directory no
  workspace governs, found by `--brain-dir` or by its `.brain` marker, under the
  `policy` block the marker may now carry. A workspace's `vat.yaml` still wins
  wherever there is one, and `vat doctor` warns with `policy-conflict` about
  each marker value that disagrees with it. The marker policy includes
  `require_external_evidence`, so a standalone brain can require external
  evidence too, and `schemas/vat-brain-marker-1.schema.json` describes the
  marker and its policy block.
- `vat brain new --body-stdin`, `--set key=value`, and `--source-external`: a
  record a script produces is written complete in one atomic write, with the
  heading added by vat, and refused before any write when its title, body, or
  header values carry a credential shape. `--set source_url=...` and
  `--set source_quote=...` are refused as defined fields, naming
  `--source-url` and `--source-quote`.
- `vat brain list [--status] [--kind] [--where key=value] [--json]`: every
  record filtered by what it is, citability judged at read time, and unreadable
  files listed under `skipped` while the rest still print. Each record carries
  `promoted_via`, `source_url`, and `source_quote` as fields, empty when absent.
- `vat brain check --fail-on-warning`: a selected warning exits 1; the report
  and the default exit codes are unchanged.

### Changed

- `brain/record-secret-suspected` also reads header keys vat does not define.

### Fixed

- The published brain record schema accepts extension keys. It rejected every
  key `docs/SPEC.md` §5.6.1 allows, so a validator failed records vat accepted.
  The schema keeps its URL and only widens; defined fields are checked as
  before.
- `vat fit` names the knowledge layer's real threshold, 5+ agent sessions per
  week, instead of "agents work here weekly"; the methodology table and the FAQ
  say the same.

## [0.7.0] - 2026-10-06

### Upgrading to 0.7.0

- Configure git `user.name` and `user.email` in the brain repository and remove
  `--reviewer` from promotion scripts.
- Run `vat brain build` once after upgrading: existing brains report
  `brain/generated-drift` until their projections are rebuilt.
- Workspaces using the manual or agent promotion gate with active records
  lacking `reviewed_by` will see `brain/reviewer-unattributed` warnings (exit 0)
  until those records are re-promoted.
- Before anyone writes `knowledge` or `no_record_reason`, upgrade every reader
  of the workspace to v0.7.0. Older vat versions reject unknown fields with
  `field knowledge not found in type changeset.Changeset` or
  `field no_record_reason not found in type changeset.Changeset`; commands such
  as `lint` and `changeset show` then fail to read the records.
- Closed changesets from before this release warn under
  `changeset/closed-unrecorded` until their knowledge or a reason is recorded.
  Run `vat changeset record <id> --knowledge <ids>` or
  `vat changeset record <id> --no-record "<reason>"` once for each changeset.
  Authorising `decisions` links alone do not satisfy the rule. These are
  warnings; `lint` still exits 0 when there are no errors.

### Changed

- `vat brain new --owner` pins source evidence for any claim kind, including
  historical, intent, and records without `--claim`. Optional `--source-path`
  requires an owner and a file at that revision. Only current-state claims
  require an owner and receive observation dates; the upkeep procedure records
  decisions as historical and memory without a claim kind so they do not expire.
- Breaking: `vat brain promote` removes `--reviewer`. Promotion identity now
  comes from the brain repository's git author as `Name <email>`. Manual and
  agent gates refuse unset identity; auto records identity when configured.
- The promotion model deliberately permits agent promotion after separate
  judgement and mechanical evidence checks. New records still enter provisional.

### Added

- `vat init` seeds `keep-the-brain-current`, a runtime-neutral upkeep procedure
  with independent evidence review and changeset knowledge recording. Existing
  workspaces can copy the canonical example and run `vat harness render`; vat
  installs no runtime hooks.

- `policy.gates.brain_promote: agent` requires pinned source paths for every
  non-goal record and readable source HEAD for current-state re-verification. Goals retain
  manual conditions; git attribution does not identify humans versus agents.
- Optional `recorded_by` stores the git author on `vat brain new`.
- `brain/reviewer-unattributed` warns about active records without a reviewer
  under manual or agent promotion gates.
- `vat brain review --json` queue and drift rows include `kind`; drift rows carry
  structured `evidence`: the
  repository, pinned revision, optional source path, and observed HEAD revision.
  Unresolvable pins are marked with `pin_unresolvable: true`. Queue rows omit
  evidence; explanations, human output, and record statuses are unchanged.
- `vat changeset record` links the knowledge a change produced with
  `--knowledge <ids>`, including after closing, or records `--no-record` with a
  reason. `close` accepts the same optional flags; produced links are stored in
  `knowledge`, de-duplicated and resolved against a declared brain. Authorising
  `decisions` remain separate. Recording knowledge clears the no-record reason;
  `--no-record` is refused once knowledge exists. `show` displays each
  separately.
- `changeset/closed-unrecorded` warns when a closed changeset has neither
  knowledge links nor a reason for producing no knowledge record.

### Fixed

- Non-current-state records retain their evidence pins when promoted after the
  source repository moves, including under the agent gate with `--reverified`.
- Empty `vat brain review --json` and `vat brain query --json` results emit `[]`
  consistently instead of `null`.
- Brain query applies the observation window when deciding whether active
  current-state claims are citable. Expired hits warn as `expired` and lose the
  citable ranking bonus; query JSON adds `citable`. Claims at the window
  boundary and active historical or intent records remain citable.
- Brain projections stay clock-free and deterministic. Graph schema version 2
  adds `citable_until` on dated current-state nodes and `stale_after_days` at
  the graph level. `CURRENT.md` shows expiry dates for readers to compare with
  today. Build, lint repair, and drift checks all use the workspace policy.
  Readers never rewrite records.
- `vat changeset close` refuses closed, abandoned, and rolled-back changesets
  with usage exit code 2 naming the status, even with `--force` or knowledge
  flags, without changing the record.

## [0.6.5] - 2026-09-26

### Changed

- `vat brain query` says when `--limit` cut the results: `15 of 42 results; 27
  more past the limit`. It used to print "15 results" whether fifteen matched or
  four hundred, the one place in the layer that truncated without saying so —
  `CURRENT.md` names how many records each section left out and `vat brain
  review` reports its full count. `--json` is unchanged.
- `vat brain new memory` asks for the lesson as an observation rather than an
  instruction. A memory record is read back by an agent in a later session,
  where "never retry" arrives as an order and can outrank what the person there
  is asking for; "retries within the window create a second order" leaves that
  decision to them.

### Fixed

- Query ranking is held to what each of its mechanisms is for. The suite passed
  with term saturation, length normalisation, and the coverage weight each
  switched off, so any of them could have been deleted with every test green.
  Each mechanism, and the preference for a reviewed record over a draft, now has
  a test that fails when that one mechanism is removed.

## [0.6.4] - 2026-09-15

### Fixed

- `brain/generated-drift` no longer reports a projection nobody has touched.
  `CURRENT.md` carries the day it was rendered and an age in days for every
  record, both from the clock, and the check compared it against a re-render
  made with today's clock — so it failed on the first run of every new calendar
  day. Two of the three workspaces running vat were in that state: clean trees,
  `CURRENT.md` committed beside the records it was built from, no commits since,
  red the next morning. The remedy works, which is why it went unexamined:
  `vat brain build` rewrites the date, so the error cleared every day and
  returned every night. The question is now asked as of the day the file itself
  says it was built, which leaves the records as the only thing that can differ.
- `docs/SPEC.md` §4.1 names the `policy` block. Five groups and sixteen fields
  were in the schema and in `docs/MANIFEST.md` and named nowhere in the
  normative field table, from the manifest's first commit; `workspace.description`
  was missing from it too while appearing in the same file's own example. Both
  documents are now held to the code by a test, each by the convention it uses.
- The `runner` suite runs on Windows. Seven of its eight tests skipped there
  because their fixtures were POSIX shell, so `cmd /C` — the branch
  `docs/FAQ.md` says `vat.yaml` commands run through — had no coverage on any
  platform, and CI on three operating systems was running the skip.

## [0.6.3] - 2026-09-15

### Added

- `vat upgrade` installs the newest published release the way this binary was
  installed, and `vat doctor --network` reports when one exists.

  `requires.vat` could not answer this. It asks whether a binary is acceptable
  to the workspace, and a range stays satisfied by the version it was written
  against for as long as it stands — so every release inside `>=0.6.1 <0.7.0`
  arrived unannounced to the two workspaces that pinned it, and both were still
  on the version they pinned at with nothing anywhere saying otherwise.

  vat replaces nothing itself. Homebrew keeps a manifest of the files in its
  Cellar and `go install` records the module version, so a binary that
  overwrote itself would leave both describing a file they did not write. The
  installer is asked to do its own job, and an install vat cannot account for
  is reported with the release to fetch rather than guessed at. Diagnosis stays
  in `doctor` and the repair is its own command, as everywhere else here.

## [0.6.2] - 2026-09-15

### Fixed

- `workspace/layer-unchecked` now recognises a workspace with canonical skills
  and no roles as using the harness layer. Those skills render runtime adapters
  that can drift, but the rule only looked under `.agents/roles/`, so a
  skill-only workspace received no prompt to add `vat harness check`.

  The procedures `vat init` seeds are not adoption on their own. Counting them
  put the warning on every workspace vat had just created, for files vat wrote
  itself, on the first command a new user runs — and the obvious repair was not
  vat's to apply, because `workspace.checks` is the evidence
  `vat changeset verify` consumes and a value seeded there would record the
  control plane as proven by a check nobody chose. A skill somebody wrote is
  adoption; a starter left where `vat init` put it is not. Whether a seeded
  procedure still matches its adapter is `harness/adapter-drift`'s question,
  asked directly and on the file itself.
- The normative harness format now lists the Codex skill adapter added in
  v0.6.0. The implementation and harness guide already described both runtime
  adapters, while `docs/SPEC.md` still stated the pre-v0.6.0 contract.

### Upgrading

- The first `vat lint` after upgrading reports `workspace/layer-unchecked` on a
  workspace that defines skills of its own, no roles, and no `vat harness check`
  in `workspace.checks`. That combination was invisible to the rule before.
  Adding the check ends it, and nothing that passed before fails now: the
  finding is a warning and `vat lint` leaves the exit code alone for warnings.
- A workspace holding only the two procedures `vat init` seeds is not asked, so
  a newly created workspace is silent on its first run.

## [0.6.1] - 2026-09-14

### Fixed

- A test compared a generated adapter's path against the forward-slash constant
  rather than building the expectation with `filepath.Join`, so the suite was
  red on Windows at v0.6.0 while passing on macOS and Linux.

  **The v0.6.0 binaries are unaffected on every platform.** `RenderSkillAdapters`
  writes adapter paths with `filepath.Join` as it always has, and the rule that
  compares them normalises with `filepath.ToSlash`; only the assertion was
  wrong. This release exists so that the newest tag names a tree whose suite is
  green on all three operating systems, not because anything installed from
  v0.6.0 misbehaves. v0.6.0 is not retracted, because nothing about running it
  is unsafe.

  `make check` runs the suite on one operating system, which CONTRIBUTING says
  is not evidence that CI will pass. The tag was cut on that evidence alone.

## [0.6.0] - 2026-09-14

### Added

- `vat brain new --source-path <file>` pins the file a claim was read from, so
  `source_ref` carries the `<repo>@<revision>:<path>` form the specification has
  always described. The parser returned the path, promotion round-tripped it,
  and the template vat writes into every new brain advertised it — but no
  command could produce one, so a claim pinned a repository and nothing finer.
  vat refuses a path the repository does not hold at that revision: a path that
  resolves to nothing reads as precision and is worse than none.
- `vat brain review` lists active claims whose evidence has moved, alongside the
  records whose status asks for judgement, and `--drifted` narrows to them.
  Nothing is demoted — a revision moving is not a claim becoming false — and
  `source` in the `--json` output is `queue` or `drift` so a consumer can route
  each to the work it needs. The drift rule's remedy line named this command and
  the command could not show the record: one workspace ran 46 drifted claims
  against a review queue of eleven, with no overlap.
- `vat brain promote` takes several identifiers, and `--owner <repo>` selects
  everything one repository is canonical for. One merge into an active
  repository is what puts a repository's worth of claims up for re-verification
  at the same moment. Every record is still judged separately and the gate is
  unchanged; refusals are reported rather than ending the run.
- `vat doctor` reports claims pinned to evidence that has moved. The brain
  section read the review queue and nothing else, so a workspace holding 46 of
  them — the worst 213 commits behind — was told its knowledge layer was in
  order, by the command people run first.
- `vat metrics` measures `drifted evidence`, with `brain_claims` as its
  denominator. Three drifted claims out of four is a knowledge layer coming
  apart; three out of three hundred is a Tuesday. Over no claims it prints as no
  reading, like the other populations.
- `workspace/layer-unchecked` reports a layer the workspace runs that no
  workspace check ever judges. One workspace ran the knowledge layer with 53
  records awaiting promotion and nothing said so, because its checks never ran
  `vat brain check`.
- `vat ship` with no identifier judges the whole workspace: every governed
  repository committed, on the branch it ships from, and level with that branch
  on the remote. All three workspaces running vat had written their own
  `scripts/shipping-gate.sh` to ask this, two of them identical but for a marker
  string, because `vat ship <id>` needs an identifier and judges one bundle
  while a round is what anyone actually ships. The brain and the workspace root
  are judged beside the products: a round where a product went up and the
  canonical record stayed on one laptop is not closed. Open changesets are
  reported and do not fail it.
- `docs/METHODOLOGY.md` §15 names every term against the command that performs
  it, and against what it is not. Each workspace had invented its own word for
  the same acts, and a term that names no command is one two people can agree on
  while meaning different things.
- A skill is generated an adapter for Codex as well as Claude. Codex was left
  out on the assumption that it discovers a procedure through the canonical
  directory itself; two workspaces disproved it independently, each writing the
  same script to mirror `.agents/skills/` into `.codex/skills/` and wiring a
  `--check` of it into their own checks. `runtimes: [codex]` on a skill now
  means what its author meant.

### Changed

- `brain/source-revision-drift` asks whether a claim's evidence moved rather
  than whether its repository did. A claim naming the file it was read from is
  asked about that file and stays silent when it did not change; a claim that
  pinned only a repository is unchanged, because there is nothing narrower to
  ask. Counting commits to a repository's HEAD meant one workspace saw 46
  warnings from this rule alone, and a rule that fires on everything is read as
  firing on nothing.
- The drift finding's remedy names `vat brain promote <id> --reverified` with
  the source to re-read, instead of a command that could not list the record.
- `vat metrics` runs the rules online, so `lint errors` and `lint warnings` are
  the numbers `vat lint` prints. Collected offline, they skipped every rule that
  resolves a git revision: a workspace reporting 47 warnings was measured at
  nought, and the skipped rules were the ones that show the layer decaying.
- `vat fit` says `in use` for a layer the workspace already runs, and reads
  contracts from changesets naming two or more repositories and people from
  commit authors. Several signals invert on success — a workspace that
  consolidated its secrets into one credential repository reports secrets living
  in one place, below the threshold that justified consolidating them — so three
  adopted workspaces were each told to start with `vat init`.
- A pinned revision is compared the same way everywhere. `vat lint` compared by
  prefix and promotion compared exactly, so a claim written with a short hash
  read as current to one command and as moved to the other.

### Upgrading

- The first `vat lint` after upgrading reports `workspace/layer-unchecked` if
  the workspace runs the knowledge layer or a harness without checking either.
  Adding `vat brain check` and `vat harness check` to `workspace.checks` ends
  it; the rule is a warning and does not fail the run.
- A workspace that rendered its own Codex skill adapters sees
  `harness/adapter-drift` on them, because vat now generates those files itself.
  One `vat harness render` reconciles them, after which the script that was
  filling the gap can go.
- Existing claims keep reporting repository movement until they record a path.
  `vat brain promote <id> --reverified` re-pins what it was given; adding
  `--source-path` when a claim is next written is what buys the narrower
  question.

## [0.5.2] - 2026-09-03

### Added

- `graph.json` carries `schema_version` — the record contract it was written
  against — and a `content_hash` on every node, covering that record's file with
  the header included. `docs/BRAIN.md` invites a search index to read this file,
  and it said neither which contract it was written against nor which records had
  moved since the last pass, so an index had to open every record on every run.
  A status change is the edit an index can least afford to miss and it lives in
  the header, which is why the hash covers it. Line endings are normalised before
  hashing, so a checkout does not make every record look edited. Neither field
  makes the graph authoritative: it is still a projection, and the Markdown still
  wins.

### Changed

- `vat brain check` ends by naming the commands that clear the findings needing
  no judgement, and how many each clears. Every finding line already carried its
  own remedy, but the states these rules report accumulate — the workspace
  measured while `brain/terminal-unarchived` was written held forty-nine of them
  — so the reader had to count forty lines to learn that one run of
  `vat brain archive --apply` ended them. A finding in `--json` now carries the
  command in a `fix` field, as `vat lint` findings already did.
- The word limit behind `brain/record-oversized` is a constant rather than a
  field on `CheckPolicy`. It was reachable from no `vat.yaml` key, so it looked
  like a setting while being none; the finding is a warning and does not fail
  the check, so a workspace that disagrees with the number loses a line of
  output rather than a build. A real workspace needing a different limit is the
  evidence for adding the key.

### Upgrading

- The first `vat lint` after upgrading reports `brain/generated-drift` on
  `graph.json` and fails, because the file predates the two new fields. One run
  of `vat brain build` ends it, and rebuilds `CURRENT.md` at the same time, so a
  workspace whose index had also gone stale sees both findings clear together. A
  workspace running `vat lint` in CI will meet this there first.
- A record's hash covers its file, so `graph.json` moves whenever a record does,
  including for an edit that changes nothing the graph projects. A commit that
  touches a record and does not rebuild leaves `vat lint` reporting drift.

## [0.5.1] - 2026-09-03

### Fixed

- A workspace pinned below the running vat is told to widen its requirement
  rather than to upgrade. Both directions of a failed `requires.vat` gave the
  same hint, and for one of them it named the only action that cannot help:
  somebody already past the range moves further from it with every upgrade.
  Pinning a minor range is how the field is meant to be used, so 0.5.0 is
  exactly the release on which those workspaces meet this message. A constraint
  that fails at both ends — satisfiable by no version — still names the upgrade,
  because the lower bound is the reachable one.

## [0.5.0] - 2026-09-03

### Fixed

- Release tarballs no longer carry the build runner's uid and gid. `tar` had
  embedded whichever account the GitHub Actions runner happened to be, and a
  container that maps neither refuses to extract the archive — nobody who
  downloads a release is that runner. Owner and group are pinned to 0 and the
  archive is tagged `--numeric-owner`. Archives published up to and including
  v0.4.2 still carry the old ownership; this is the first release without it.
  The fix landed on main after v0.4.2 and went unrecorded until now, which is
  why a correction shipped without anybody being able to read that it had.

### Changed

- `docs/SECURITY_MODEL.md` separates what a command refuses from what a rule
  reports from what a role's contract merely states. One "control plane" label
  had covered all three, which reads as a guarantee where two of the tiers are
  a convention. The README is a landing page now, with the reference material
  it used to inline moved into `docs/`.

### Added

- `brain/terminal-unarchived` reports a superseded, revoked, or resolved record
  still sitting in the working directories. `vat brain archive` could always
  find these, but only for somebody who thought to run it, so they accumulate
  unseen — the workspace this was measured against held forty-nine terminal
  records and one archived one. The finding names `vat brain archive --apply`,
  which resolves it exactly.
- `brain/record-oversized` reports a record that has outgrown the single
  judgement it is meant to hold. The cost is not storage: query ranking
  discounts a document for length, so the record that has swallowed five
  decisions ranks below any one of them written separately. The record most in
  need of splitting was the hardest to find, and nothing said so. The limit is
  1500 words, set from measurement rather than taste — in the largest workspace
  available the median record was 189 words and the ninety-ninth percentile 938.
  Splitting is never automatic; which paragraph belongs to which record is a
  judgement about content.

Both are warnings, and both read what every existing record already carries.
Nothing on disk changes, the brain schema version is unchanged, and `vat.yaml`
gains no field, so neither can turn a build red that was green before. A
workspace that pins `requires.vat` to a minor range still has to widen it to
admit 0.5.x; that is the field working as intended, not a migration this
release introduced.

## [0.4.2] - 2026-08-28

No change to what the program does. `internal/gitx` gained two functions in
0.4.0 and 0.4.1 that were exercised only from the packages calling them, so the
package's own coverage fell below the floor this project enforces and the tree
v0.4.1 was tagged on does not pass `make cover`. The tests are direct now, and
this is the version whose tree passes every gate.

The branch worth having tested: git answers "no common ancestor" by exiting
non-zero with nothing on stderr, and reading that as a failure would turn the
answer into an error — which is what `vat sync` depends on to tell a rewritten
upstream from an ordinary divergence.

## [0.4.1] - 2026-08-28

### Fixed

- `changeset/rollback-point-missing` reports a recorded return point the
  repository no longer holds. It is the one field in a completion record that
  cannot be reconstructed — everything else can be read back off git — and a
  rewritten history left the record asserting a way back that was gone, in
  exactly the voice of one that was there. The knowledge layer has had this
  check since it existed, as `brain/source-revision-drift`; the layer whose
  whole promise is the return point did not. A repository that is not cloned is
  not reported: its absence says nothing about what its history holds.
- `vat sync` says when an upstream's history was replaced rather than calling it
  ordinary divergence. Two situations wore one state and their remedies are
  opposite: local commits to rebase or push, versus a force-pushed upstream
  where the only supported move is cloning again. The state stays `DIVERGED` —
  nothing is safe to update either way, which is what the state is for — and the
  detail now says which of the two it is.

## [0.4.0] - 2026-08-28

### Added

- `workspace.vocabulary` renames the nouns vat uses in the documents people
  read. A company that calls a bundle of repositories a "project" otherwise runs
  two vocabularies in one team: its own, and the tool's. Display only — it never
  reaches `role: brain`, the `policy.brain.*` keys, the name of a command, or a
  field in `--json` output, because `vat.yaml` is a published format other tools
  read by name. Omitting it renders exactly what omitting it rendered before.
- `source_external: true` on a knowledge record declares that its source is
  deliberately outside this workspace, so a claim about an external system can
  stop being reported without enrolling that system in the roster.
- `vat changeset status <id>` — the preflight. Verification refuses a dirty
  working tree on purpose, and adopting the harness dirties every governed
  repository at once, so a first changeset meets that refusal everywhere and the
  order to fix it in was discoverable only by running `verify` and reading the
  failures. It distinguishes uncommitted, unverified, moved, unverifiable,
  verified, and landed, prints the commits needed in enrolment order, and
  commits nothing.
- `vat brain adopt --plan` groups what adoption would find — how many records
  cannot be read, how many carry a lifecycle status this schema does not have,
  how many relations are one-sided, which projections vat did not write, which
  directories under `memory/` are shaped like a session journal — with a count,
  examples, and whether each shape is mechanical. It proposes no mapping and
  writes nothing, including the marker and the manifest.
- `vat repo list --format tsv` writes the roster as tab-separated rows with no
  header, so replacing a hand-maintained roster file does not require a JSON
  parser to read the roster that replaced it.
- `vat repo rename --origin` records the URL a repository answers to after a
  rename on the forge, and `--plan` reports every effect and writes nothing.
- `workspace.checks` and `requires.vat` are joined by a bounded `Newest
  decisions` section in the generated `CURRENT.md`, naming up to five recent
  decisions the citation ranking left out. A decision taken yesterday is cited
  by nothing yet, so ranking could only hide it, and an index that cannot show
  the newest decision gets read as stale. The ranking is now stated in the file.
- A failing check records a bounded, redacted tail of its output in the
  changeset. `detail` alone is the command's first line, which for a test runner
  is the progress bar, so a record could prove a failure and not explain it — the
  failing test had to be reconstructed from the runner's discovery order.
- A participant that declares no canonical checks is recorded as `unverifiable`
  with the reason. An empty check list meant two different things — not verified
  yet, and nothing here can be verified — and the record said neither.
- `vat doctor` names remotes a clone keeps besides origin, at OK. A repository
  renamed on the forge usually keeps the old URL so the old route still works;
  the manifest still records one identity, and vat still never rewrites a
  remote.
- `vat doctor --offline` is accepted as the default it already is. `sync` and
  `lint` both take the flag, so a script passing it everywhere failed on the one
  command that was already offline.

### Fixed

- `brain/source-repo-unknown` names a remedy that does not widen the roster. It
  stated a problem and no remedy, so the remedy people found was to enrol the
  system in `vat.yaml` — which stops the warning by making the workspace claim
  to sync, diagnose, and ship a repository nobody owns. Declaring a governed
  repository external is now an error in its own right.
- `brain/view-stale` reports a maintained view the records left behind by more
  than the review window. The generated index routes readers to `STATUS.md`,
  `ROADMAP.md` and the rest, and nothing checked them: a repository could report
  zero findings while every document its own entry point recommends had gone
  months without a revisit.
- Lock contention is recognised on Windows when the lock has already gone. Four
  writers racing on the manifest had three fail with "Access is denied" for what
  was an ordinary queue: a name in delete-pending state answers that to `stat`
  as readily as to `open`, and stops existing entirely the moment the holder's
  remove lands, so both states the rule was meant to recognise could present as
  "the lock is not there". It now asks whether the directory takes a write at
  all.
- `vat repo rename` reaches everything that names the repository. It did not
  move `policy.brain.repo`, so renaming an adopted knowledge repository produced
  a manifest that failed its own validation — impossible to complete without
  hand-editing vat.yaml, in the command that exists to avoid exactly that. It
  now also refuses a repository enrolled in an open changeset, before anything
  moves and naming the record: that record claims which revisions were proven
  together, and a rename would either break it or rewrite a claim about the
  past.

### Changed

- SPEC §5.6.1 states that extension keys in a record's front matter are
  preserved and may never influence a lifecycle judgement. Mature gap systems
  carry a human-readable progress note beside the status, and a generator that
  read "resolved" out of such a note made partially resolved gaps vanish from
  its own index.

## [0.3.0] - 2026-08-28

### Added

- `requires.vat` in `vat.yaml`: a version constraint on the tool operating the
  workspace. `version: 1` says which file format this is and nothing about which
  commands exist or what they refuse to write, so a workspace whose layout
  depends on a behaviour could not say so — the vat that would get it wrong read
  the same `version: 1`. A vat that does not satisfy the constraint refuses to
  open the workspace, naming both versions. A build whose own version cannot be
  read is never refused, and a `git describe` suffix is read as the release it
  counts from, so building from the default branch is not a refusal.
- A changeset can enrol the workspace root itself, as `.`. A contract change
  usually starts in the control plane — the manifest, a shared role, a generated
  region every repository reads — and the record described the products while
  omitting the revision that says what they were verified against, which is the
  one a rollback needs most. Its checks come from a new `workspace.checks`,
  because the root is not in `repos:` and cannot be.

### Fixed

- A projection is never written over a file vat did not produce. `vat brain
  adopt` rendered `CURRENT.md` and `graph.json` unconditionally, and the only
  question a build asked was whether the bytes matched what the records would
  render — which a file vat never wrote never does. Adopting a knowledge
  repository that had kept its own index for years destroyed it on the first
  run, which is the command's purpose reversed. Projections now carry
  provenance, a file without it is left exactly as found and reported by
  `build`, `adopt`, `doctor`, and as `brain/projection-unmanaged` in lint.
  Deliberately not drift: drift names `vat brain build` as the fix, and here
  that fix would delete the file.
- Enrolling a repository with no commits says so, rather than passing on git's
  "ambiguous argument 'HEAD'", which reads as a defect in vat.
- CI no longer cancels a run on `main`. Superseding is right on a branch, where
  only the latest commit is under review, and wrong on `main`, where every
  commit is something somebody may install. Three commits went through
  unverified on 2026-08-28 — one of them the change a release was tagged on
  minutes later — and the badge went red each time, because GitHub reports a
  cancelled run as a failed one. A badge that turns red for pushing twice
  quickly is a badge people stop reading.

## [0.2.1] - 2026-08-28

### Fixed

- `reasoning_effort` reaches the Claude adapter. It was written to Codex as
  `model_reasoning_effort` and to Claude as nothing at all, so a role stating how
  hard to think had that ignored by one of the two runtimes it targeted — the
  shape of setting this project keeps finding, deliberate to read and inert in
  effect. Claude Code spells it `effort` on a subagent, so the canonical field is
  translated per runtime exactly as the model name already is, and the value is
  passed through unvalidated for the same reason.

### Added

- CI builds at the minimum toolchain `go.mod` declares. The `go` directive stops
  the compiler accepting newer *language* features but not a call to a stdlib
  function added later, so CI on `stable` compiled code that anyone building at
  the declared minimum could not — verified with `strings.CutLast`, which builds
  on 1.27 and does not exist in 1.25. The version is read from `go.mod`, so
  raising the directive raises the check with it.
- `govulncheck` in CI. vat ships as prebuilt binaries, so a standard-library
  advisory is frozen inside every published archive: a user cannot upgrade their
  way out of one, they need a new release.
- The release workflow runs what it built. Five archives were packaged,
  checksummed, attested, and published without one of them being executed once,
  so a broken cross-compile or a renamed file inside the archive would publish
  green and be found by a user — and the Homebrew formula installs by those
  paths, so a rename there breaks `brew install` while the release still reports
  success. linux/amd64 is native to the runner; the other four cannot run there,
  so this is one smoke test rather than none.

### Changed

- `docs-writer` runs on `sonnet` and `gpt-5.6-terra` rather than the top tier
  both runtimes offer. All three of this repository's roles are read-only and
  all three declared the most capable model available, which is a setting nobody
  chose so much as never revisited. Keeping the documentation true to the code
  is enforced mechanically here — the contract tests fail the build when a rule
  table, a rule count, or a command reference falls out of step — so what is
  left to the model is prose judgement, where a mistake is visible and cheap.
  Reviewing Go against safety rules and deciding whether a convention can even
  become a rule are not: there the judgement is the deliverable and a miss
  ships, so those two stay at the top tier.
- `docs-writer` gains `reasoning_effort: high`, which it lacked while declaring
  the most capable model — a pair of settings that disagreed about how hard the
  work is. Note that this reaches Codex only: the Claude adapter carries name,
  description, and model, and nothing else.

### Removed

- The Go Report Card badge. The service was sunset after a decade and its badge
  endpoint now returns the word `retired` in place of a grade, which on a
  project's front page reads as the project being retired rather than the
  service. Its authors point to `golangci-lint` as the successor, which this
  repository's CI has run all along — so nothing was lost but the badge.

## [0.2.0] - 2026-08-28

### Fixed

- The release procedure pushed the tag with `--follow-tags`, which pushes only
  *annotated* tags. Every tag this repository has is lightweight, so the command
  moved `main`, skipped the tag in silence, and reported success — the workflow
  never triggered and nothing was published. Found by following the procedure.

### Retracted

`0.1.6` and `0.1.7`, which leaves every version before this one retracted.

Two commands running at once each read `vat.yaml` and each wrote it back whole,
so one repository silently vanished from the manifest with nothing reported — a
loss of the record this tool exists to keep. A directory inside the workspace
that is a symlink out of it satisfied every check those versions made, so
`repo add` and `lint --fix` rendered `AGENTS.md` into a repository vat does not
govern. And `vat lint --only <typo>` matched no rule, checked nothing, and
exited `0` — the flag this project's own adoption guide puts in CI, so a build
could stay green for as long as nobody looked.

`proxy.golang.org` freezes a version's content on first fetch and offers no
deletion, so retraction is the only thing that stops the toolchain offering
them. A retraction takes effect only once published in a version above the ones
it names, which is why it ships here. Naming a retracted version explicitly
still installs it; what stops is automatic selection.

### Added

- `vat harness adopt`, which moves a runtime's hand-written agent files into
  `.agents/` and generates the adapters from them. Nobody starts empty: anybody
  who would benefit from a harness that keeps one body per definition already
  has agent files, written by hand into one runtime's directory, and copying
  them across is where adoption stopped. It reports first and writes nothing
  until `--apply`. A file vat generated is skipped, and so is one whose
  canonical definition already exists — that is drift, and the canonical copy is
  the one file this tool will not overwrite. An adopted role records the runtime
  it came from and no other, because a bare `model` is honoured only by a role
  targeting one runtime, and it grants no write access, because adoption must
  not hand a definition a capability it never stated. A header key the canonical
  format has no field for is reported rather than discarded in silence, before
  `--apply` as well as after: the runtime that file was written for may well
  honour it, and rewriting somebody's file while dropping half its header is the
  quiet kind of data loss.
- `harness/adapter-orphaned`, for a generated adapter left behind by a deleted
  definition. Drift compares an adapter with the definition it came from and
  cannot see the case where there is none left to compare against: delete
  `.agents/roles/planner.md` and the Claude and Codex adapters stay, the runtime
  keeps advertising the role, and the session that opens it is told to read a
  file that is gone — while `vat harness check` reported that every contract
  matched. The rule reads the generated marker rather than the directory, so an
  agent file somebody wrote by hand is left alone. It is not fixable: the repair
  is a deletion, and the adapter may be the only remaining copy of a definition
  removed by accident.
- `vat harness skills` and `vat harness skill new`, the counterparts roles have
  had since skills existed. A format vat specifies, generates, and lints four
  ways had no command that produced one, so the only way to add a skill was to
  know the on-disk layout and write the directory by hand. `skill new` says at
  creation what lint would say on the next run: that `--runtimes codex` selects
  an adapter which does not exist, and that a skill with no description is one
  no runtime can offer. The description is left empty rather than filled with a
  placeholder, because an invented one would satisfy `harness/skill-metadata`
  while telling the runtime nothing.
- `vat init` seeds two procedures, `before-cross-repo-work` and
  `consult-the-brain-first`. A workspace arrived with contracts and no
  procedures: the generated `AGENTS.md` states boundaries, and when to open a
  changeset or consult the knowledge layer is a sequence rather than a boundary.
  Both seeds describe vat's own command sequences and nothing else, because a
  procedure vat writes once and never maintains is the second source of truth
  this tool exists to remove — and a test holds every command they name to
  resolving in the command tree, matched whole rather than by prefix. A seeded
  file is canonical from the moment it lands: an existing one is never
  rewritten, and removing one is without consequence. Both are specified in
  `docs/SPEC.md` and both are tested.
- The generated workspace contract points at where procedures live. It named
  the boundary, the precedence order, the trust tiers, and the commands, and
  never said that procedures exist — so an agent knew what it may not do and
  nothing about how a job is done, which is the gap the skills half of the
  harness was built to close. A pointer, never the steps: the root file is
  always in context and has a byte budget, and a procedure copied into it is
  both a second copy to drift and a paragraph every session pays for whether or
  not the job ever comes up.
- vat's own first three skills, under `.agents/skills/`. The tool generated
  skill adapters, linted them four ways, and specified them normatively while
  keeping none of its own, which is a poor argument from a tool whose whole
  claim is that a contract nobody uses drifts. `add-a-lint-rule` and
  `change-a-command-contract` were conditional prose in `AGENTS.md`;
  `cut-a-release` was written down nowhere and carries the fact that costs most
  to rediscover — a published tag is frozen, because the Go module proxy caches
  a version on first fetch, so a bad release ships as the next patch rather than
  as a moved tag.
- `harness/runtime-unknown`, for a `runtimes:` value no adapter is generated
  for. A typo produced silence: no adapter meant no drift, the description was
  present so role-metadata passed, and a bare model bound to nothing so
  model-ambiguous passed. The definition sat on disk, inert, while every
  diagnostic reported the harness healthy.
- `docs/SPEC.md`, the file formats stated normatively, so that reading a vat
  workspace does not require being vat. A knowledge layer whose whole claim is
  that it outlives the tool that wrote it has to be implementable by somebody
  else, and until now the contract lived in Go structs and in prose that
  described a program rather than specifying a format. Tests compare its
  enumerations — roles, record statuses, claim kinds, changeset statuses, schema
  versions — against the packages that own them, because a specification nobody
  checks is a description of a program that used to exist.
- `vat ship`, which judges whether a changeset's verified revisions have
  actually landed on the branch each repository ships from. Verifying proves the
  combination works; it says nothing about whether those revisions ever reached
  anybody else, and a workspace that only asks the first question accumulates
  changesets closed on work still sitting on a branch. The gate is
  `merge-base --is-ancestor` and deliberately nothing more: a pull request is a
  forge's own idea, gating on one would buy a dependency and tie the record to a
  vendor, and an open pull request is precisely the state of not having landed.
  A review URL is recorded beside the revision as evidence and is never the
  gate. `vat changeset close` now refuses a changeset that has not landed, and
  `changeset/closed-unlanded` reports the gap when `--force` waives it, so a
  waiver stays visible instead of becoming indistinguishable from a change that
  shipped.
- Skill adapters. `.agents/skills/<name>/SKILL.md` is canonical and
  `vat harness render` generates the per-runtime pointer, the same way it
  already did for roles. `ClaudeSkillDir` and `SkillsDir` had been declared
  since the first release and used by nothing: the layer was designed and never
  wired up, so a workspace keeping skills had to maintain every copy by hand —
  which is the drift the harness exists to prevent. `harness/skill-metadata`
  reports a skill no runtime can advertise.
- `models:` on a role, mapping each runtime to the model it should use, and
  `harness/model-ambiguous` for a role that names one model for several. A model
  name lives in a vendor's namespace, and vat was writing `model = "opus"` into
  Codex TOML files — a name Codex cannot resolve — from the very tool whose job
  is to stop one role behaving differently per runtime. A bare `model` is now
  honoured only when the role targets a single runtime, because writing a name a
  runtime has never heard of is worse than writing nothing.
- A schema version in the brain marker, and `brain/schema-newer`. A knowledge
  layer whose whole claim is that it outlives the tool that wrote it will
  eventually be handed to an older tool; reading it quietly and reporting it
  clean is the worst available outcome, because the records look sound while
  half of what governs them is invisible. `docs/BRAIN.md` now documents the
  on-disk contract another tool may rely on.
- A `recovery` section in `vat doctor`, answering the one question a backup
  exists to answer: if this machine stopped working now, what would be gone. For
  a git repository that has a precise form — does its history exist anywhere but
  here — and unpushed commits and stashes are the two states where the answer is
  no. `vat` takes no backups and will not: where an archive goes and who holds
  the key are organisational facts it owns none of, and writing outside the
  workspace root is the boundary everything else rests on.
- `brain/unreferenced`, for a scaffolded brain the manifest never adopted.
  `brain/not-initialised` fires only for a repository already declared as the
  brain, so a complete brain layout that no `vat brain` command could reach was
  reported by nothing at all.
- A test that renders vat's own role adapters and compares them with what is
  committed. vat generates the contracts it asks every other workspace to
  generate, and until now nothing checked that its own were in step — which is
  exactly how the Codex model name survived to a release.

- `brain.RuleNames()`, `vat brain check --list`, and `--only`, with the rule
  table in BRAIN.md. `vat brain check` reported twenty-four rules and two of
  them were named in any document; the other twenty-two had gone undocumented
  since the first release, because nothing held the list and nothing compared it
  with what the code reports. Two tests now do: one reads the package's own
  source and fails on a rule the list omits, the other fails when the table and
  the list disagree. This is the guarantee `vat lint` already had, and the
  reason AGENTS.md gives for it applied here the whole time.
- `vat brain quarantine`, `revoke`, and `resolve`. These three states carried
  check rules and review-queue weights from the first release and had no
  command, so reaching one meant hand-editing the YAML of the record whose
  trustworthiness was already in doubt. A quarantine or a revocation must state
  a reason; `resolved` is refused for anything that is not a gap; and an end
  state is never reopened, by these commands or by `promote`.
- `vat brain archive`, which moves superseded, revoked, and resolved records
  into `archive/`. `history/` and `archive/` were created by `init` and written
  to by nothing, so terminal records stayed in the working directories forever.
  Two things depended on that separation: an entry point cannot be a fixed-size
  place to start while it lists every record ever written, and an external search
  index cannot cheaply exclude withdrawn claims that sit in the same directory as
  the current ones. Nothing is deleted, an archived record is still loaded so its
  supersession chain is still checked from both ends, and the relative links
  inside a moved record are repointed.
- `brain/record-malformed`, reported for a file that cannot be read as a record.
  Previously one unparseable header — a merge conflict marker is the common
  case — aborted the whole load and took `check`, `query`, `sweep`, `build`,
  `doctor`, and `lint` down together, so the layer said nothing at all about the
  records that were fine.
- `brain/record-secret-suspected`, reported for a record that appears to carry a
  credential. "A record holds no secret" was the one rule in this layer with
  nothing checking it, which by this project's first rule makes it not a rule.
  The finding names the line and the kind of credential and never the value.
- `vat brain promote --reverified`, and the refusal that makes it necessary.

- Two lint rules that audit the state a workspace is already in, rather than the
  invocation that creates it. `repo/credential-in-remote` reports a token left in
  a clone's `.git/config` — the state v0.1.5 produced, and one the remote
  comparison cannot see because it strips userinfo before comparing, so a
  token-bearing remote matched the plain manifest origin exactly and nothing
  reported it. `repo/outside-workspace` reports a governed directory that
  resolves, through a symlink, outside the root — the class v0.1.2 through
  v0.1.4 produced, previously diagnosed as "exists but holds no git repository".
  Neither is repairable: `vat` does not rewrite a remote, and where a repository
  lives is a decision.
- `make cover` fails below `COVERAGE_MIN` (80) instead of only printing the
  figure, and CI runs that target so the threshold lives in one place.

### Changed

- `make cover` gates each package as well as the total. The total alone was
  hiding what it was meant to expose: at 80.5% overall, the three packages
  holding nearly all the logic were each below the stated line, floated there by
  small pure packages scoring in the nineties. An average over unequal packages
  is not a floor. The per-package minimum is set below where every package
  stands today, because it is a ratchet against sliding rather than a target to
  grind toward.

- `vat brain promote` no longer moves a claim's observation date forward on
  request alone. When the owning repository is still at the revision the claim
  was pinned to, nothing about the evidence has changed and the date moves
  freely; when it has moved, or vat cannot read the repository, the date only
  moves with `--reverified`, which re-pins `source_ref` to the revision the
  reviewer actually read. Stamping "observed today" without re-reading anything
  turned a four-hundred-day-old sentence into a verified one with a single
  keystroke. `promote` also refuses to revive a terminal record, and requires
  `--reviewer` when `policy.gates.brain_promote` is `manual`.
- `vat brain supersede` leaves the replacement `provisional` when
  `policy.brain.require_promotion_gate` is set. Promoting it on the way past was
  the one path by which a record became canonical without anyone reviewing it —
  the gate the policy declared, unenforced.
- `CURRENT.md` lists at most fifteen records per section and then says how many
  remain and where they are. It was documented as a fixed-size entry point and
  grew a row per record forever; the fifteen kept are the ones most cited, the
  same measure the review queue uses to decide what costs most to ignore.
  Truncating by identifier would have kept whatever was written first.
- `vat brain query` discounts document length when ranking. Counting raw
  occurrences is arithmetic rather than relevance: a long record repeating one
  query word out-scored a short record that answered all three, and the long
  record is usually the sprawling one nobody has split up yet.
- `vat brain new memory` opens with the headings a reusable observation needs —
  trigger, lesson, evidence, scope, reuse condition — instead of a blank prompt
  that invited a session summary. They are a convention, not a schema: a field
  becomes checked here only once there is a rule worth enforcing on it.
- `vat doctor` and `vat metrics` count the working set rather than every record
  that has ever existed, and `doctor` reports records it could not read.
- The containment check both the commands and the new lint rule depend on moved
  to `workspace.Contains`, so an entry-point guard and an audit cannot disagree
  about what "inside the workspace" means.

### Removed

- `gitx.SetRemoteURL`. Nothing called it, and what it did is the one operation
  this tool promises never to perform: rewriting a remote turns a possible
  supply-chain problem into a silent redirection of every future fetch. A
  guarantee is worth more as a missing capability than as a discipline, and this
  one was sitting in the package one merge away from having a caller.
- `workspace.OpenCurrent` and `brain.MemoryMonths`, which nothing called. These
  are `internal` packages, so no consumer outside this module can exist and an
  uncalled exported function has no possible user.

### Fixed

- Brain record and evidence identifiers are held to the same rule, from the same
  definition. Both become filenames, so a knowledge layer carrying `con` or
  `D-0001.` is one only its author can check out — the opposite of what a layer
  whose whole claim is that it outlives the tool exists to be. The definition
  moved to `internal/fsx`, which every package that joins a name to a path
  already imports, because `internal/brain` deliberately imports neither
  `manifest` nor `gitx` and that seam outranks putting the rule where the first
  caller happened to be.
- Two role or skill definitions whose names differ only in case are refused at
  load. They are one file on macOS and on Windows, so a pair authored on Linux
  reaches a colleague's checkout as one silently overwriting the other, and the
  filesystem noticing is a coincidence of where the definition was typed rather
  than a rule anybody can rely on.
- A name that cannot become a directory on Windows is refused on every
  platform: the device names `con`, `prn`, `aux`, `nul`, `com0`–`com9`,
  `lpt0`–`lpt9` — with or without an extension, because Windows matches the
  device before the first dot — and any name ending in `.` or a space, which
  Windows strips silently so the directory is not the one the manifest names.
  Role and skill names are held to the same rule from the same definition:
  `.claude/agents/con.md` cannot exist there either, and the definition is
  committed for everybody. vat ships Windows binaries and runs Windows CI, so a
  workspace that only its author can clone is a defect and not a preference.
- `vat repo add` and `vat repo adopt` validate the name before doing anything,
  rather than reaching the same check through Save and reporting "vat.yaml is
  invalid" for a command that was called wrong. `vat repo new` has asked first
  since a name that escaped the workspace left files behind.
- A role or skill refusal says which rule was broken. Reporting "use letters,
  digits, '-', and '_' only" for the name `con` tells somebody their name
  violates a rule it satisfies, and leaves them retyping it.
- Two repositories whose directories differ only in case are refused. On macOS
  and on Windows they are one directory, so both manifest entries governed the
  same tree: `vat status` counted two, every rule fired twice, the generated
  `AGENTS.md` was written twice with different names so one was always drifted,
  and `vat repo remove --delete` on either would have taken the other's working
  tree with it. `vat repo new Payments` beside an existing `payments` advised
  `vat repo adopt Payments`, which is exactly how a workspace reached that
  state. Refused on every platform, because a manifest that validates on the
  author's Linux box and destroys a colleague's checkout on macOS is not the
  shared truth a workspace is built on — and `new`, `add`, and `adopt` all say
  so before building anything, rather than failing validation afterwards.
- The scan for abandoned adapters read every file under a runtime directory in
  full. A skill directory holds references and scripts beside its procedure, so
  a large asset was read end to end on every lint to decide it was not a
  generated pointer; the marker is in the first lines by construction.
- `.claude/agents/<name>.md` carried no "generated" marker while the Codex
  adapter and the Claude skill adapter both did, which left the file people open
  most often as the only generated file that never said it was generated — and
  left it invisible to the rule above.
- The self-contract test kept vat's own **role** adapters in step with their
  definitions and did not do the same for skills. vat has no `vat.yaml` and runs
  no lint on itself, so that test is the only thing standing where every other
  workspace has `vat lint`, and a skill adapter could have drifted from its
  canonical procedure with the suite green. It now also makes the two checks
  `harness/skill-metadata` and `harness/runtime-unknown` would make elsewhere: a
  skill with no description, and one that renders no adapter at all.
- The three roles this repository defines and the three skills it now defines
  did not know about each other, so `rule-designer` decided whether a rule
  should exist while the steps for building one sat in a skill it never named.
  A role is who is running and a skill is how a job is done; the pairs that
  overlap now point at each other.
- Four of the eight rules `AGENTS.md` says this code holds itself to are checked
  against the source: never silently modify a working tree, never rewrite a
  remote, every write is atomic, and the seam that keeps `internal/brain` clear
  of `manifest` and `gitx`. The file calls breaking one a defect regardless of
  what the change achieves, and the tool exists because a rule only written down
  is a hope. They were hopes.
- The generated workspace contract stays inside the byte budget its own lint
  rule enforces. A workspace of 120 repositories rendered 15,195 bytes and
  tripped `harness/workspace-oversized` — every byte of it written by vat, none
  of it removable, and `vat lint --fix` could not help. A rule that fires on a
  correct workspace is a rule that gets turned off, and this one guards the
  thing that matters most: past the budget a runtime stops loading the
  per-repository contracts below it. The roster now lists what fits and says how
  many it did not, because an agent handed a partial list and no count concludes
  it is the whole one.
- A manifest is never silently overwritten by a command that did not see the
  change it lands on. Eight `vat repo add` calls started together left a
  manifest holding two of them and reported eight successes: each read the whole
  file, added its entry to what it had read, and wrote the whole file back, so
  six additions were overwritten by commands that had never seen them. Silently
  losing work is the one outcome this tool exists to prevent, and it was doing
  it to its own manifest. The six are refused and told to re-run now — merging
  would be a guess about whether the other change belongs beside this one, and a
  state that cannot be resolved safely is reported. Sequential use is unchanged;
  the lock is held for one read and one write, so a clone or a commit elsewhere
  in a command never blocks anybody, and one left behind by something that died
  inside that window is taken after a minute rather than locking the workspace
  until somebody knows to delete a file.
- A filesystem error is reported with its path once. Twenty places wrapped an
  error that already carried the path with the path again, and two layers doing
  it printed it three times: a directory where a `SKILL.md` belongs reported
  `.agents/skills/weird/SKILL.md: read .agents/skills/weird/SKILL.md: read
  .agents/skills/weird/SKILL.md: is a directory`. That is the first thing
  somebody reads when their workspace is in a state they did not expect, and a
  message that cannot say a path once does not invite reading the rest. A source
  check keeps it from coming back.
- Internal links in the documentation are checked against the headings they
  point at. There is no build step over this Markdown, so an anchor that
  resolves to nothing sends a reader to the top of the page and looks like the
  page is broken, and nothing else would ever say.
- The architecture map in `AGENTS.md` is checked against the packages that
  exist, in both directions. It is the first thing that file tells a session to
  read, and it was a claim about the codebase that nothing verified: a package
  missing from it sends every session looking in the wrong place, and a line
  naming a package that was deleted sends them looking for nothing at all.
- Every sample of the `vat sync` summary is held to naming the buckets the code
  prints. Changing a summary line silently invalidates every sample of it, and
  the samples are what a reader takes as evidence the page describes the real
  thing — the buckets are checked and not the numbers, because the numbers
  belong to a scenario and asserting those would fail for reasons nobody should
  have to fix.
- The README and the adoption guide say how a colleague gets the workspace.
  `git clone` and then `vat sync` reconstructs every repository the manifest
  names, on the branch it records, with the contracts already in place — the
  single most common question a multi-repository tool is asked, and it was
  answered nowhere.
- The README's own `vat init` transcript showed a run that no longer happens.
  The guard added for the demo covered the recording alone, so the sample twenty
  lines below it went stale for exactly as long as nobody read it; every file
  carrying an init transcript is held to it now.
- The demo at the top of the README showed a `vat init` that no longer happens.
  Its own comment says to regenerate it after changing any of the output it
  shows, and nothing checked that — in the one asset a reader takes as evidence
  the tool does what the page claims. A contract test now holds it to naming
  every file `vat init` writes unconditionally, the seeded procedures included.
- The reference states which stream carries what, and a test walks every
  command to hold it: stdout is the data, so `vat … --json | jq` is safe on
  every path, and a command that refuses its invocation writes nothing there.
- Guidance printed beside a failure goes to stderr, not stdout. The `usage:`
  line and "Run `vat init` here" were written to the data stream: under `--json`
  a consumer piping stdout into a parser got a syntax error while the real
  reason sat on stderr where nothing was looking, and `vat ... > out.json` wrote
  the usage line into the file. `Hint` stays on stdout — it is what a command
  says after succeeding.
- The CI and release workflows use current actions. Every one was several
  majors behind and three pinned a Node 20 runtime the runners have already
  begun forcing onto Node 24. `softprops/action-gh-release` is held at v2 on
  purpose: it is the step that creates the release, nothing short of an actual
  tag proves a change to it, and a published tag can never be moved.
- CI refuses a commit whose author or committer address cannot route. Two
  reached `main` as `t <t@e>` — a shell that had exported `GIT_COMMITTER_EMAIL`
  to build a throwaway git fixture went on to commit here, and the environment
  beats `git config`. Nothing caught it until a person read the contributor
  list, and the repair was a history rewrite and a force push. The only test is
  a domain with a dot in it, so it needs no list of who may commit.
- `make check` vets for every platform CI builds on, not only the one it runs
  on. CI builds on three operating systems and `check` ran the suite on one, so
  `check` could pass on a change CI then rejected — the hole the lint target
  already described, one layer down. It costs about three seconds and catches an
  API that does not exist elsewhere; it runs no test, so `AGENTS.md` and
  `CONTRIBUTING.md` now say plainly what it cannot prove.
- Contention on the manifest lock is decided by whether the lock file is there,
  not by the errno. Windows reports a name in delete-pending state — the instant
  between one holder releasing and the next acquiring — as a permission error
  rather than as "already exists", so an ordinary race between two vat commands
  surfaced as `Access is denied` and stopped the write. A real permission
  problem, where no lock file exists, stays a real error.
- `vat lint` and `vat harness adopt` align every message to the widest subject
  in the report. A single status line pads to a fixed width because it sees one
  line at a time, so any finding whose rule and subject ran past it pushed its
  own message out of line — which is most findings, in the command that runs
  most often and whose output exists to be scanned down a column. Every subject
  in an adoption report is a path, so that one was ragged by construction.
- The README's brain walkthrough showed a record it had just created as
  `active`, and showed superseding leaving its replacement `active`. Both
  contradict the promotion gate the surrounding prose is written to explain, and
  the second advertises the behaviour `Supersede` went out of its way to remove:
  the one path to a citable record nobody reviewed. A guard now reads the id the
  walkthrough creates and refuses to see it called active before the walkthrough
  shows something promote it.
- `vat metrics` prints `—` for a measurement with nothing to measure. A median
  over no claims read as "0 days since the typical claim was verified" and a
  rate over no checks read as "0% failed" — the most flattering possible reading
  of a workspace that has verified nothing, in the numbers somebody quotes to
  justify the tool. `--json` gains `claims_measured` and `checks_recorded` so a
  consumer can tell an empty population from a genuine zero.
- `vat brain check` reports a record whose date cannot be read
  (`brain/date-unreadable`). `brain/claim-stale` and `brain/review-overdue` both
  ask the record how old it is and skip it when it cannot say, so one unreadable
  line exempted a record from both — the two rules that stop this layer filling
  with statements nobody has re-checked. An honest old record was reported and
  the unreadable one was silent.
- An `opened_at` a changeset record cannot be read as a date is reported. The age
  is computed by parsing it, and a parse failure returned zero — which reads as
  "opened today" and hid the record from `changeset/open-too-long`, the rule
  that finds cross-repo work somebody abandoned. One malformed line was enough,
  and so was an ISO timestamp, which the published schema did not forbid. The
  schema now pins the shape and SPEC §6 states it.
- A `vat.yaml` with no `version:` is refused instead of silently read as
  version 1. SPEC §4 lists the key as required and the published schema puts it
  in `required` with `minimum: 1`, so anyone validating a manifest against vat's
  own schema got a different answer from vat — out of a contract other tools
  build against. A test now drives every key the schema calls required through
  the validator.
- `vat lint` reports a submodule a repository declares but has never checked out
  (`repo/submodule-uninitialised`). vat clones without recursing, so the
  directory is empty, every build reads it as a missing dependency, and until now
  `vat sync` reported `CURRENT` and `vat status` reported clean while the
  canonical checks failed for a reason nothing in the tool named.
- Every command that renders a repository's `AGENTS.md` says to commit it, once,
  and stop once it is. The per-repository contract is the working permit for a
  session opened inside that repository alone, so it only works once it travels
  with the clone — and nothing anywhere said so, in the output or in the
  reference, while `harness/repo-missing` and `changeset verify` both depended
  on it. `vat lint --fix` is the command the tool itself advises for that
  finding, so it is the most travelled path to a rendered contract.
- `vat changeset verify` names the files that make a working tree dirty instead
  of only announcing that one is. The answer on a fresh workspace is the
  `AGENTS.md` vat rendered, and the refusal said nothing that would let anyone
  reach that conclusion.
- `vat status` separates `untracked` from `dirty`, and `vat doctor` no longer
  warns about untracked files. Three commands read the same working tree, so on
  a freshly enrolled repository they gave three answers: sync said `CURRENT`,
  status said `dirty`, doctor warned "uncommitted changes" — about the AGENTS.md
  vat had rendered. `--json` gains an `untracked` field, and `dirty` now means
  tracked files differing from HEAD or the index.
- Untracked files alone no longer make `vat sync` report `DIRTY`. Rendering the
  per-repository contract leaves an untracked `AGENTS.md` behind, so the very
  first sync of a new workspace reported every repository as dirty and advanced
  nothing — the whole first-run loop, blocked by a file vat had just written. A
  fast-forward cannot destroy an untracked file: git refuses the merge and
  errors, which sync reports. The commands that delete or move a tree still
  count untracked files, because there the untracked file is what is at risk.
- `vat repo add` refuses a directory that resolves outside the workspace, and
  the harness render writes nothing through one. A symlink inside the workspace
  pointing out of it satisfies every string comparison vat makes about the path.
  `repo new`, `repo adopt`, and `repo rename` already resolved the link; `repo
  add` reached an existing directory and rendered a contract into it, and
  `vat lint --fix` rendered through the same link in the run that reported it as
  the hazard.
- `vat lint` reports a duplicated managed region in `.gitignore`
  (`workspace/ignore-region-duplicated`). The same exposure `harness/region-duplicated`
  covers for `AGENTS.md` is worse here, because the last matching pattern in a
  `.gitignore` decides: vat maintains the first region and never looks past it,
  so a frozen second copy overrides it. `vat repo remove` reported success,
  dropped the directory from the region it maintains, and the abandoned copy
  below kept that tree invisible to git — against a command whose whole purpose
  is checking that no work is lost.
- `vat sync --dry-run` summarises the plan rather than an outcome. A repository
  it would clone was counted as "already current", which says the opposite of
  what the row means, in the line somebody reads to decide whether to run it for
  real.
- The summary under `vat sync` counted what advanced, what was left alone, and
  what needed attention, and nothing else — so a workspace where every
  repository was already current printed three zeros under a table of rows. A
  summary whose numbers do not add up to the table it sits under is the state
  this tool reports in other people's workspaces, and it read that way exactly
  when the run had gone perfectly.
- `vat exec` stated the outcome twice, as a summary and as an error line
  restating it inversely, both on the same stream. The rows above already name
  every failure and the exit code carries the verdict.
- `vat lint --only <typo>` and `vat brain check --only <typo>` reported "0 rules
  checked, nothing to report" and exited 0. `vat lint --only harness` in CI is
  what this project's own adoption guide recommends, so a mistyped selector
  bought a green build that checked nothing for as long as nobody looked — the
  exact failure this tool exists to prevent, committed by the tool. The match is
  a substring on purpose, so selecting a family still works; a value matching no
  rule at all is refused and told where the real names are.
- `vat sync` reported the branch the manifest declares rather than the one the
  repository is on, for a repository with no remote and for a fresh clone. That
  made this table and `vat status` disagree about the same repository at the
  same moment, and the row that was wrong is the one somebody would have used to
  conclude the manifest was right. A clone lands on the remote's own HEAD, which
  is not always what the manifest names.
- `vat status` and `vat sync` name an operation git was left part of the way
  through — a merge, rebase, cherry-pick, revert, or bisect. Every one of those
  leaves an ordinary dirty tree, and reporting it as only that invites the
  obvious reaction: commit the changes to clear the way. What gets committed is
  a file full of conflict markers, or a rebase abandoned halfway. `vat status`
  says it in the note and in `interrupted` under `--json`; `vat sync` says it in
  the detail beside `DIRTY`.
- `NO_REMOTE`, for a repository neither the clone nor the manifest names a
  remote for. `vat repo new --no-remote` produces exactly that, and `vat init
  --adopt` records it for any repository git has no origin for — and both
  `vat sync` and `vat doctor` then compared the placeholder they had written
  against the empty string git reports and called it a remote mismatch, which
  means something specific and dangerous. Every run failed forever, over a value
  vat wrote itself. `vat lint` had drawn the distinction from the start and said
  in a comment why. A clone that has lost the remote its manifest names is still
  reported: nobody can sync it, and the manifest says they should be able to.
- The `local:` convention had one definition per package that used it. It has
  one now, so reading it cannot drift from writing it.
- `repo/remote-missing` handed the placeholder back as a URL, so following its
  fix line created a remote that can never be fetched — the state the rule was
  reporting.
- `vat sync` counted no repository at all for a state it reported and left alone
  on purpose.
- `vat changeset verify` counted every condition that stops a repository being
  entered — no canonical checks, a dirty working tree, a clone that is not
  there, a participant no longer in the manifest — as a failed check, and
  summarised them as "N check(s) failed; recorded against the revisions they ran
  on" when nothing had run. That phrase is the evidentiary claim the whole
  record rests on, so a summary that makes it about checks which never executed
  is not a wording problem. A check that ran and failed is counted apart from a
  repository nothing could be run in; the specific reason stays beside each one.
- `vat changeset show` reported "1 checks passed".
- Every count this tool prints reads correctly at one. `vat doctor` said "1
  file(s) look like unencrypted secrets", "1 repositories, 0 archived", and "1
  commits exist only on this machine" — the last in the recovery section, which
  is the most alarming thing it prints; `vat harness render` said "1 files
  updated"; `vat brain adopt` said "1 records need attention". A report that
  cannot count to one is a report people stop reading closely, and the whole
  value of these sections is that somebody reads them closely enough to act.
- `vat doctor` could be made to certify a knowledge layer that does not exist,
  by following its own advice. On a repository declared as the brain and never
  initialised — the state every workspace with a directory called `brain` starts
  in — it reported an empty review queue and the projections as "out of date",
  and pointed at `vat brain build`. Running that wrote an index into a directory
  with no marker and no records, after which doctor reported the whole section
  healthy while `vat lint` still called it uninitialised. Two commands described
  one state differently and only one of them was right.
- Every `vat brain` command checked that the brain directory existed and never
  that it was a brain. The refusal now lives where all ten pass through.
- `vat brain adopt` reported "adopted as the brain repository" and left the
  directory without the marker, so `vat lint` answered "run vat brain init"
  about the repository just adopted. It writes the marker now, and builds the
  projections whose absence that marker turns into drift — and nothing else,
  because the command's whole promise is that an existing repository is brought
  under the rules gradually rather than scaffolded in one pass.
- The `.gitignore` managed region announced "Every repository below is an
  independent git repository" and then listed none, in a workspace that governs
  none. That text is committed into the repository of everybody adopting the
  harness on its own, where it reads as a defect in the generated file rather
  than as the state it describes.
- A workspace whose files a checkout rewrote is driven end to end, because four
  packages each answered the drift question and one of them getting it wrong was
  enough to keep the workspace permanently red.
- Drift is decided on content, not on line endings. Under git's default
  `core.autocrlf` on Windows every generated file comes back with CRLF, so a
  byte comparison reported the workspace contract, every repository contract,
  and every runtime adapter as drifted — on every run, on files nobody had
  touched. `vat lint --fix` rewrote them with LF, git converted them straight
  back, and the findings returned; the region repair also spliced an LF region
  into a CRLF document and left a file holding both. This repository pins its
  own tree in `.gitattributes` and its self-contract test already normalised for
  exactly this reason. A user's workspace has no such file, and the product did
  not. The knowledge layer's projections and the `.gitignore` managed region had
  the same comparison and the same outcome: `vat brain check` permanently red,
  `vat brain build` rewriting both files every run, and every command that
  touches the manifest reporting ".gitignore updated" on a file nobody had
  changed.
- A description cannot break the roster it is rendered into. The generated
  contract's table is what tells a session which repository owns what and which
  branch it ships from, and a description carrying a pipe split the row into six
  cells — so the branch column showed the tail of somebody's sentence and an
  agent reading it was told the wrong branch. A newline split the row across two
  lines and ended the table there. The trust table, whose cells come from lists a
  user edits, had the same hole in the row that states what untrusted content may
  do.
- A generated adapter's front matter survives whatever a description contains.
  Quoting without escaping produced `description: "a back\slash"`, and `\s` is
  not a YAML escape — the header did not parse, so the role was invisible to the
  runtime it was generated for. A newline folded to a space and a leading space
  was eaten, both silently. vat never noticed any of it: nothing reads an adapter
  back except a comparison against the string it just rendered, which agreed with
  itself. The Codex adapter had escaped correctly all along.
- A file saved with a UTF-8 byte order mark is read. The mark sits in front of
  the opening delimiter, so the header stopped being one — and nothing errored:
  the whole file became body, every declared field was lost, and a role that
  plainly carried a description was then reported as having none, sending
  somebody to fix a file that was already right. Roles, skills, and brain
  records all arrive through the one function that now strips it.
- `repo/nested`, for a governed repository inside another that does not exclude
  it. That is the harm `workspace/gitignore-drift` names, one level down: a
  commit in the outer repository swallows the inner one's whole tree and
  duplicates its history, and the outer one reads as permanently dirty until it
  does. The rule guarded the workspace root and nothing guarded this. Reported
  only when the outer repository does not already exclude it — asked of git
  rather than by reading a file, because the answer depends on every ignore file
  above it and on the user's own configuration.
- `harness/region-duplicated`, for a contract carrying more than one generated
  region. vat maintains the first and never looks at the rest: they keep
  whatever they hold, marked as generated, and every session loads them as
  though vat wrote them that morning — the failure this whole layer exists to
  prevent, inside the file that prevents it. Not repairable, because which of
  the two is the real one is a judgement and the abandoned one may be the only
  copy of something somebody wrote. Reported for the workspace contract and for
  every repository contract, which carry the identical structure and are where a
  session actually opens.
- `brain/schema-newer` is reported by `vat lint` and not only by `vat brain
  check`. The knowledge layer refuses to judge a brain written against a newer
  schema, for the reason its own comment gives — "the records would look clean
  because half of what governs them was invisible" — and lint read exactly that
  brain silently and certified it, in the command this project's adoption guide
  puts in CI.
- `vat changeset list` marks a closure that waived the landing gate. One closed
  with `--force` sat in the table beside changesets whose revisions were
  verified and observed on the branches they ship from, reading exactly alike —
  and which of the two it is is the whole of what the record says. `vat lint`
  reported it and `vat changeset show` revealed it; the table a person scans did
  not.
- An evidence packet listed the same canonical check once per repository that
  declares it, so a briefing for two repositories running `make check` said
  "make check" twice and told a worker nothing the scope line above had not. The
  packet records what will be run; the scope records where.
- `vat repo add --path ../outside` reached its check through Save and answered
  "vat.yaml is invalid" with exit 1 — "found errors" — for an argument that was
  simply mistyped, where a command called wrong is 2 and CI branches on the
  difference. Asked before anything is written, as the name check already is.
- An unknown flag is reported as a flag. `vat --nope status` answered "unknown
  command" and offered to suggest a verb, which sends somebody looking through
  the command list for something they never typed.
- `ssh://git@github.com/acme/x.git` is accepted. It is the SSH URL every forge
  publishes and `git` there is the login name, not a credential — and the
  scp-like form meaning exactly the same thing was accepted all along. Worse
  than the refusal: `vat repo adopt` strips userinfo rather than refusing, so
  adopting a repository cloned over SSH recorded an origin with the login name
  removed, and that URL does not authenticate. A password is still a credential
  whatever the scheme, and userinfo over http still is, because that is how a
  token is carried. `vat repo adopt` keeps the login and still strips the token,
  which are two different jobs that had been sharing one helper with the
  comparison that decides whether two spellings name the same repository — where
  the login is noise, and here it is the point.
- An origin or a branch beginning with `-` is refused. git reads such a value as
  an option wherever the call has no `--` in front of it, and the manifest that
  carries it is committed and reaches every colleague's machine. Refused where it
  enters rather than defended at each of a dozen call sites, and `git clone` now
  passes `--` as the second line of that.
- The entry point is covered. It was the one package `make cover` reported as
  not measured, and it decides the two things every invocation depends on: the
  exit code, and what happens to in-flight work when somebody presses Ctrl-C.
  Both had been fixed once by hand — the signal path by sending SIGINT to a
  running command rather than by reading the code — and neither was held to
  anything afterwards. Built and run for real, because what is under test is the
  process, with the wiring exercised in process as well so the lines are counted.
- Nothing writes to the terminal around the printer, which is where a control
  character stops being executed and starts being shown. A source check holds it
  there.
- Nothing vat prints can act on the terminal. The contract this tool generates
  says untrusted content is data and never instruction, and a terminal escape is
  an instruction to the terminal — while almost everything vat prints came out of
  a file somebody else may write: a record in the knowledge repository, a
  description in a manifest, a remote read back from `.git/config`, the text of a
  definition that would not parse. A record committed by anybody with access to
  the knowledge repository could erase the lines vat had just printed and write
  its own. Control characters are shown in caret notation rather than executed,
  and rather than dropped, so an attempt is visible instead of tidied away; the
  colour vat adds is applied around those values and never through them.
- A value carrying a newline no longer breaks the row it sits in. Every table
  and status line here is laid out in columns, and the values are free text
  somebody typed — a description, an objective, a record title — so one newline
  put the rest of the row on the next line and lost every column after it, in
  `vat harness roles`, `vat repo list`, `vat changeset list`, and the rest.
- A record title carrying a newline is refused. It becomes the record's H1,
  which is one line by construction: the first line was kept as the heading and
  the rest left sitting in the body as prose — half a title, silently, in the
  file the knowledge layer exists to make trustworthy.
- Tables align by what the terminal shows rather than by rune count. A wide
  character occupies two cells, so a Korean group name or a Japanese description
  shifted every column after it by one cell per character — in the output this
  tool prints most: `vat repo list`, `vat status`, `vat harness skills`,
  `vat changeset list`. The width table is written out here rather than taken
  from a dependency, because the dependency count is one and that is a security
  property.
- Every command shown in the documentation is checked against the command tree.
  The reference was already held to it; every other document showing one was
  not, so a renamed or removed command could sit in the README indefinitely with
  nothing to say. Anchored on a code span or a shell prompt, because "vat reads
  the manifest" is a sentence — and only the verb is checked, because nothing in
  the shape of a sample's later words separates a subcommand from a repository
  name or a query term.
- The README's `vat fit` sample showed thresholds the tool does not print —
  "agents work across more than one repository" where it says "coding agents
  work in this code at all", which is a different recommendation to a different
  person. Every sampled threshold is checked against the advisor now; the
  reasons are not, because a reason names the reader's own numbers.
- `vat fit` stated a fact about the reader from a flag default. `Signals` says
  anything left at zero is unknown and that the recommendation says so rather
  than guessing; two of the reasons guessed, telling a workspace nobody had
  described "with no agents in the loop" and "with no shared contracts". Neither
  is something vat can see — an interface crossing a boundary is not in any
  manifest — and an advisor that asserts your situation from its own defaults
  has stopped advising. The verdict is unchanged; the reason names what would
  settle it.
- `vat repo list` and `vat sync` printed a bare table header in a workspace that
  governs nothing. An empty table and a silent success look identical, which is
  what the existing guard on the other listings says — it just did not cover
  these two, and they are the ones somebody adopting the harness alone runs.
- `vat status` told a workspace that governs nothing "No repositories match.",
  which blames a filter nobody gave. It is the second screen somebody adopting
  the harness for a single repository sees, after the first one this release
  already fixed.
- `vat init` told a workspace that enrolled nothing that `vat status` would show
  "those repositories" as dirty, and offered `vat status` as a first step when
  there was nothing for it to report. Enrolling nothing is not a mistake — it is
  what adopting the harness for a single repository looks like, and that is the
  widest audience this layer has and the first screen it sees.
- `docs/ADOPTION.md` told a reader adopting vat to commit four files by name,
  which stopped being every file `vat init` writes the moment init began seeding
  procedures. Its stage 2 also defined roles and never mentioned skills, so the
  walkthrough for adopting the harness taught half of it.
- `docs/METHODOLOGY.md` listed `.agents/roles/` in the harness inventory and
  stopped, and the README's harness section did not contain the word "skill" at
  all. A format that is normative in `docs/SPEC.md` and absent from the two
  documents that introduce the model is a format nobody adopts.

- **`vat harness roles` reports the role files it could not read, and fails
  again.** Returning malformed definitions separately so the sound ones still
  render meant the command discarded them: a broken role file disappeared from
  the listing with exit 0, where the previous release failed loudly. A listing
  that omits a role in silence is how somebody concludes it was deleted. The
  `--json` payload stays the array every listing command emits — what did not
  load is on the error stream and in the exit code, and reported properly by
  `vat lint`. `vat harness role new` mentions them without failing on them.
- **A `SKILL.md` that cannot be stat'ed for any reason other than absence is
  recorded.** A permission denial or a symlink loop was stepped past as though
  the directory simply held no skill — the same "could not read, so said
  nothing" this batch was fixing everywhere else.
- **Whether a load stops is a property of the error, not of the loop that meets
  it.** `ErrRefused` marks the errors that must halt, so roles and skills cannot
  drift on the question, and a future error that should halt is handled in one
  place rather than remembered in two. Both loaders now share the classify-and-
  accumulate step.
- **`Malformed.Path` uses forward slashes** — matching what `internal/brain`
  records and what `docs/SPEC.md` specifies as a canonical format — **and
  `Problem` no longer repeats the path** it is printed beside, in absolute form,
  into issues and CI logs.

- **One unreadable role or skill no longer withdraws the adapters of every
  definition beside it.** The load aborted on the first bad file, so a typo in
  one skill left every other skill's adapter unwritten and reported only that
  first problem — a second typo stayed invisible until the first was fixed.
  Unreadable files are now reported by `harness/definition-malformed` and the
  rest render. A name that could *escape* the adapter directories remains a
  refusal rather than a finding: that is not a file vat failed to read, it is a
  file asking to be written somewhere it must not be.
- **A skill's name error says "skill".** It reported "invalid role name" for a
  file under `.agents/skills`, sending the reader to the wrong directory.

- **A changeset identifier is validated before it becomes a path.** `Load` took
  it from a command-line argument and `Save` took it from the `id:` field of a
  file on disk, and neither checked it: `vat changeset abandon` on a record
  declaring `id: ../../../escaped` wrote outside the workspace root. That is the
  defect class three releases were retracted for, still live. Both paths now
  refuse anything that is not `CS-NNNN`, and a file whose identifier disagrees
  with its own name is refused too — it would have been read as one changeset
  and written back over another.
- **A remote name reaches git as a value, not as an option.** `gitx.Fetch`
  passed it positionally with no `--`, so `vat ship --remote "--upload-pack=..."`
  made git run that program. `merge-base` got the same separator.
- **`vat ship` no longer erases landing evidence when it merely fails to look.**
  The previous answer was cleared before any observation was attempted, so a run
  with no network — or one where a repository was briefly not cloned — deleted
  the record of a change that really had shipped, and no later run could restore
  it. Only an observation that contradicts the record now clears it.
- **A missing tracking ref is reported as a missing ref.** `IsAncestor` returned
  a clean negative when the branch it compares against was absent, so
  `--remote upstream` in a clone that has only `origin` reported every
  repository as "verified but not landed" — a claim about the branch, when the
  truth was about the ref.
- **`changeset/closed-unlanded` keys on a recorded waiver.** Keying on absent
  landing evidence reported every changeset closed before landing was recorded
  at all: the entire history of every upgrading workspace, with a fix line
  naming `vat ship`, which refuses a closed changeset. A rule nobody can satisfy
  pointing at a command that will not run is the exact defect this batch fixed
  elsewhere.
- **`vat doctor` no longer reads a stash error as "no stashes".** Eleven lines
  after saying that answer must never be given by accident, it gave it. It also
  no longer vouches for repositories it never inspected.
- **Two roles or skills claiming one name are refused.** The name decides the
  adapter path, so a duplicate rendered one file from two definitions, never
  converged, and picked its winner unstably.
- **An unparseable brain schema is reported.** It returned the same value as no
  schema line at all and was read as a brain predating versioning — silence in
  the one case the field exists for.
- **`brain/unreferenced` looks deeper than the workspace root, and says so when
  it cannot look.** It scanned only immediate children while the command it
  guards writes wherever it is pointed, and a directory it could not read made
  the rule vanish from the report.
- **`vat ship` refuses to write after a cancelled run,** which had been filing
  the resulting instant failures as findings.

- `vat brain init <directory>` advertised `vat brain new` after scaffolding, and
  that command then answered "this workspace has no brain repository". Every
  other `vat brain` command resolves the brain through the manifest, and `init`
  does not put it there, so the tool created a state its own commands could not
  reach and named the one command guaranteed to fail. The hint now says what
  will actually work, and `brain/unreferenced` reports the state itself.

- A lifecycle transition no longer deletes the parts of a record's header that
  vat's own schema does not model. `sweep --apply` re-rendered the typed struct,
  so a workspace's own field and any comment explaining a value disappeared the
  day a claim aged out — an unattended command, no error, nothing in a diff
  anyone reads. Rewrites now merge into the header that was there, keeping
  unknown keys in place with their comments, while a field the schema does model
  and clears is still removed.
- Ten doc comments were separated from the functions they document by a blank
  line, which hides them from `go doc` and from an editor's hover entirely. The
  reasoning a comment records is the only thing that earns it a place, and this
  made it invisible. A test now walks every Go file in the repository and fails
  on any comment that opens with a function's own name but is not attached to
  it — neither `gofmt` nor any linter this project runs reports the pattern, so
  it had recurred three times.

## [0.1.7] - 2026-08-26

### Retracted

**This version is itself retracted**, for the defects listed under 0.1.6: a
manifest write lost with no report, a write outside the workspace through a
symlink, and `vat lint --only <typo>` checking nothing and exiting `0`. Fixed in
0.2.0.

It also retracted every version before it. `proxy.golang.org` freezes a version's content on
first fetch and offers no deletion, so `go install` would keep serving code with
a disclosed credential or a workspace escape in it forever. Retraction is the
only thing that stops the toolchain offering them: `go get` refuses a retracted
version, `go list -m -versions` hides it, and `@latest` skips past it. A
retraction only takes effect once published in a version above the ones it
names, which is why it ships here rather than in the release that fixed each
defect.

Upgrade to 0.1.7 or later. The reason for each is recorded under it below.

## [0.1.6] - 2026-08-26

### Retracted

Loses a manifest write with no report, and writes outside the workspace. Two
commands running at once each read `vat.yaml` and each wrote it back whole, so
one repository silently vanished from the manifest. A directory inside the
workspace that is a symlink out of it satisfied every check, so `repo add` and
`lint --fix` rendered `AGENTS.md` into a repository vat does not govern. And
`vat lint --only <typo>` matched no rule, checked nothing, and exited `0`.
Fixed in 0.2.0.

### Fixed

- `vat repo new --remote https://user:token@host/x.git` never checked the flag.
  It created the directory, scaffolded it, committed, wrote the
  credential-bearing URL into `.git/config`, pushed to it over the network, and
  printed it on success — and only then had the manifest refuse. The check now
  runs before the first directory is created, and the URL read back from
  `.git/config` is redacted before it is printed. `workspace.remote_template`
  was checked for `{name}` and nothing else, so a credential in it reached the
  manifest too.
- A credential in `--origin` exited 1, "found errors", when a credential typed
  on the command line means the command was called wrong, which is 2. CI
  branches on that.
- Every workspace's committed `.gitignore` carried generated text with three
  apostrophes in it, and a repository name had no length limit while role names
  and record ids both capped at 64 — `vat repo new` accepted a 200-character
  name and left the failure to the filesystem, which reports it as something
  else entirely. The cap is 100, matching what a git host accepts rather than a
  convention vat picked for its own artefacts.
- Ctrl-C during `vat exec` printed "exit status -1" per repository, Go's
  rendering of a process killed by a signal and a number that tells the reader
  nothing about what happened. An interrupted run now says it was interrupted.

## [0.1.5] - 2026-08-26

### Retracted

Discloses a credential. `vat repo new --remote https://user:token@host/x.git`
wrote the URL into `.git/config`, pushed to it, and printed it before the
manifest refused. Fixed in 0.1.6.

### Fixed

- Six findings from an external safety review, all real. `vat brain init
  ../../outside` joined a user-supplied path to the root with no containment
  check and scaffolded fourteen files outside the workspace. `repo add --origin`
  stored a token verbatim into the committed `vat.yaml`, and adopt recorded
  whatever the git remote held; the manifest now rejects an origin carrying
  userinfo, and adopt strips it — recording what it found rather than what
  somebody typed. Three paths bypassed redaction: the push failure in
  `repo new`, git's own stderr in sync, and `CommandError.Error`.
- A `remote_template` with no `{name}` is not a template: every repository
  created from it was given the same origin, and they fetch and push over each
  other. The manifest already refused two repositories resolving to one
  directory and said nothing about two resolving to one remote, which is worse.
- `vat status` printed "1 repositories", and suggested `vat sync` for a diverged
  repository, which sync refuses outright.

## [0.1.4] - 2026-08-26

### Retracted

Writes outside the workspace root, in the command 0.1.3 did not reach. Fixed in
0.1.5.

### Fixed

- A malformed identifier exited 1 rather than 2. The check lives in the packages
  that own the files, where no caller can bypass it, so it surfaced as a plain
  error when what it means is that the command was called wrong.

## [0.1.3] - 2026-08-26

### Retracted

Writes outside the workspace root. This release closed the name-to-path gaps in
`repo new`, `harness role new`, `brain new --id`, and `evidence new`, and left
`brain init` open; that one was not closed until 0.1.5.

### Fixed

- `vat harness role new ../../../pwned` wrote the role body outside the
  workspace and exited 0. The check that would have caught it,
  `harness.ValidRoleName`, already existed and was already exported for exactly
  this reason; the command that creates the file was the one caller that never
  asked. `vat repo new ../escaped` initialised a git repository outside the
  workspace, scaffolded it, committed it, and only then failed validation on
  save, leaving everything it had written behind.
- `vat brain new --id ../../../pwned` and `vat evidence new ../../../pwned` each
  wrote a file outside the workspace root and exited 0. The check now lives in
  `brain.ValidateID` and `evidence.ValidateID`, called from Create, Save, and
  Load rather than from the commands, so no caller can write a record to a path
  of its own choosing.
- `vat repo adopt` on a symlink pointing at a repository outside the workspace
  adopted it and wrote a generated contract into the target. Textual containment
  cannot see that; `strictlyBelow` already resolved both sides through symlinks,
  and adopt was the command that never called it.
- `vat evidence check EV-9999` printed nothing and exited 0 when no packet had
  that id, so a merge gated on a packet that was never written passed.

## [0.1.2] - 2026-08-26

### Retracted

Writes outside the workspace root, in five commands that turned an argument into
a path without checking it first. Fixed across 0.1.3 and 0.1.5.

### Fixed

- Raising coverage from 67% to 80% turned up four defects. `changeset list
  --open` applied the filter inside the table-rendering loop, so `--json`
  returned every changeset ever closed — a CI job asking for open work was
  handed the whole history with no way to tell. `changeset add` did not check
  the status, so a repository could be enrolled into a closed changeset,
  rewriting what had been verified together. `vat fit` had no json tags and
  alone emitted Go field names. And `--dirty` covers unpushed commits and
  stashes, not only uncommitted changes; its own help text said otherwise.

## [0.1.1]

### Retracted

Frozen before the build stamps were right, so it reports its own version
incorrectly. Its tag no longer exists on the forge, but the version had already
been published to the module proxy and cannot be withdrawn from it — which is
the whole reason retraction exists.

## [0.1.0] - 2026-08-25

The first release.

### Retracted

Frozen before the build stamps were right: it reports its own version as `dev`.

### Added

- `vat init`, `status`, `sync`, `doctor`, `exec` — the workspace control plane.
  `sync` implements a fail-closed state machine that never discards local work:
  dirty trees, feature branches, and local-ahead branches are reported and left
  alone, and diverged history and remote mismatches fail the run.
- `vat lint` — twenty-one rules that enforce mechanically what a methodology
  document can only state, including manifest-to-`.gitignore` drift, generated
  contract drift, runtime adapter drift, the root contract size budget, and
  knowledge-claim provenance. `--fix` regenerates what is generated.
- `vat repo add|new|adopt|remove|archive|unarchive|rename|list` — repository
  lifecycle. Every mutation moves the manifest, the `.gitignore` exclusion, and
  the generated harness together. Removal refuses to proceed while uncommitted
  changes, unpushed commits, or stashes exist.
- `vat harness render|check|roles|role new` — one runtime-neutral role body per
  role, with generated adapters for Claude Code and Codex, and drift detection
  between them.
- `vat brain` — the reviewed-knowledge layer. Atomic records with provenance, a
  six-state lifecycle, automatic demotion of aged claims, a review queue ordered
  by citation count and age, a promotion gate that refuses claims without
  evidence, bidirectional supersession, deterministic projections, and a bounded
  search surface.
- `vat changeset` — multi-repository completion records: the revision bundle,
  the canonical checks that passed on each revision, the integration acceptance
  required to close, and a generated return plan in reverse enrolment order.
- `vat evidence` — the contract a worker is given before it starts, with release
  authority withheld unless explicitly granted.
- `vat metrics` — measurement of whether the discipline is holding, with a local
  ledger for trends.
- `vat fit` — a per-layer break-even advisor that recommends adopting nothing
  until the problem each layer solves is real.
- `vat completion` for bash, zsh, and fish.
- A timed-out command has its whole process group signalled, so a hanging check
  cannot leave children running after the job is reported as failed.
- `vat doctor` reports key material other users on the machine can read,
  ignoring ciphertext because that is what encryption is for.
- `vat exec` executes your command directly rather than re-parsing it through a
  shell, so quoting survives; manifest checks, which are shell fragments by
  contract, still run through one.
- 22 lint rules, including `repo/remote-missing` for a repository that can never
  be fetched or pushed.
- JSON output on every reporting command, with lists always rendered as arrays
  and field names matching the manifest, and exit codes that distinguish
  "found problems" from "called wrong".
- Installation through Homebrew (`brew install takealook97/tap/vat`), `go
  install`, or a release archive that unpacks to a runnable binary with the
  licence and shell completions beside it.
