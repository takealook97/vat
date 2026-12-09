# Command reference

Every command that prints a table also accepts `--json`.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | ran and found nothing wrong |
| `1` | ran correctly and found problems (errors; warnings alone exit 0 unless a command's opt-in flag, such as `vat brain check --fail-on-warning`, says otherwise) |
| `2` | the invocation itself was wrong |

The distinction matters in CI: `1` means act on the findings, `2` means fix the
pipeline.

A workspace whose `requires.vat` this build does not satisfy is refused before
the command runs, exiting `1` and naming both the constraint and the running
version. See [MANIFEST.md](MANIFEST.md#requires); this applies to every command
that opens a workspace, `vat doctor` included, for the same reason a manifest
written against a newer schema is refused: a diagnosis produced by rules the
file does not use is not a diagnosis.

The one exception is [`vat repair`](#vat-repair) under a vat newer than the
range admits: it may widen the range to adopt the running version, and writes
nothing when it may not. The refusal every other command gives says so.

## Global flags

| Flag | Effect |
| --- | --- |
| `--workspace <dir>` | use this workspace root instead of searching upward |
| `--brain-dir <dir>` | use this brain directory for `vat brain`, with or without a workspace around it |
| `--json` | machine-readable output |
| `--quiet` | print only warnings and failures |
| `--no-color` | disable colour (also honours `NO_COLOR`) |
| `--yes` | assume yes for confirmations that are not destructive |

`VAT_WORKSPACE` pins the root for a whole shell or CI job.

Flags are accepted in any position, including after a positional argument.

### Which stream carries what

**stdout is the data.** Tables, `--json` payloads, and the guidance a command
gives after succeeding. Nothing else, so `vat … --json | jq` is safe on every
path: a command that fails writes nothing to stdout at all.

A script reading vat must check the exit status, not only the output. A roster
that could not be read prints nothing on stdout, and a loop over nothing looks
exactly like a workspace governing nothing — so a wrapper that discards the
status turns "vat failed" into "there are no repositories", and every check
built on it passes. Capture the output, check the status, then iterate.

**stderr is the diagnosis.** Errors, the `usage:` line beside one, and the
advice that belongs to a failure. A consumer reads the exit code, then stderr.

The `usage:` line used to go to stdout, which made a failing `--json` run hand
its consumer a parse error while the reason sat on the stream nothing was
reading — and `vat … > out.json` wrote the usage line into the file.

---

## vat init

```
vat init [--name <name>] [--adopt] [--from-tsv <file>]
```

Creates `vat.yaml` in the current directory, writes the `.gitignore` managed
region, seeds the starter procedures, and renders the harness.

The seeded skills — `before-cross-repo-work`, `consult-the-brain-first`, and
`keep-the-brain-current` —
describe vat's own command sequences and nothing else, because a procedure vat
writes once and never maintains would be a second source of truth of exactly the
kind this tool exists to remove. A test holds every command they name to
actually existing. They are canonical files under `.agents/skills/` from the
moment they land: edit them, or delete them, with no consequence.

| Flag | Effect |
| --- | --- |
| `--name` | workspace name (default: the directory name) |
| `--adopt` | enrol every git repository already sitting beside the manifest |
| `--from-tsv` | import a legacy `name<TAB>origin` manifest |

`--adopt` reads each repository's origin and current branch and records them as
they are. Nothing is moved, cloned, or re-pointed. A repository checked out on a
branch other than `main` gets an explicit `default_branch`, so updates do not
silently skip it forever.

Roles are guessed from the name (`brain`, `credential`, `docs`, `infra`) and
written into the manifest where they are visible and easy to correct.

A name that cannot become a directory on Windows is refused on every platform:
the device names `con`, `prn`, `aux`, `nul`, `com0`–`com9`, `lpt0`–`lpt9` — with
or without an extension, because Windows matches the device before the first dot
— and any name ending in `.` or a space, which Windows strips silently so the
directory would not be the one named here. Role and skill names are held to the
same rule, for the same reason: `.claude/agents/con.md` cannot exist there
either.

Two repositories whose directories differ only in case are refused, on every
platform. They are one directory on macOS and on Windows, and a manifest that
validates on the author's machine and puts two entries over one colleague's
working tree is not the shared truth a workspace is built on.

Two `vat` commands changing the manifest at once are serialised, and the later
one is refused rather than overwriting work it never saw: it reads the whole
file, edits what it read, and writes the whole file back. Re-run it. `.vat/` is
vat's own local state and is excluded from the workspace's history.

A workspace that enrols nothing is a supported state, not a mistake: it is what
somebody adopting the harness for a single repository ends up with. `init` says
so rather than warning about repositories that do not exist, and offers
`vat harness adopt` as the next step.

---

## vat status

```
vat status [--group <g>] [--role <r>] [--only <names>] [--dirty] [--fetch] [--archived]
```

Branch, revision, working-tree state, and divergence for every repository. No
network unless `--fetch` is given, so it is safe to run constantly.

The `TREE` column separates `dirty` — tracked files differing from HEAD or the
index, which is work at risk — from `untracked`, which is not. vat renders a
contract into every repository, so an untracked file is the normal state of a
freshly enrolled one, and calling that dirty said every repository in a new
workspace held uncommitted work. Under `--json` they are the `dirty` and
`untracked` fields.

`--dirty` narrows the list to repositories holding work that exists only here:
tracked modifications, untracked files, unpushed commits, or stashes.

---

## vat sync

```
vat sync [--dry-run] [--offline] [--group <g>] [--role <r>] [--only <names>] [--jobs n]
```

Fetches, then fast-forwards only what can be advanced without losing anything.

| State | Meaning | Fails the run |
| --- | --- | --- |
| `CURRENT` | already matches upstream | |
| `UPDATED` | clean default branch fast-forwarded | |
| `CLONED` | was absent, cloned from origin | |
| `DIRTY` | uncommitted changes to tracked files; nothing advanced | |
| `BRANCH` | on another branch; nothing advanced | |
| `DETACHED` | HEAD is not on a branch | |
| `AHEAD` | local commits not pushed | |
| `ARCHIVED` | excluded from updates | |
| `PLANNED` | what `--dry-run` reports instead of acting | |
| `NO_REMOTE` | neither the clone nor the manifest names a remote | |
| `MISSING` | absent and not cloned | yes |
| `NOT_GIT` | directory exists but holds no repository | yes |
| `REMOTE_MISMATCH` | origin points somewhere the manifest does not name, or is absent where it names one | yes |
| `FETCH_FAILED` | the network step failed | yes |
| `DIVERGED` | both sides hold commits the other does not | yes |
| `NO_UPSTREAM` | the default branch has no remote-tracking ref | yes |

Untracked files alone are not `DIRTY`. A fast-forward cannot destroy one: git
refuses the merge and errors, which sync reports. Counting them made the first
sync of a new workspace report every repository as dirty, the only uncommitted
change being the `AGENTS.md` vat had just rendered into it. The commands that
delete or move a tree still count untracked files, because there the untracked
file is exactly what is at risk.

A repository left part of the way through a merge, rebase, cherry-pick, revert,
or bisect is dirty, and `DIRTY` says which — because the obvious reaction to an
uncommitted change is to commit it, and what that commits is a file full of
conflict markers. `vat status` reports the same thing in its note, and in
`interrupted` under `--json`.

`--dry-run` contacts nothing at all. A dry run that fetches is not a dry run.

`--offline` skips every network operation and reports local structure only.

---

## vat doctor

```
vat doctor [--network] [--offline] [--secret-max-age <days>]
```

Judges the environment and stops. It never repairs anything and never prints a
secret value.

| Section | Checks |
| --- | --- |
| tools | `git` version; `gh`, `sops`, `age` presence |
| workspace | manifest validity, root versioning, `.gitignore` coverage |
| repositories | presence, origin, branch, cleanliness |
| credentials | files that look like plaintext secrets, encrypted count, age since last change, key material readable by other users |
| brain | record counts, review queue, claims whose evidence has moved, generated-file freshness, and `policy-conflict`: one warning per value the brain's `.brain` marker declares differently from `vat.yaml`, naming both files and that `vat.yaml` wins |
| changesets | open and overdue work |
| recovery | commits and stashes that exist only on this machine |
| network | `--network` only: whether the GitHub CLI is authenticated, and the platform vat is running on |

`--secret-max-age` defaults to 180 days; `0` disables the check.

**recovery** answers the one question a backup exists to answer: if this machine
stopped working now, what would be gone. For a git repository that has a precise
form — does its history exist anywhere but here — and unpushed commits and
stashes are the two states where the answer is no.

`vat` takes no backups and will not. Where an archive goes, how it is encrypted,
and who holds the key are organisational facts this tool owns none of, and
writing outside the workspace root is the boundary everything else rests on. So
this reports, like the rest of `doctor`, and stops.

---

`--offline` is accepted and states the default: doctor reads the machine and the
workspace and reaches the network only under `--network`. `sync` and `lint` both
take the flag, and a script passing it everywhere failed on the one command that
was already offline. Passing both is refused rather than resolved silently.

## vat lint

```
vat lint [--fix] [--offline] [--only <substring>] [--list]
```

The rules, and what each one prevents:

| Rule | Severity | Prevents |
| --- | --- | --- |
| `workspace/gitignore-drift` | error | a root commit swallowing an entire nested clone |
| `workspace/ignore-region-duplicated` | error | a frozen second copy of the roster overriding the one vat maintains |
| `workspace/not-a-repository` | warn | an unversioned manifest and harness |
| `repo/missing` | error / warn | a repository never cloned; error when `required`, warning otherwise — `vat sync` draws the same line |
| `repo/not-a-repository` | error | a directory shadowing a governed repository |
| `repo/submodule-uninitialised` | warn | a build failing on an empty directory in a repository vat reports as clean |
| `repo/outside-workspace` | error | a governed directory that resolves, through a symlink, outside the workspace vat may write to |
| `repo/nested` | error | a governed repository inside another that does not exclude it, where a commit would swallow its whole tree |
| `repo/remote-mismatch` | error | fetching from somewhere the manifest does not name |
| `repo/remote-missing` | warn | a repository that can never be fetched or pushed |
| `repo/credential-in-remote` | error | a token left in a clone's `.git/config`, which the remote comparison cannot see because it strips userinfo before comparing |
| `repo/default-branch-missing` | warn | a `develop` repository skipped by every update, silently |
| `repo/checks-missing` | warn | a changeset with nothing to verify |
| `harness/workspace-missing` | error | a workspace with no agent contract |
| `harness/workspace-drift` | error | a contract that no longer describes the workspace |
| `harness/region-duplicated` | warn | more than one generated region in a contract, where vat maintains the first and never looks at the rest |
| `harness/workspace-oversized` | warn | a root file that truncates the contracts below it |
| `harness/repo-missing` | warn | a session opened in a repository with no contract |
| `harness/repo-drift` | warn | the same, out of date |
| `harness/adapter-drift` | warn | one role or skill behaving differently per runtime |
| `harness/role-metadata` | warn | a role no runtime can advertise |
| `harness/model-ambiguous` | warn | one model name written into two vendors' adapters, where it resolves in at most one |
| `harness/skill-metadata` | warn | a skill on disk that no runtime can offer, because it has no description |
| `harness/definition-malformed` | error | a role or skill file that cannot be read, reported instead of withdrawing every other definition beside it |
| `harness/adapter-orphaned` | warn | a generated adapter left behind by a deleted definition, still loaded by the runtime and pointing at a file that is gone |
| `harness/runtime-unknown` | warn | a `runtimes:` value that generates no adapter, leaving the definition inert while every other rule passes |
| `workspace/layer-unchecked` | warn | a layer the workspace adopted that no workspace check ever judges, so its findings accumulate unseen |
| `policy/trust-undeclared` | warn | a harness that cannot say which content is data |
| `brain/not-initialised` | warn | a declared knowledge repository with no records |
| `brain/schema-newer` | error | a knowledge layer written against a schema this build cannot read, which these checks would otherwise certify |
| `brain/unreferenced` | warn | a scaffolded brain the manifest never adopted, which no `vat brain` command can reach |
| `brain/generated-drift` | error | a hand-edited projection contradicting the records |
| `brain/projection-unmanaged` | error | a file holding the name of a generated projection that vat did not write, which no build will overwrite |
| `brain/source-revision-drift` | warn | a claim whose evidence moved: the pinned file changed, or — for a claim that pinned no file — the owning repository did |
| `brain/source-repo-unknown` | warn | a claim pointing at a repository that is not governed, naming the remedy that does not widen the roster |
| `brain/view-stale` | warn | a maintained view the generated index routes to, left behind by the records for longer than the review window |
| `brain/source-external-governed` | error | a claim declaring its source external while the workspace governs it, which would exempt a checkable claim from every check |
| `changeset/invalid` | error | a completion record that cannot be acted on |
| `changeset/rollback-point-missing` | error | a recorded return point the repository no longer holds, so the way back the record promises does not exist; silenced once `rollback_lost` says why; `vat changeset rollback-lost --reason "<text>"` lists every missing point and records the reason with `--apply` |
| `changeset/rollback-lost-but-present` | warn | `rollback_lost` claims the way back is gone while the recorded return point still resolves |
| `changeset/closed-unrecorded` | warn | a closed changeset with neither knowledge links nor a reason for producing no knowledge; use `vat changeset record <id> --knowledge <ids>` or `--no-record "<reason>"` |
| `changeset/closed-unlanded` | warn | a changeset whose closing waived the landing gate, so the waiver stays visible |
| `changeset/open-too-long` | warn | repositories mid-contract-change with no closing evidence |

`--only` matches a substring, so `--only harness` selects the whole family. A
value matching no rule at all is refused rather than reported as a clean run: a
mistyped selector in CI buys a green build that checked nothing, for as long as
nobody looks. `--list` names every rule.

`--fix` repairs only what can be repaired without judgement: it regenerates what
is generated and re-excludes what should have been excluded. It never edits a
fact, a decision, or a working tree.

Neither `repo/outside-workspace` nor `repo/credential-in-remote` is repairable,
and deliberately so. Moving a repository is a decision about layout, and
rewriting a remote is the one operation this tool does not perform — stripping a
credential from `.git/config` would also break the next push for anyone relying
on it. Both findings report and hand you the command.

`--offline` skips the rules that resolve a git revision.

---

## vat repair

```
vat repair [--check] [--keep-requires]
```

Run every repair that needs no judgement, so the diagnosis commands can stay
read-only. The steps, in this order:

| Step | What it writes |
| --- | --- |
| `requires` | widens the upper bound of `requires.vat` to adopt this vat's minor line ([SPEC 4.4](SPEC.md#44-requiring-a-version-of-the-tool)) |
| `brain-expiry` | what `vat brain sweep --apply` writes |
| `brain-archive` | what `vat brain archive --apply` moves |
| `gitignore` | the managed `.gitignore` region |
| `harness` | the generated regions, `CLAUDE.md`, and runtime adapters `vat lint --fix` renders |
| `brain-projections` | the projections `vat brain build` regenerates, from the records as the steps above left them |

Each step writes only when the bytes differ, so a second run right after a
first changes no file. A failed step is reported with the others, and the steps
that do not depend on it still run. The brain steps run only when the workspace
has a brain, and are skipped with one error when its schema marker is newer than
this build reads.

`requires.vat` is widened only from `>=A <B`, only when `B` is the first
version of the running minor line, and only its upper bound: a 0.9 release turns
`>=0.8.0 <0.9.0` into `>=0.8.0 <0.10.0` and leaves every other byte of
`vat.yaml` alone. A workspace with no `requires` gains none. Of the commands
that open a workspace, this is the one a vat past the range may run. When
the range does not admit the running vat and repair may not widen it, because
the range has another form, admits an older line, `--keep-requires` was given,
the running version is not a release, or the scalar's text is in a form vat
does not rewrite (a flow mapping, an anchor, a quoted key), it writes nothing
in any step, says why in one line, and exits `1`; the line names the range to
set by hand only when the text on disk is the obstacle. With a vat the range
admits, `--keep-requires` leaves the range alone and the other steps run.
For a refused run, `--check` reports the same and plans no change to
`vat.yaml`. A
`vat.yaml` that is a symbolic link is never rewritten, neither replaced nor
written through, and counts as such a form. The widening keeps the file's
permission bits. If the
widening itself fails to write, the steps after it do not run.

A `requires.vat` range is what names the older binaries repair must stay
readable by. On a workspace with no range, repair rebuilds the brain
projections in this binary's format, as `vat brain build` does. A binary older
than 0.8.0, whose projection format predates the current one, then reports
`brain/generated-drift` on those projections until it rebuilds them. Setting
`requires.vat` is the remedy: once a range admits a binary, repair writes
nothing that binary cannot read.

`--check` writes nothing, creates no lock file and no `.vat/` directory, and
lists what each step would change. When a brain record would change, the
projection step reports one entry saying the projections are rebuilt after
them.

After the steps, the findings `vat lint` and `vat brain check` still report are
counted per rule. These need a person; repair does not act on them.

Repair never stages, commits, pushes, changes a branch, or touches a remote.
After a run that changed files it prints one line per repository on stderr,
under `--quiet` too and never under `--json`:

```console
$ vat repair
OK    brain-expiry              changed brain/decisions/D-0001-old.md
OK    brain-archive             changed brain/archive/gaps/G-0001-done.md, brain/gaps/G-0001-done.md
OK    gitignore                 changed .gitignore
OK    harness                   changed AGENTS.md, CLAUDE.md
OK    brain-projections         changed brain/CURRENT.md, brain/graph.json
INFO  findings                  still reported, needing a person: brain/claim-owner (1), repo/remote-missing (1)
repair: changed 5 file(s) in brain; review and commit them
repair: changed 3 file(s) in .; review and commit them
```

`--check` prints `WARN` and `would change` for the same lines. With nothing to
do, it prints `OK    repair  nothing to repair`.

Under `--json` the result is one object. Every array is present, empty rather
than null; paths are workspace-relative with forward slashes; steps and rules
keep the order above.

```json
{
  "steps": [
    {"name": "requires", "pending": [], "changed": [], "skipped": [], "errors": []}
  ],
  "findings": [{"rule": "repo/remote-missing", "count": 1}]
}
```

| Exit | Meaning |
| --- | --- |
| 0 | every step succeeded, whatever the findings hold; under `--check`, nothing is pending |
| 1 | a step failed, the range may not be widened, or under `--check` a step has work |
| 2 | the invocation was wrong |

---

## vat hooks

```
vat hooks install [--tracked-hooks]
vat hooks check
vat hooks remove
```

Opt one clone in to running `vat repair` after every merge. Nothing happens in
a clone that does not run `install`: the opt-in is the local git config key
`vat.hooks=managed`, which no commit carries. A clone and its linked worktrees
share one hooks directory and one local config, so the opt-in covers all of
them.

`install` sets the key and writes one `post-merge` hook, mode `0755`, LF line
endings, into the clone's private hooks directory under the Git common
directory. That directory is the clone's own only when `core.hooksPath` is
unset and the directory, with its symbolic links resolved, lies inside the Git
common directory; a hooks directory linked to a tracked or shared one, or
linked to a path that does not exist, is treated like any other. Its message
says the hooks directory is not the clone's own and does not name
`core.hooksPath` when that key is unset. It writes the hook only when none is there; a hook
byte-identical to one vat wrote is left as it is, and any other hook is never
touched: the block to add by hand is printed instead. A `post-merge` that is not
a regular file (a symbolic link, even a dangling one, a named pipe, a device or
a directory) is never vat's and is never opened: vat neither replaces it nor
writes through it, and prints the block. When `core.hooksPath` points anywhere else, or the hooks
directory is not the clone's own, vat writes nothing there and prints the
block, or says the hook there already holds it. A tracked hook runs in every
clone, so adding it is the team's commit.

The hook and the printed block are the same text, between `# vat:begin managed`
and `# vat:end managed`. It changes to the repository's top level, unsets
git's repository-local variables, and does nothing when `VAT_ACTIVE` is set
(vat itself started the merge), when no `vat` is on PATH, when this clone's
local `vat.hooks` is not `managed`, or when `vat repair --help` fails (a vat
older than repair). Otherwise it runs `vat repair --quiet --keep-requires`. A
failed repair prints one line saying the merge succeeded and to run
`vat repair`. The hook always exits `0`: the merge has already happened.

`--tracked-hooks` also sets `core.hooksPath=.githooks`, with the marker
`vat.hooksPathSetBy=vat`, in the root and each cloned repository that tracks a
`.githooks/` directory and has no `core.hooksPath` at any scope. That enables
every hook the repository tracks there, now and later, and the output says so.
A repository that already sets `core.hooksPath` is reported and left.

vat writes no Claude Code settings file. `install` prints the `SessionStart`
fragment that runs the same guarded repair.

```console
$ vat hooks install
OK    . vat.hooks               set to managed in this clone's local config
OK    . post-merge              written to this clone's private hooks directory
```

`check` writes nothing. In a clone that never opted in it prints one `INFO`
line and exits `0`. Otherwise it reports the opt-in, whether the `post-merge`
hook git will run is present, executable, and holds the block (a `post-merge`
that is not a regular file is reported, not read), and each
repository whose `core.hooksPath` no longer matches what vat set, with a `WARN`
for each missing piece. A value vat set in the local config that another scope,
such as a worktree's own config, overrides is a `WARN` too: git runs the hooks
the effective value names. The `WARN` names the scope whose value wins
(`worktree`, `global`, `command` and so on) also when the local value no longer
matches what vat set. Paths are read and compared byte for byte, so
`.githooks ` with a trailing space is not `.githooks`.

```console
$ vat hooks check
OK    . vat.hooks               managed
WARN  . post-merge              missing from .git/hooks; run vat hooks install
```

`remove` unsets `vat.hooks`, deletes the hook only when it is a regular file
in the clone's own hooks directory, byte-identical to one vat wrote, and unsets `core.hooksPath` and
`vat.hooksPathSetBy` only where the marker is set and the value is still
`.githooks`. An edited hook or value, or a `post-merge` that is not a regular
file, is reported with `WARN` and left.

Under `--json` each subcommand prints one object: `opted_in`, `items` (each
with `repository`, `subject`, `level` of `ok`, `info` or `warn`, and `detail`),
and `snippet` and `session_start` when they were printed.

`vat doctor` gains a Hooks section with the same items only in a clone that
opted in; its output elsewhere does not change.

| Exit | Meaning |
| --- | --- |
| 0 | nothing is missing, or the clone never opted in (`check`) |
| 1 | a piece is missing or was left because it was edited, or the root is not a git repository |
| 2 | the invocation was wrong |

---

## vat clean

```
vat clean [--apply] [--data] [--remote <name>]
```

Remove what finished work left behind, and judge that everything else in the
workspace's repositories has landed. It inspects the root and each cloned
governed repository, once per Git common directory, and the docker resources of
the workspace's compose projects on a local engine.

Without `--apply` it writes nothing: no fetch, no network, not even a
remote-tracking ref. The plan is from the refs last fetched, and its first line
says so. `--apply` fetches `<remote>` (default `origin`) in each repository
without pruning, reads the live branch tips with `git ls-remote --heads`, removes
what is proven finished, then inspects again so the report and the exit code
describe what is left. When the fetch or the listing fails, every git item of
that repository that would have been `removable` or `held` is `blocked`, an
item already `unlanded` or `blocked` for a reason of its own keeps that state
and reason, a coverage line says the remote could not be read, and nothing in
it is removed; docker still runs.

Before any fetch, every value of `remote.<remote>.fetch` is read. One whose
destination is not under `refs/remotes/<remote>/` would let the fetch move a
local branch, so the repository is not fetched and its git items are `blocked`
the same way, in the plan too; the reason names the key, never its value. A refspec without a
destination, a negative refspec, and extra refspecs into
`refs/remotes/<remote>/` are fine.

Landed means an ancestor of `<remote>/<branch the repository ships from>`, the
same branch [`vat ship`](#vat-ship) judges against. A squash-merged or rebased
branch has not landed. The plan reads the cached tracking ref, and a missing one
is `blocked`. `--apply` instead judges against the commit `git ls-remote --heads`
reports for that branch in this run: a target the remote no longer has, or whose
reported commit is not present after the fetch (the remote moved during the run,
or the refspecs do not cover it), makes the repository's git items `blocked` the
same way. Every
git command clean runs sets `GIT_NO_REPLACE_OBJECTS=1` and runs without the
repository-local variables Git names (`git rev-parse --local-env-vars`), so a
local replacement object, an inherited `GIT_GRAFT_FILE` or `GIT_SHALLOW_FILE`,
or configuration passed through the environment cannot make work look landed.
Each runs with `core.fsmonitor=false` in effect, so a status read starts no
configured file-system monitor program; other vat commands that read status
still start one, as `git status` does. A
repository whose common directory has a non-empty `info/grafts` file has its git
items `blocked`.

Every git command clean runs also sets `GIT_NO_LAZY_FETCH=1`. A partial clone,
one where any remote has `promisor` true or a `partialclonefilter` key, or where
an `extensions.partialclone` key is present (an empty value counts), read in the
main worktree and in every linked worktree because a worktree can carry its own
configuration, is not judged at all: a lookup there could
fetch a missing object, and a Git too old to know that variable would. Its
trees, worktrees, branches and an existing stash are listed as `blocked` from
refs alone, in the plan and in apply, and it is never fetched.

| Flag | Effect |
| --- | --- |
| `--apply` | fetch, then remove landed linked worktrees, landed local branches and their remote counterparts, and the containers, networks and images of compose projects wholly inside the workspace |
| `--data` | with `--apply`, also remove ignored files inside removed worktrees and the projects' volumes. **This is not recoverable.** |
| `--remote <name>` | the remote whose branches count as landed |

What it removes, each only when every condition holds:

- **A linked worktree**: not the main worktree, the root, a governed repository's
  path, or the directory the command runs in; not locked (a locked one is still
  inspected: unfinished work in it is `unlanded`, and a clean, landed one is
  `retained`, never unlocked); its HEAD (branch or
  detached) has landed; `git status --untracked-files=all
  --ignore-submodules=none` is empty; no operation in progress; its index
  marks no path assume-unchanged, and no skip-worktree path exists on disk
  (status cannot see an edit under either, so such a tree is `blocked`; a sparse
  checkout whose skipped paths are absent is unaffected). One holding
  ignored files is `held` without `--data`; the report gives their count, never
  their names. One whose ignored content holds a `.git` entry at any depth, in any
  case (`.GIT` too, and whatever the file system resolves as `.git`), is
  `held` with `--data` too: an ignored path holds another repository, and clean
  never deletes one. Right before removal its status, ignored files, index flags and
HEAD are read again; a HEAD other than the one inspected makes it `blocked`.
  A linked worktree at the root or a governed repository's path is always
  `retained`, locked or not, and never unlocked; its work is first reported as
  a main tree's is (uncommitted or untracked paths, an operation in progress,
  commits of its HEAD on no remote-tracking ref), without counting stashes
  again and without holding its HEAD to the landing target.
Removed with `git worktree remove <path>`, never `--force`.
- **A local branch**: not protected, not checked out in a worktree that stays,
  and landed. Strictly behind the target, it goes. Level with the target, it
  goes only when its reflog shows it moved or its upstream is `<remote>/<same
  name>`; otherwise it is `retained`, because it may be new. Deleted with
  `git update-ref -d refs/heads/<name> <tip>`, which refuses if it moved.
- **Its remote counterpart**: only when its configured upstream is
  `<remote>/<same name>`, the live tip equals the local tip, and the remote has
  exactly one push URL equal to its fetch URL. Deleted first, with
  `git push --force-with-lease=refs/heads/<name>:<tip> <remote> :refs/heads/<name>`,
  so the server refuses if a teammate pushed. When it cannot be deleted for any
  reason, the local branch stays and both are `blocked`.
- **Docker**: a compose project is in scope when one of its containers has a
  working directory at or below the root or a registered linked worktree, and no
  container of that project name has one outside. Containers are stopped, then
  removed; networks and images go unless an outside container uses them. Volumes
  carrying the project's label, and volumes carrying the engine's
  `com.docker.volume.anonymous` label that only the project's containers use,
  go only with `--data`. Any other volume the project uses, an unlabeled named
  volume included, is `retained`: vat cannot tell whose it is. An engine that
  does not label anonymous volumes leaves them retained. A volume whose
  containers are already gone can no longer be placed, and shows only as a
  coverage line. The inventory is read again right before each single
  removal (stopping and removing one container count as one), each resource
  is re-inspected by ID on that reading, and
  the project is placed again from it: one no longer wholly
  inside the workspace, or whose containers can no longer be placed, has its
  remaining items `blocked` and nothing more of it is removed. A project with
  no container left counts as placed only when this run removed every
  container the plan listed for it, and once one of its containers is
  `blocked`, every remaining item of the project is `blocked` too, because the
  project could not be removed completely. Each resource's
  ownership is judged again on what that fresh inventory holds under its key
  (project label, anonymous label, the containers using it): one that no longer
  passes, such as a volume recreated under the same name without the project's
  label or with another project's, is `blocked` because it changed since it
  was inspected, and is not removed. An anonymous volume, placed through the
  containers using it, passes only when this run removed every one of them and
  no container uses it now. No force flag,
  no prune. The engine is chosen once per run, the inspection after the
  removals included, the way the docker command line chooses it: `DOCKER_CONTEXT` when set, else `DOCKER_HOST`, else the current
  context. Every later docker command names that engine with `--host` and runs
  without `DOCKER_CONTEXT` or `DOCKER_HOST` in its environment, so the engine
  classified as local is the engine acted on.

Protected branches, never removed locally or remotely: the landing target, the
branch `refs/remotes/<remote>/HEAD` points at, the workspace default branch,
`main`, `master`, `dev`, `develop`, `staging`, `production`, `release`, every
name under `release/` at any depth (these built-in names in any case, so `Main`
and `RELEASE/1.0` too), and every value of the repeatable local git config key
`vat.cleanKeepBranch`, a `path.Match` glob on the full branch name
(`git config --add vat.cleanKeepBranch 'spike/*'`). A malformed pattern blocks
the repository's branch items. A protected branch that would otherwise be
removable is listed as `retained`, reason protected, in the plan and in apply.
A protected branch that is checked out in no worktree, has not been judged
landed, and holds commits on no remote-tracking ref is listed as `unlanded` with
the count, in the plan and in apply, and fails the run. When that count cannot
be read, the branch is listed as `blocked`. A protected branch whose commits are
all on a remote-tracking ref but that has not landed on the landing target is
not listed and does not change the exit code: a protected name is long-lived by
design, not finished work waiting to land. In a repository with a non-empty
`info/grafts` file a protected branch that is checked out in no worktree is
listed as `blocked` instead, whatever its commits.

When several inspected entries (the root, governed repositories, their linked
worktrees) share one Git common directory, they are inspected once, and every
entry's landing target and the workspace default are protected there. Landing
is named by the target of the entry that owns the main worktree; when the
entries' targets differ, work must be an ancestor of every one of them, a
branch's tip and a linked worktree's HEAD, detached or not, alike.

Never removed: the main worktree and its current branch, an unpushed commit, an
unmerged branch, a stash, a dirty tree, a locked or missing worktree (never
`git worktree prune`, never `git worktree unlock`), a remote branch with no local branch (counted under
coverage), and any docker resource on a remote engine or that cannot be placed
inside the workspace. A missing docker binary or an engine that does not answer
is one coverage line, never a claim that nothing is there.

What the judgement does not cover: tags, reflog-only commits, submodules,
repositories the workspace does not govern, and the rest of the machine.
Removing a branch or a worktree also drops its reflog, and clean does not judge
reflog-only commits: a commit named only by that reflog is named by no ref
afterwards, and survives only until git collects unreachable objects.

Every recheck runs right before its removal command, but the window between the
last recheck and the removal cannot be closed from outside git and docker: a
change made in that instant is not seen. For docker that window is one docker
command wide: the inventory read just before the removal.

| State | Meaning |
| --- | --- |
| `removable` | the plan would remove it |
| `removed` | `--apply` removed it |
| `held` | data that needs `--data` |
| `retained` | kept on purpose; not a failure |
| `unlanded` | work that has not landed |
| `blocked` | could not be proven, or the remote refused |
| `failed` | a removal errored |

It exits `0` only when no item is `removable`, `held`, `unlanded`, `blocked` or
`failed`, and `1` otherwise. Every item is reported in one run. A workspace
whose `requires.vat` excludes the running version is refused, plan and apply
alike, exit `1`, with the hint to run `vat repair`. It exits `2` on a usage
error: an argument, `--data` without `--apply`, or a `--remote` value that is not
a plain remote name (`^[A-Za-z0-9][A-Za-z0-9._-]*$`); the message never repeats
the value, which could be a URL carrying a credential.

```console
$ vat clean
Plan from the refs last fetched; nothing was changed. --apply fetches first, then removes.
api
WARN  branch topic              removable: landed on origin/main
WARN  remote-branch origin/topic  removable: level with the local branch, which landed
FAIL  branch wip                unlanded: not on origin/main; a squash or rebase does not count
SKIP  coverage                  docker: not installed, so no container was inspected
2 removable, 0 removed, 0 held, 0 retained, 1 unlanded, 0 blocked, 0 failed
```

Under `--json` the result is `{"items": [...], "coverage": [...]}`, both arrays
always present. Each item has `kind` (`worktree`, `branch`, `remote-branch`,
`stash`, `commits`, `tree`, `container`, `network`, `image`, `volume`),
`repository` (`.` for the root, empty for docker), `name`, `state` and
`reason`.

## vat exec

```
vat exec [--group <g>] [--role <r>] [--only <names>] [--checks]
         [--jobs n] [--timeout <duration>] [--keep-going=false] -- <command>
```

Runs a command in every selected repository, in parallel, with per-repository
results. A failure in one is never hidden by success in another.

A job stopped by `--timeout` or by Ctrl-C is reported as timed out or
interrupted rather than as the signal that killed it, which renders as an exit
status of `-1` and says nothing about what happened.

**Your command is executed directly, not re-parsed by a shell.** Quoting
survives, so `-- git commit -m "wip; cleanup"` commits with that message rather
than also running a second command. Ask for a shell explicitly when you want
one: `-- sh -c 'for f in *.go; do echo $f; done'`.

`--checks` runs each repository's own canonical checks from the manifest instead
of a command you supply — how to ask "is everything still green?" without
knowing what each repository uses to answer that. Those are shell fragments by
contract and do run through a shell.

`--keep-going=false` abandons the remaining repositories after the first
failure; they are reported as skipped, which is neither a pass nor a failure.

A `--group` or `--role` that matches no repository is an error, not an empty
run — in CI an empty run is a green build that tested nothing.

---

## vat repo

```
vat repo list    [--group <g>] [--role <r>] [--archived] [--format tsv]
vat repo add     <name> --origin <url> [--role <r>] [--group <g>] [--branch <b>]
                        [--checks <cmds>] [--access <a>] [--description <text>]
                        [--required=false] [--path <dir>] [--no-clone]
vat repo new     <name> [--role <r>] [--group <g>] [--branch <b>] [--checks <cmds>]
                        [--access <a>] [--description <text>] [--private]
                        [--remote <url>] [--no-remote]
vat repo adopt   <directory> [--role <r>] [--group <g>] [--branch <b>]
                        [--checks <cmds>] [--access <a>] [--description <text>]
                        [--required=false]
vat repo remove  <name> [--delete] [--force]
vat repo archive <name>
vat repo unarchive <name>
vat repo rename  <old> <new> [--keep-path] [--origin <url>] [--plan]
```

Every mutation moves the manifest, the `.gitignore` exclusion, and the generated
harness together, because changing one without the others is the failure mode.

`repo list --json` adds `workspace_default_branch` and `effective_branch` to
each repository's existing fields. The effective branch uses the repository's
override when present and otherwise the workspace default.

A repository name may hold only letters, digits, `.`, `_`, and `-`, and `new`
checks it before it creates anything. `adopt` refuses a directory that resolves
outside the workspace, which a symlink can do while looking as though it does
not. The name becomes both a directory and,
through `remote_template`, part of a URL.

Every flag is validated before anything is created, so a typo cannot leave a
directory behind that is in neither the manifest nor `.gitignore`.

`rename` moves the manifest entry, the directory, the `.gitignore` exclusion,
`policy.brain.repo` when the repository is the knowledge layer, and the
generated contracts together. `--origin` records the URL a repository answers to
after a rename on the forge; the clone's remote is never rewritten, because a
remote that does not match the manifest is a supply-chain signal and vat reports
it rather than smoothing it over. `--plan` reports every effect and writes
nothing.

A repository enrolled in an **open** changeset is refused. That record claims
which revisions were proven together, so a rename would either leave it pointing
at a repository that is gone or rewrite a claim about the past. A closed,
rolled-back, or abandoned record describes the past under the name it used then
and is left alone.

`list --format tsv` writes name, role, group, branch, state, and origin
separated by tabs, with no header and no alignment. The aligned table is for
people and changes shape with its content; JSON needs a parser. A shell script
replacing a hand-maintained roster file should not have to reach for one to read
the roster that replaced it. Check the exit status: a roster that could not be
read must not be indistinguishable from a workspace governing nothing.

`new` initialises the repository locally with a starter harness, commits it,
creates the remote through the GitHub CLI unless `--no-remote`, and enrols it.
A credential repository is created with ignore rules that refuse plaintext by
default.

`adopt` reads what is on disk. Explicit flags win; anything not given keeps what
was discovered.

`remove` refuses while uncommitted changes, unpushed commits, or stashes exist.
Stashes are invisible to `git status`, which is exactly why they are the work
most often destroyed by a cleanup. `--force` overrides. `--delete` always
prompts, even with `--yes`.

`archive` keeps a repository in the record while excluding it from daily
commands — for a repository that is finished rather than gone.

---

## vat harness

```
vat harness render
vat harness check
vat harness roles
vat harness skills
vat harness role new  <name> [--writes <repos>] [--reads <repos>] [--model <m>]
                             [--effort <e>] [--description <text>] [--runtimes <list>]
vat harness skill new <name> [--description <text>] [--runtimes <list>]
vat harness adopt [--apply]
```

`render` writes the generated region of every `AGENTS.md` and every runtime
adapter. Content outside a generated region is never touched.

Repository regions point to the workspace's brain for wider context. The brain
repository instead identifies itself as that layer; it never emits a circular
`../<brain>` pointer or tells a session not to write to the repository whose
working permit it is reading.

A repository's `AGENTS.md` belongs in that repository's history: it is the
contract a session opened inside it reads, and it only travels with the clone
once it is committed. vat writes it and commits nothing, so every command that
renders one names it until it is committed — after that the line stops.

`role new` creates a runtime-neutral role under `.agents/roles/`. A role
defaults to **read-only**: write access is granted by naming the repositories it
may change, because a role that can edit anything is a role whose boundary
cannot be reviewed.

`skill new` creates a runtime-neutral procedure under `.agents/skills/`. A role
is who is running; a skill is a procedure loaded on demand. The body stays
canonical and each adapter carries a pointer to it, never a copy.

A skill renders adapters for Claude Code and Codex. `--runtimes` may select one
or both; a name that selects no supported skill adapter is reported at creation
rather than left for the next `vat lint`. The command also says when a skill has
no `--description`, because the description is the whole of what a runtime
advertises, and one invented here would satisfy `harness/skill-metadata` while
telling the runtime nothing.

`skills` lists what is defined, reporting the runtimes that actually render an
adapter rather than the `runtimes:` field, because those differ exactly where it
matters.

`adopt` moves a runtime's hand-written agent files into `.agents/` and generates
the adapters from them. Anybody who would benefit from vat's harness already has
agent files, written by hand into one runtime's directory, and copying them
across is where adoption usually stops.

It reports and writes nothing until `--apply`. A file vat generated is skipped,
and so is one whose canonical definition already exists — that is drift, which
`harness/adapter-drift` reports, and the canonical copy is the one file vat will
not overwrite. An adopted role records the runtime it came from and no other,
because a bare `model` is honoured only by a role targeting one runtime and
claiming a second would name a model that runtime cannot resolve. It grants no
write access, matching what a role with no declared write target gets.

A header key the canonical format has no field for is reported rather than
discarded in silence — the runtime the file was written for may well honour it,
and rewriting somebody's file while dropping half its header is the quiet kind
of data loss. It is said before `--apply` as well as after.

Only the Markdown adapters are candidates. A Codex adapter keeps its prose
inside a TOML string, and turning that back into a body is a conversion with
judgement in it.

A role or skill name may hold only letters, digits, `-`, and `_`. It is pasted
into a path in `.agents/roles/`, in `.agents/skills/`, and in every runtime's
adapter directory, and adapters are written whole rather than into a marked
region.

---

## vat brain

```
vat brain init      [directory]
vat brain new       <goal|gap|decision|memory> --title "..." [--claim <kind>]
                    [--owner <repo>] [--source-path <p>] [--source-external]
                    [--source-url <url>] [--source-quote "..."] [--axis <a>]
                    [--refs <ids>] [--id <id>]
                    [--body-stdin] [--set key=value]...
vat brain build
vat brain check     [--only <rule>] [--list] [--fail-on-warning]
vat brain query     <terms...> [--all] [--limit n]
vat brain list      [--status <s>] [--kind <k>] [--where key=value]... [--json]
vat brain review    [--overdue] [--drifted] [--limit n]
vat brain sweep     [--apply]
vat brain promote   <id...> | --owner <repo> [--reverified]
vat brain supersede <old-id> <new-id>
vat brain quarantine <id> --reason "..."
vat brain revoke    <id> --reason "..."
vat brain resolve   <id> [--reason "..."]
vat brain archive   [--apply]
vat brain adopt     <repository-name>
```

`new --owner <repo>` records the owning repository's current revision as
`source_ref` for any claim kind, including records without `--claim`.
`--claim current-state` requires `--owner` and adds `observed_at`; historical,
intent, and records without a claim kind gain no observation date or expiry
from an evidence pin. Records enter as `provisional`.
`new` writes optional `recorded_by` from git `user.name` and `user.email` in
the brain repository as `Name <email>`; unset identity is omitted, including
when git is unavailable.

`new --body-stdin` reads the body from standard input and writes the heading
`# <ID> — <title>` ahead of it, the same heading the default body has; a body
carrying its own H1, or an empty one, exits `2`. `--set key=value` adds a header
key vat does not define, always as a string, and may be repeated; an empty key,
a key given twice, and a key vat defines (`status`, `reviewed_by`, …) exit `2`,
all named in one run. A refusal names the flag by position (`--set #2`) and
never repeats the argument, which may be a copied token; a key is named only
when the credential scan finds nothing in it. A defined field that has its own flag is refused with that
flag named: `--set source_url=...` points at `--source-url`, and
`--set source_quote=...` at `--source-quote`. `--source-external` writes `source_external: true` and no
`source_ref`, and cannot be combined with `--owner`. Before anything is written,
the whole record — title, body, every header value — is checked for the
credential shapes `brain/record-secret-suspected` knows; a match exits `1`,
names only the kind and line, and writes nothing. The title is checked on its
own first, because it also becomes the file name; a match there names the kind
and says it is the title. Without `--body-stdin` the
default body is unchanged.

`--source-path` requires `--owner` and additionally pins the file the record
was read from; vat refuses a path the repository does not hold at that revision.
For current-state claims pinned to a repository alone, the only question a
later run can ask is whether the repository moved — which in an active one is
always yes. Pinned to a file, it can ask whether *this* claim's evidence moved,
and `brain/source-revision-drift`
stays silent when it did not.

`--source-url` and `--source-quote` record evidence for a claim read from
something that is not a repository: the address, and the source's own words.
`new` refuses an address that is not an absolute `http` or `https` URL with a
host, or that carries user information, and writes nothing. Neither flag sets
`source_external`; `brain check` reports both fields' absence only when
`policy.brain.require_external_evidence` is set (in a standalone brain, the
marker's `require_external_evidence`).

`query` searches a deliberately narrow surface. `--all` widens it to history,
archives, and terminal records — for auditing why something was decided, rather
than asking what is true now.

When `--limit` cuts the results, the closing line says so — `15 of 42 results;
27 more past the limit` — because a cut nobody can see reads as the whole
answer. `--json` remains the array of hits shown (`[]` when empty); each hit
gains a `citable` boolean, with all existing fields preserved. A consumer that
needs to know whether it was cut asks for a larger `--limit`.

`query` evaluates citability at read time. Only active records are citable;
current-state claims additionally need a readable observation date no older
than `policy.brain.stale_after_days` (equality is allowed). An active claim
outside that window is warned as `expired` and loses the citable ranking bonus.
Its stored status remains `active` in JSON and on disk. Historical and intent
claims are unaffected by age. No query rewrites a record.

`review` lists two things that need different work: a record whose status asks
for judgement, and an active claim whose evidence moved. It orders both by
priority — how many records cite the claim, weighted against how long it has
gone unverified — and `--drifted` narrows to the second.

A drifted claim stays `active` and stays citable. A revision moving is not a
claim becoming false, so listing it here is not demoting it; `source` in the
`--json` output is `queue` or `drift` so a consumer can route each to the work
it actually needs. Every queue and drift row includes `kind`, so consumers can
identify goals directly; empty review results are `[]`.

Drift rows additionally carry an `evidence` object with `repo`,
`pinned_revision` (the recorded pin, including any abbreviation),
`head_revision` (the full HEAD revision observed during the check), and
`source_path` when a file was pinned. If the pin no longer resolves,
`pin_unresolvable: true` is included; HEAD is still captured when readable,
or is an empty string when unavailable. Queue rows omit `evidence`.
This is an additive JSON field; `why` and human output are unchanged.

`check` ends with the commands that clear the findings needing no judgement,
and how many of them each clears. The remedy is named on every finding line too,
but the states these rules report accumulate — a workspace measured while
`brain/terminal-unarchived` was written held forty-nine of them — and a reader
should not have to count forty lines to learn that one run of `archive` ends
them.

`build` renders `CURRENT.md` and `graph.json` from the records and workspace
policy. `graph.json` carries graph `schema_version: 2`, the window
`stale_after_days`, `citable_until` on dated current-state nodes, and
`content_hash` on every node, so an index re-reads only the records that changed.
A node also carries, when the record has them, `claim_kind`, `date`,
`promoted_via`, `source_external`, `source_url`, `source_quote`, and
`extensions` — the record's undefined header keys, for display only. An
extension value JSON cannot hold is reported by `brain check` as
`brain/record-malformed` and left out of the graph.
Both are projections: a hand edit is drift, and the next build overwrites it.
`CURRENT.md` shows expiry dates and routes active current-state claims without
readable observation dates to **Needs attention**. Compare expiry dates with
today before citing. Neither projection carries a build clock or live
citability boolean; query computes citability at read time. Repeated builds
with unchanged records and policy change nothing. Changing the workspace window
causes projection drift until a rebuild; lint repair uses that same policy.

Because the hash covers the record file, `graph.json` moves whenever any byte of
any record moves — a typo fix included, even though nothing the graph projects
has changed. A commit that edits a record and does not rebuild leaves
`vat lint` reporting drift.

`sweep` lists proposed demotions; `--apply` writes them.

`promote` takes several identifiers, and `--owner <repo>` selects everything one
repository is canonical for — one merge into an active repository is what puts
twenty claims up for re-verification at the same moment. Every record is judged
separately, every refusal is reported rather than stopping the run, and the exit
code is non-zero if any refused. Every record must satisfy the promotion gate.

`promote` refuses a current-state claim with no `owned_by` and no `source_ref`.
For current-state claims, it also refuses to move the observation date forward
unless the evidence is demonstrably unchanged — the owning repository is still
at the pinned revision — or you pass `--reverified` to state that you re-read
the source yourself, in which case the claim is re-pinned to the revision you
read. When `policy.gates.brain_promote` is `manual` or `agent`, a complete git
identity (`user.name` and `user.email` in the brain repository) is required.
`reviewed_by` is written as `Name <email>` for that promotion; under `auto`,
unset identity (including unavailable git) removes any earlier `reviewed_by` so
the new promotion is not attributed to an earlier reviewer. Identity cannot be
supplied as a flag. Under `agent`, every non-goal record needs a source pin
with a path whose file exists at the revision being recorded; current-state
claims also require a readable source HEAD, including with `--reverified`.
Non-goal `source_external` records and sources outside `vat.yaml` cannot be
agent-promoted because their pinned evidence cannot be checked. Under every gate,
non-current-state records retain their original pin even with `--reverified`;
the agent gate checks the path at that pin without comparing it with HEAD.
Goals use the manual conditions even under `agent`. Each successful promotion
writes the configured gate as `promoted_via` (`auto`, `manual`, or `agent`),
replacing an earlier value; a refused promotion leaves the record unchanged.

`supersede` leaves the replacement `provisional` when
`policy.brain.require_promotion_gate` is set, so a new decision still crosses the
gate rather than becoming canonical on its way past.

`quarantine`, `revoke`, and `resolve` are the rest of the lifecycle. A
quarantine or a revocation must state a reason: a withdrawal nobody explained
cannot be reviewed later. An end state is one-way — none of these commands, and
not `promote`, will reopen one.

`adopt --plan` writes nothing at all — not the marker, not the projections, not
the manifest — and groups what adoption would find: how many records cannot be
read, how many carry a status this schema does not have, how many relations are
one-sided, which projections vat did not write, and which directories under
`memory/` are shaped like a session journal rather than a reusable observation.
Each group says whether its shape is mechanical. It proposes no mapping: a
knowledge repository is the one thing in a workspace whose content no tool
should reinterpret, and the value is making the work countable.

`adopt` declares which governed repository holds the knowledge layer. It writes
the `.brain` marker, because a repository declared as the brain and left without
one is a repository every other command still calls uninitialised, and it builds
the projections, because marking it makes their absence into drift and a
generated file is vat's to write. Nothing else is written: an existing
repository is brought under the rules gradually, not scaffolded in one pass.

`build` and `adopt` write a projection only when the file already at that name
is empty or carries vat's own provenance — see [SPEC.md](SPEC.md) §5.7. A
knowledge repository older than vat usually keeps a `CURRENT.md` of its own, and
it is typically the most valuable file in it. Such a file is reported as left
alone and kept exactly as it was found; `vat lint` reports the same state as
`brain/projection-unmanaged`, whose remedy is to move or delete the file, not to
run a build that will not touch it.

The generated `CURRENT.md` also routes to each maintained root view that exists:
current state, goals, gaps, execution order, decisions, reviewed observations,
and the agent operating model. `STATUS.md` is the standard current-state name;
an adopted brain that already uses `PORTFOLIO_STATUS.md` keeps that name and is
routed there when `STATUS.md` is absent.

Every `vat brain` command refuses a repository that has no marker, naming
`vat brain init` and `vat brain adopt`. Without that refusal `vat brain build`
wrote an index into a directory that is not a brain.

**A brain without a workspace.** The brain a command acts on is, in order: the
directory named by `--brain-dir`; otherwise the brain the workspace declares;
otherwise, only when there is no `vat.yaml` above the current directory, the
nearest directory upward holding a `.brain` marker. A `vat.yaml` that exists
and fails to load is reported, never passed over for a marker, because that
would run a governed brain under the wrong policy. For `--brain-dir` the
workspace is looked for upward from the named directory, not from the current
one, and again from where its symbolic links lead, so neither where vat is run
from nor a link placed outside the workspace can change who governs a brain; a `vat.yaml`
found there that fails to load is reported the same way. `--brain-dir` naming
that workspace's own brain — the same directory, however it is spelled — keeps
the workspace; naming any other directory makes it standalone.

A standalone brain runs under the `policy` block of its marker (see
[SPEC.md](SPEC.md) §5.1); a key the marker does not declare takes the default
`promotion_gate: manual`, `stale_after_days: 90`, `review_sla_days: 30`,
`require_promotion_gate: true`, `require_external_evidence: false`. Where a
workspace governs the brain, its `vat.yaml` policy wins entirely, defaults
included, and `vat doctor` warns about each marker value that disagrees. An invalid marker policy is refused with
every bad key named.

`vat --brain-dir <dir> brain init [directory]` scaffolds at `<dir>`, which is
the write boundary in this mode: `directory` is taken relative to it and may not
leave it, through `..` or a symbolic link. Without a workspace the marker it
writes carries the policy block with every default spelled out. In either
mode, every file `init`, `new`, and `archive --apply` write under a brain must
resolve inside that brain once the symbolic links already on disk are
followed; a linked `history/` or `decisions/` pointing elsewhere makes the
command exit `1` before it writes anything. Outside a
workspace, `vat brain init` without `--brain-dir` exits `2` and says to pass it.

What needs a repository list is refused on a standalone brain, exiting `2`:
`new --owner` and `--source-path` (so `--claim current-state` too),
`review --drifted`, and `adopt`. `review` without `--drifted` lists the
lifecycle queue alone. Under the `agent` gate a non-goal record is refused,
because its evidence must be read from a governed repository; goals still
follow the manual conditions, and the manual gate still requires a git identity.

`archive` moves superseded, revoked, and resolved records into `archive/`,
repointing the relative links inside them. Nothing is deleted and an archived
record is still loaded, so its supersession chain is still checked from both
ends; `--apply` writes the moves. Every destination is checked first — one
already taken, or one a symbolic link carries outside the brain, exits `1` —
so a refusal moves no record.

`check --list` names every rule it can report, and `--only` narrows a run to
one class while you work through it. `--only` matches a substring, so
`--only claim` selects a family — and a value matching no rule at all is
refused rather than reported as a clean run, because a mistyped selector in CI
buys a green build that checked nothing. The rules are tabulated in
[BRAIN.md](BRAIN.md).

`list` prints every record, archived ones included, ordered by `id` then
`path`. Every filter must hold: `--status` and `--kind` match exactly, and the
repeatable `--where key=value` matches an extension key to an exact string
value — a key no record carries lists nothing, and a key vat defines is
refused. An unknown status or kind, a malformed `--where`, or a positional
argument exits `2`. Citability is judged at read time, as in `query`.

`--json` prints one object, `{"records": [...], "skipped": [...]}`, both always
arrays. Every record carries every field:

| Field | Value |
| --- | --- |
| `path` | relative to the brain root |
| `id`, `kind`, `status`, `claim_kind`, `title`, `date`, `observed_at` | as in the record; empty string when absent |
| `citable` | whether the record may be cited now |
| `citable_until` | the last citable day of a dated current-state claim, else empty |
| `supersedes`, `superseded_by` | the replacement chain; an array and a string |
| `extensions` | every header key vat does not define, as written; `{}` when none |
| `source_external` | whether the evidence is declared outside the workspace |
| `source_url`, `source_quote` | the external evidence fields; empty string when absent |
| `promoted_via` | the gate that promoted the record (`auto`, `manual`, `agent`); empty when it was never promoted or was promoted before the field existed |

A file that cannot be read as a record is listed under `skipped` with its
`path` and a fixed `reason` that never quotes the file. The records that could
be read are still printed, the skipped paths are named on stderr, and the
command exits `1`; an empty listing exits `0`.

`check --fail-on-warning` exits `1` when any selected finding is a warning,
as it already does for an error; every finding is still printed first, and the
human report and the JSON array are unchanged. Only the rules `--only` selected
count. `--list` ignores it and exits `0`. Without the flag a warning alone
exits `0`. A job that revokes or supersedes records and runs check with this
flag must also run `vat brain archive --apply`, or
`brain/terminal-unarchived` stops it.

`check` reports `brain/record-malformed` for a file it cannot read as a record
and keeps loading the rest, and `brain/record-secret-suspected` for a record
that appears to carry a credential in its body or in a header key vat does not
define. The second names the line or the key and the kind of credential, never
the value. Neither quotes the header: a finding names the line and the class of
problem, and names a key only when the credential scan finds nothing in it.

`adopt` points the workspace at an existing knowledge repository and reports
which records do not yet meet the schema. Nothing is rewritten.

See [BRAIN.md](BRAIN.md) for the record schema and the full lifecycle.

---

## vat changeset

```
vat changeset new       "<objective>" [--repos a,b] [--non-goal "..."]
                                      [--contract "..."] [--decision <ids>]
vat changeset add       <id> <repo>...
vat changeset status    <id>
vat changeset verify    <id> [--timeout <duration>]
vat changeset show      <id>
vat changeset list      [--open]
vat changeset close     <id> --acceptance "..." [--approved-by <name>] [--force]
                                      [--knowledge <ids> | --no-record "<reason>"]
vat changeset record    <id> (--knowledge <ids> | --no-record "<reason>")
vat changeset record    --closed-before <YYYY-MM-DD> --no-record "<reason>" [--apply]
vat changeset abandon   <id> [--reason <text>]
vat changeset undo-plan <id>
vat changeset rollback-lost [<id>] --reason "<text>" [--apply]
```

`new` requires an objective. The objective is the one claim the record makes,
which is the same reason `--acceptance` may not be empty when closing.

`new` and `add` record where each repository stands before the change begins,
because after it lands that can no longer be observed. `add` refuses once the
changeset is closed or abandoned: enrolling a repository afterwards rewrites the
one claim the record exists to make. A repository with no commits is refused
too: the return point is the one field enrolment exists to capture.

The workspace root is enrolled as `.`, and it is the only name that resolves
outside `repos:`. A contract change usually starts in the control plane — the
manifest, a role, a generated region every repository reads — and recording the
products without it left the one revision nothing could roll back to out of the
record. It is verified by `workspace.checks` in vat.yaml, and `vat ship` judges
its landing against the same `origin/<default_branch>` as any other participant.

Because the record itself is written under `changesets/` in the workspace root,
enrolling `.` means committing the record before `verify` — the same rule every
other participant is held to, arriving one step earlier.

`status` is the preflight. It reports where every participant stands and
commits nothing, distinguishing six states: `uncommitted` (a dirty tree, so no
result would describe a revision), `unverified`, `moved` (verified, and the
repository has moved on since), `unverifiable` (no canonical checks declared),
`verified`, and `landed`. When trees are dirty it prints the commits needed, in
enrolment order — adopting the harness dirties every governed repository at
once, and the order was previously discoverable only by running `verify` and
reading the failures. It exits 0 either way: it is a report, not a gate.

A failing check records a bounded tail of its output in the changeset, redacted
and marked when it was cut. `detail` alone is the command's first line, which
for most test runners is a progress bar, and a record that can prove a failure
but not explain it has kept the half nobody needs. A passing check records no
output: this is a completion record, not a log.

A participant that declares no canonical checks is recorded as `unverifiable`
with the reason, rather than left with an empty check list that reads the same
as work in progress.

`verify` runs each repository's canonical checks and records the outcome against
the exact revision it ran on. Four conditions stop a repository being entered at
all — no canonical checks, a dirty working tree, a clone that is not there, a
participant no longer in the manifest — and those are counted apart from a check
that ran and failed. Both stop the changeset, and they are not the same fact:
one is evidence that something broke, the other is the absence of any evidence.
The specific reason is printed beside each repository. It refuses on a dirty
working tree, because results recorded against a revision that does not describe
what was tested are worse than none, and refuses on a changeset that is already
closed. A dirty tree is named, not merely announced: the refusal lists what git
reports as changed, bounded, because otherwise the answer is usually the
`AGENTS.md` vat rendered and nothing said so.

`close` requires `--acceptance`, and it must describe something end to end.
Only open or verified changesets may be closed. Closed, abandoned, and rolled-back
changesets are refused with usage exit code 2 naming the status, even with
`--force` or knowledge flags; the record is left unchanged.
It optionally accepts `--knowledge <ids>` or `--no-record "<reason>"` to record
what knowledge the change produced before closing.

`record` accepts exactly one of those flags on an open, verified, or closed
changeset. It refuses abandoned and rolled-back changesets. `--knowledge` appends
comma-separated produced brain record identifiers to `knowledge` without
duplicates, preserving the authorising `decisions` links from `new`; when a brain is
declared, every identifier must resolve to an existing record, and a refusal
lists all unresolved identifiers. `--no-record` sets a non-empty reason for
producing no record. Recording knowledge clears that reason; `--no-record`
is refused as a usage error naming the existing identifiers once knowledge
exists. The flags are mutually exclusive, and an explicitly empty
list or reason is a usage error. Refusals leave the changeset unchanged.
Knowledge recording preserves the objective, acceptance, and completion evidence.

`record --closed-before <date> --no-record "<reason>"` settles many records at
once: every changeset with status `closed`, a `closed_at` strictly before the
date (the day itself is excluded), and neither `knowledge` nor
`no_record_reason`. One reason for many records is the person's own statement
about each of them, so repair and hooks never run it. Without `--apply` it lists
each candidate and writes nothing; with `--apply` it writes the reason. Every
record it looked at is reported. Text prints one line for each record that is
settled, skipped, conflicted, or failed, and one count line per reason for the
records it does not apply to: not closed, closed on or after the date, already
has knowledge, already has a reason. A record whose `closed_at` is not a
`YYYY-MM-DD` date is skipped, so is a record that does not load, and so is a
record whose bytes differ from what vat would write for it — a hand comment,
hand formatting, or reordered keys — because a whole-record save would rewrite
more than the one field; use `vat changeset record <id>` for it. A record that
changed between the read and the write, or that vanished or became unreadable,
is conflicted and keeps the edit. Any other failure to write is reported on that
record as failed. One record's failure never ends the run: the rest are
processed, the report prints with what was already written, and the command
exits 1 when any record conflicted or failed. An identifier, `--knowledge`, a
blank reason, or a date that is not a real calendar day is a usage error.
`--json` prints `applied` and the `written`, `skipped`, `conflicted`, `errored`,
and `not_applicable` lists, which together name every changeset with its reason.
With `--json`, stdout holds that one document and nothing after it, also when the
command exits 1; the sentence that sums up a failure is printed in text only.
The replacement is written to a temporary file first, and the comparison runs
right before the rename. The single-record writers hold no lock, so neither does
this command, and an edit that lands between the comparison and the rename is
not detected.

`changeset/closed-unrecorded` warns when a closed record has neither knowledge links nor a
reason. Authorising `decisions` alone do not satisfy it. The remedy is `vat changeset record <id> --knowledge <ids>` or
`vat changeset record <id> --no-record "<reason>"`; warning alone exits 0.

`show` prints the objective, the status, the acceptance, the authorising decision links,
the produced knowledge links, the no-record reason, and the notes — which
is where `abandon --reason` is kept, because why work stopped is the whole value
of an abandoned record.

`list` marks a closure that waived the landing gate. A changeset closed with
`--force` is not the same fact as one whose revisions were verified and observed
on the branches they ship from, and which of the two it is is the whole of what
this record says.

`list --open` narrows to unfinished work in both renderings, so a CI job asking
for it in `--json` gets the same answer the table shows.

`undo-plan` prints the commands that would return every repository to its start
point, in reverse enrolment order. `vat` prints and never runs it. A repository
whose participant records `rollback_lost` gets a `#` line naming it and the
reason instead of a `git reset`, and the plan for the others is unchanged. The
command has no `--json` form.

`rollback-lost` records return points a person attests are lost, for every
changeset, or for the one `<id>` names. vat lists what is missing from this
clone; the person states what happened, in `--reason`, and a blank reason is a
usage error. A participant with a `rollback_point` and no `rollback_lost` is
listed only when its repository is cloned here, the clone is neither shallow nor
partial, the point is a full object id, and `git cat-file -e` answers that the
object is missing. A point that resolves is not listed. An uncloned repository,
a shallow or partial clone, an abbreviated id, and a lookup that fails for any
other reason are each skipped with why, never called lost. Without `--apply`
nothing is written; with it the reason goes into `rollback_lost` under the same
guards as `record --closed-before`: a record whose bytes differ from what vat
would write for it is skipped, with the advice to edit the record by hand and
set `rollback_lost` on that participant; one that changed between the read and
the write, or vanished, is conflicted and keeps the edit; any other write
failure is reported on that record, the run continues, and the command exits 1
when any record conflicted or failed. A participant is judged only when its
directory is the top level of a working tree of its own, so an empty `.git`
directory, and a bare repository by layout or by `core.bare`, is not cloned. A remote with `promisor` set, like a partial-clone
filter, makes a clone partial, and the lookup runs with `GIT_NO_LAZY_FETCH=1`,
so the preview fetches nothing. A record in which two participants share a name,
the empty name included, is skipped and named, also when none of its return points is lost, because a write
addresses a participant by name. Text prints a line
for each skipped, written, conflicted, and failed participant and a count line
per reason for the points it does not apply to (no return point recorded,
already recorded, nothing lost). It reports per return point, that is per
changeset and participant, because that is what it writes: its count lines and
the sentence that sums up a conflict or a failure count return points, not
records. `--json` prints `applied` and the `written`,
`skipped`, `conflicted`, `errored`, and `not_applicable` lists, each item naming
the changeset and the participant. The comparison and its limit are those of
`record --closed-before`, and so is the `--json` stream: one document and nothing
after it, also when the command exits 1. No field is added to the record.

See [CHANGESETS.md](CHANGESETS.md).

---

## vat ship

```
vat ship [<id>] [--remote <name>] [--offline]
```

Report, per repository, whether the revision a changeset verified has reached
the branch that repository ships from. `vat` pushes nothing and merges nothing:
this judges, the way `doctor` judges.

**With no identifier, the question is asked of the whole workspace**: is every
governed repository committed, on the branch it ships from, and level with that
branch on the remote. That is what "this round is closed" means, and a round
where a product went up while the knowledge repository stayed on one laptop is
not closed — so the brain and the workspace root are judged beside the products
rather than after them. Open changesets are reported and do not fail it: a round
can close with work still running, and failing there would make the gate
unpassable in any workspace that keeps one open.

```console
$ vat ship
OK    .                         level with origin/main at 3f9a1c2e
OK    payments                  level with origin/main at 8b74612d
FAIL  console                   2 commits exist only here, so this has not shipped
INFO  open work                 1 changeset still open: CS-0007

Result
FAIL  ship                      1 repository of 3 not closed
```

Under `--json` the workspace form returns `closed`, a `repositories` array, and
`open_changesets`; the changeset form returns what it always did.

The test is one git question — is the verified revision an ancestor of
`<remote>/<default-branch>` — so it has the same answer on GitHub, GitLab,
Gitea, and a bare remote on a server you own. A pull request is recorded as
evidence when you supply one and is never the gate; an open pull request is
precisely the state of not having landed.

```console
$ vat ship CS-0007
OK    payments                  landed on origin/main
FAIL  console                   9f2a1c4 is not on origin/main; verified but not landed

Result
FAIL  ship                      1 repository of 2 not landed
Land the outstanding work, then run this again.
```

| Exit | Meaning |
| --- | --- |
| 0 | every repository landed |
| 1 | at least one has not landed, could not be judged, or the changeset is not verified yet |
| 2 | no such changeset, none enrolled, or the changeset is already finished |

What was observed is written back to the changeset — `landed_on` and `landed_at`
per repository — including a partial result, because a half-landed change is the
state somebody needs to see the next morning.

A previous answer is cleared only by an observation that contradicts it. Failing
to *look* is not an observation: a run with no network, or one where a repository
is briefly not cloned, leaves the existing evidence alone. Clearing it there
would erase the record of a change that really had shipped, and no later run
could put it back.

"The ref is not here" and "the commit is not on it" are reported differently.
`<remote>/<branch>` missing from a clone means the question could not be
answered, not that the work failed to land, and the closing line says which of
the two it was.

`--offline` judges against refs already fetched, without contacting the remote.

`vat changeset close` refuses a changeset that has not landed, and points here.
`--force` still closes it, and `changeset/closed-unlanded` then reports the gap
rather than letting the waiver disappear.

---

## vat evidence

```
vat evidence new   <id> "<objective>" --repos a,b [--acceptance "..."]
                        [--non-goal "..."] [--contract "..."] [--refs <ids>]
                        [--changeset <id>] [--release-authority] [--markdown]
vat evidence show  <id> [--markdown]
vat evidence list
vat evidence check [<id>]
```

The contract a worker is given before it starts. `--markdown` renders the
briefing to paste into a session.

`check` with an identifier fails if no packet has it, rather than reporting
nothing: a merge gated on a packet that was never written must not pass.

An evidence or brain identifier may hold only letters, digits, `.`, `_`, and
`-`. Both become filenames.

`new` refuses to overwrite an existing packet: silently replacing the acceptance
criterion defeats the point of writing one down.

Release authority is false unless explicitly granted.

---

## vat metrics

```
vat metrics [--record] [--history]
```

`--record` appends a snapshot to `.vat/metrics.jsonl` so trends become visible.
A single reading says little.

A measurement with nothing to measure prints `—`, not a number. A median taken
over no claims, a failure rate over no checks, and drifted evidence over no
claims are not zero: printed as `0` and `0%` they are the most flattering
possible reading of a workspace that has verified nothing. Under `--json` the
populations are `claims_measured`, `checks_recorded`, and `brain_claims`, so a
consumer can tell an empty one from a genuine zero.

The rules run online, so `lint errors` and `lint warnings` are the numbers
`vat lint` prints. They were collected offline once, which skips every rule that
resolves a git revision — a workspace reporting 47 warnings was measured at
nought, and the rules being skipped were the ones that show the knowledge layer
decaying. `drifted evidence` counts those claims directly.

---

## vat fit

```
vat fit [--repos n] [--contracts n] [--people n] [--agent-sessions n]
        [--secret-repos n] [--decisions-lost]
```

Per-layer break-even verdict. Numbers are read from the workspace where they can
be: repository count and credential repositories from the manifest, contracts
from changesets naming two or more repositories, people from commit authors, and
agent sessions from whether any role is defined. A flag overrides what was read.

A layer the workspace already runs reads as `in use` rather than as advice. This
matters because several signals invert on success — a workspace that consolidated
its secrets into one credential repository reports one repository holding
secrets, which is below the threshold that justified consolidating them. The
question after adoption is whether a layer is still earning its keep, which
`vat metrics` measures over time, not whether to start it.

The knowledge layer's threshold is exact: a decision has already been lost, 5+
agent sessions per week, or 2+ people across 4+ repositories. Four sessions a
week is below it.

`--json` returns one object per layer with the fields `layer`, `adopt`,
`adopted`, `threshold`, `because`, and `command`.

---

## vat version

```
vat version [--short]
```

The build identity: the semantic version, the commit it came from, when it was
built, and the toolchain. A build with no linker stamps — one produced by
`go install` — falls back to the module version and VCS metadata the Go
toolchain records.

---

## vat upgrade

```
vat upgrade [--check]
```

Compare this binary against the newest published release and, when it is
behind, run the upgrade for however it was installed.

`requires.vat` cannot answer this question. It asks whether the binary is
acceptable to the workspace, and a range like `>=0.6.1 <0.7.0` stays satisfied
by 0.6.1 for as long as it stands — so every release inside the range arrives
unannounced to the people who wrote it. `vat doctor --network` reports that a
newer one exists; this is the command that acts on it, because diagnosis and
repair are separate here.

**vat replaces nothing itself.** Homebrew keeps a manifest of the files in its
Cellar and `go install` records the module version, so a binary that overwrote
itself would leave both describing a file they did not write. The installer is
asked to do its own job instead:

| Where the binary lives | What runs |
| --- | --- |
| under a Homebrew `Cellar` | `brew upgrade takealook97/tap/vat` |
| under a `go/bin` | `go install github.com/takealook97/vat/cmd/vat@latest` |
| anywhere else | nothing; the release to fetch is named |

The installer's output is captured and printed through vat rather than streamed
to the terminal, so a control character in somebody else's bytes is rendered
rather than executed.

```console
$ vat upgrade
WARN  vat                       running v0.6.1; v0.6.2 is published
INFO  running                   brew upgrade takealook97/tap/vat
```

The installer is classified by where the binary really lives: a link on PATH
is followed first, so a `go install` or Homebrew binary reached through one is
still recognised.

After a successful install, vat finds the new binary where the installer put
it, `go env GOBIN` or else the first `GOPATH` entry's `bin` for `go install`,
and `brew --prefix`'s `bin` for Homebrew, never through PATH, which can name a
different vat. It resolves that path's symbolic links once and uses the
resolved path for both calls that follow. It runs that binary's
`version --short`, and only when that answers a bare version newer than the
running one and the current directory is inside a workspace does it run that
binary's `vat repair` there, from the same working directory, with `--quiet`
passed on. A binary that fails `version --short` or answers anything but a
version is not newer. A version is the whole trimmed line: an optional `v`,
three dot-separated numbers, then an optional `-` part and an optional `+`
part, each made of non-empty dot-separated identifiers of letters, digits and
hyphens. `v0.9.1+`, `v0.9.1-` and `v0.9.1+a/b` are not versions, while
`v0.8.2-7-gaae7c2b` and `v0.8.2-7-gaae7c2b-dirty` are. Otherwise it prints
`run vat repair in each workspace`. A failed repair is reported apart from the
install, which still succeeded, and exits `1`.

```console
$ vat upgrade
WARN  vat                       running v0.9.0; v0.9.1 is published
INFO  running                   go install github.com/takealook97/vat/cmd/vat@latest
OK    repair                    ran v0.9.1's vat repair in /path/to/workspace
```

The upgrade that installs 0.9 is run by the binary being replaced, so a v0.8.2
binary's own `upgrade` cannot run this step: after that first step from 0.8 to
0.9, run `vat repair` in each workspace by hand.

Under `--json` the command reports `running`, `latest`, and `current`, and runs
nothing.

| Exit | Meaning |
| --- | --- |
| 0 | already the newest release, or the upgrade ran and any repair it ran succeeded |
| 1 | the lookup failed, the upgrade failed, the repair after it failed, or vat cannot tell how it was installed |

---

## vat completion

```
vat completion <bash|zsh|fish>
```

```bash
vat completion bash > /usr/local/etc/bash_completion.d/vat
vat completion zsh  > "${fpath[1]}/_vat"
vat completion fish > ~/.config/fish/completions/vat.fish
```
