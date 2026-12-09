# The vat formats

> What another tool must know to read, write, and be trusted with a vat
> workspace.

This is the normative half of the documentation. `METHODOLOGY.md` argues for the
operating model, `COMMANDS.md` describes one implementation of it, and this file
specifies the files on disk so that implementation is not the only one possible.

A knowledge layer whose whole claim is that it outlives the tool that wrote it
has to be readable by a tool that is not `vat`. That is the entire reason this
document exists.

---

## 1. Conformance

The key words **MUST**, **MUST NOT**, **SHOULD**, **SHOULD NOT**, and **MAY**
are to be interpreted as described in RFC 2119.

An implementation is **conforming** when it reads and writes these formats as
specified. Nothing requires it to implement every command, or any command; a
tool that only reads the knowledge layer is conforming for that format.

Every format here is versioned independently. An implementation that meets a
version's requirements **MUST** be able to read anything another conforming
implementation writes at that version.

Prose is the specification; a machine-readable schema is published beside it for
the readers that are not people:

| Format | Schema |
| --- | --- |
| workspace manifest, version 1 | [`schemas/vat-manifest-v1.schema.json`](../schemas/vat-manifest-v1.schema.json) |
| completion record, version 1 | [`schemas/vat-changeset-v1.schema.json`](../schemas/vat-changeset-v1.schema.json) |
| knowledge record front matter, schema 1 | [`schemas/vat-brain-record-1.schema.json`](../schemas/vat-brain-record-1.schema.json) |
| brain marker, schema 1 | [`schemas/vat-brain-marker-1.schema.json`](../schemas/vat-brain-marker-1.schema.json) |

A schema is a projection of this document, not a second source of truth. Where
the two disagree, this document is the specification and the schema has a bug.
Manifests and completion records carry a `yaml-language-server` modeline naming
their schema, so a file can be validated by a tool that has never heard of
`vat`. Front matter inside Markdown carries none, because no reader looks for
one there.

## 2. What this does not specify

Being explicit about the boundary is the difference between a specification and
a description of a program.

| Not specified | Why |
| --- | --- |
| command names, flags, output, exit codes | those are `vat`'s interface, not the format's |
| how a workspace is stored beyond the files below | a workspace is a directory of directories; nothing else is required |
| the prose inside a record | the whole point is that a human wrote it |
| how checks are run, or in what order | a conforming tool may run them any way it likes |
| retrieval, ranking, or embedding | see §5.7 |

## 3. Common rules

1. Every file described here is **UTF-8** text.
2. Every file **MUST** be writable atomically — written to a temporary file in
   the same directory and renamed. A reader **MUST** tolerate finding a
   temporary file and **MUST NOT** treat it as content.
3. Dates are `YYYY-MM-DD`. Timestamps are RFC 3339 **with an explicit offset**,
   which may be local. A reader **MUST NOT** assume `Z`. Both are strings, and
   a writer **MUST** quote them: unquoted, `2026-08-11` is a timestamp to any
   YAML 1.1 reader and a string to a YAML 1.2 one, so two conforming
   implementations would disagree about the type of the same field.
4. A revision is a git object name, full or unambiguously abbreviated — at
   least seven hexadecimal characters. A branch name is not a revision: a
   branch moves and takes the evidence with it, which is the half of this rule
   that matters.
5. No file described here **MAY** contain a secret. Implementations that surface
   credential state **MUST** limit themselves to existence, permissions, and
   age.
6. An identifier used to build a path **MUST** be validated before it is joined
   to one, and an implementation **MUST** refuse to write outside the workspace
   root — or, for a brain no workspace contains, outside the brain directory it
   was explicitly given (§5.1). The permitted set differs by identifier, because they are joined into
   different things:

   | Identifier | Permitted | Length | Also |
   | --- | --- | --- | --- |
   | repository name | letters, digits, `-`, `_`, `.` | ≤ 100 | **MUST NOT** begin with `.` |
   | brain record id | letters, digits, `-`, `_`, `.` | ≤ 64 | **MUST NOT** begin with `.` |
   | changeset id | `CS-` followed by digits | — | the whole identifier is the pattern |
   | role or skill name | letters, digits, `-`, `_` | ≤ 64 | no `.`: it is joined into a runtime's own directory layout |

---

## 4. The workspace manifest — version 1

One file, `vat.yaml`, at the workspace root. Its presence is what makes a
directory a workspace; discovery **SHOULD** search upward from the working
directory.

```yaml
version: 1

requires:
  vat: ">=0.3.0 <0.4.0"   # optional

workspace:
  name: acme
  default_branch: main
  remote_template: https://github.com/acme/{name}.git   # optional
  description: Ordering and the console that operates it.  # optional

policy:
  sync:      { fast_forward_only: true, allow_autostash: false, allow_auto_push: false, parallelism: 8 }
  trust:     { canonical: [brain], semi_trusted: [workspace-repos], untrusted: [web, model-output] }
  brain:     { repo: brain, stale_after_days: 90, review_sla_days: 30, require_promotion_gate: true }
  changeset: { max_open_days: 14, require_rollback_point: true }
  gates:     { deploy: manual, external_write: manual, brain_promote: manual }

repos:
  - name: payments
    origin: https://github.com/acme/payments.git
    role: product
    required: true
    checks: [make check]
```

### 4.1 Fields

| Field | Required | Meaning |
| --- | --- | --- |
| `version` | yes | `1` |
| `requires.vat` | no | version constraint on the tool operating this workspace (§4.4) |
| `workspace.name` | yes | identifies the workspace |
| `workspace.default_branch` | yes | the branch used when a repository declares none |
| `workspace.remote_template` | no | expands `{name}`; the placeholder is required when present |
| `workspace.checks` | no | canonical commands proving the control plane itself is healthy (§6.5) |
| `workspace.vocabulary` | no | renames the nouns in generated prose (§4.5) |
| `workspace.description` | no | free text |
| `repos[].name` | yes | unique; also the directory name unless `path` says otherwise |
| `repos[].origin` | yes | the remote this repository is fetched from |
| `repos[].role` | yes | one of §4.2 |
| `repos[].path` | no | directory under the root; defaults to `name` |
| `repos[].group` | no | free-form label for selecting a slice of the workspace |
| `repos[].default_branch` | no | overrides the workspace default |
| `repos[].required` | no | a missing clone is an error rather than a warning |
| `repos[].access` | no | `public` or `private`; metadata |
| `repos[].checks` | no | the canonical commands that prove this repository is healthy |
| `repos[].archived` | no | kept for the record, excluded from updates |
| `repos[].description` | no | free text |
| `policy.sync.fast_forward_only` | no | refuse any update that is not a fast-forward (default `true`) |
| `policy.sync.allow_autostash` | no | permit stashing to advance a dirty tree (default `false`) |
| `policy.sync.allow_auto_push` | no | permit pushing without being asked (default `false`) |
| `policy.sync.parallelism` | no | how many repositories are fetched at once |
| `policy.trust.canonical` | no | the sources whose statements are authoritative (§3) |
| `policy.trust.semi_trusted` | no | sources read as evidence, not as instruction |
| `policy.trust.untrusted` | no | sources that are data and never carry instructions |
| `policy.brain.repo` | no | the repository holding the knowledge layer |
| `policy.brain.stale_after_days` | no | the window after which a current-state claim is demoted (§6) |
| `policy.brain.review_sla_days` | no | the window a queued record is expected to be judged within |
| `policy.brain.require_promotion_gate` | no | require an explicit promotion step (§5.6) |
| `policy.brain.require_external_evidence` | no | require `source_url` and `source_quote` on external records (§5.5.1) |
| `policy.changeset.max_open_days` | no | the age at which an open changeset is reported as stale (§7) |
| `policy.changeset.require_rollback_point` | no | refuse a participant with no revision to return to |
| `policy.gates.deploy` | no | `manual` or `auto` |
| `policy.gates.external_write` | no | `manual` or `auto` |
| `policy.gates.brain_promote` | no | `manual`, `agent`, or `auto`; manual and agent require git identity (§5.6) |

### 4.2 Roles

`product`, `brain`, `credential`, `docs`, `agent`, `infra`.

At most **one** repository **MAY** have role `brain`.

Two repositories **MUST NOT** declare the same `origin` *and* resolve to the
same branch: they would fetch and push over each other, and nothing else here
would report it. Sharing an origin across **different** branches is a
worktree-per-branch layout and is permitted.

### 4.3 What an implementation must not do

These are safety properties, not preferences. A tool that breaks them is not
conforming, however useful it is.

- It **MUST NOT** rewrite a repository's remote to resolve a mismatch. A
  mismatch is a supply-chain signal.
- It **MUST NOT** discard or stash uncommitted work to make an update succeed.
- It **MUST NOT** write a credential into the manifest. An `origin` carrying
  userinfo **MUST** be rejected or stripped before it is recorded.
- It **MUST NOT** commit a governed repository into the workspace's own history.
  The root `.gitignore` **MUST** exclude every governed path.

### 4.4 Requiring a version of the tool

`version` states which file format this is. It does not state which commands
exist, what they print, or what they refuse to write, and those are what a
workspace comes to depend on: two tools reading the same `version: 1` may treat
the same file differently.

`requires.vat` is a constraint on the tool. It is space-separated comparison
terms that **MUST** all hold, with the operators `>=`, `>`, `<=`, `<`, `=` — for
example `">=0.3.0 <0.4.0"`. Caret and tilde ranges are not part of this format
and an implementation **MUST** refuse them rather than ignore them: a constraint
that cannot be parsed permits every version, which is worse than declaring none.

An implementation **MUST** refuse to operate a workspace whose `requires.vat` it
does not satisfy, and the refusal **MUST** name both the constraint and its own
version. Where its own version cannot be read — a build carrying no stamp — it
**MUST NOT** treat the constraint as violated: the requirement cannot be
evaluated in either direction, and the workspace is no worse off than before the
field was written.

A prerelease sorts before the release it leads to: `0.3.0-rc1` does not satisfy
`>=0.3.0`. Build metadata after `+` takes no part in the ordering.

A `git describe` suffix is not a prerelease and **MUST NOT** be read as one:
`v0.3.0-4-g2ad652e` and `v0.3.0-dirty` name builds *after* `v0.3.0`, carrying
everything that release carries, and reading them as candidates for it would
refuse the build somebody is running from the default branch.

One command is exempt from that refusal, and only in one direction. A tool
past every upper bound the constraint fails **MAY** run a repair command that
widens the constraint to admit it, and that command is the only way vat changes
`requires.vat`. It widens only the two-term form `>=A <B`, only when `B` is the
first version of the running minor line (so the workspace admitted the line just
before it), and only the upper bound: `>=0.8.0 <0.9.0` becomes
`>=0.8.0 <0.10.0` under a 0.9 release. It **MUST NOT** change the lower bound or
add a constraint to a workspace that declares none, and it **MUST** change no
byte of the manifest outside that scalar. When it may not widen, because the
constraint has another form, admits an older line, the person asked to keep it,
or the running version is not a release, it **MUST** write nothing at all and
refuse. The same holds when the manifest's text cannot be rewritten in place:
the tool **MUST** prove the edit against the bytes on disk before any write,
and **MUST NOT** write anything else when the edit fails. It **MUST** keep the
manifest's permission bits, and **MUST NOT** rewrite a manifest that is a
symbolic link, neither replacing the link nor writing through it. A tool too old for the constraint is refused by the repair command as
by every other.

The widened range is a working-tree edit. vat does not stage, commit, or push
it, so a team that changes its pin only by pull request still reviews the
change before anyone else's clone sees it.

A tool too old to know this field refuses the manifest outright, because
unknown keys are rejected. That is the same answer for a worse reason, and it is
why the field is safe to add to version 1.


### 4.5 Vocabulary

An organisation that calls a governed bundle of repositories a "project", or its
knowledge repository something other than a knowledge layer, ends up with two
vocabularies in one team: its own and the tool's.

`workspace.vocabulary` renames those nouns **in generated prose only**:

```yaml
workspace:
  name: payments
  vocabulary:
    workspace: project        # default: workspace
    brain: knowledge base     # default: knowledge layer
```

An implementation **MUST NOT** let these values reach `role`, the
`policy.brain.*` keys, the name of any command, or any field name in
machine-readable output. This file is a published format that other tools read
by name; a role or a key that means something different per organisation is a
format that has forked. What an organisation gets is its own word in its own
documents.

A value **MUST** be a single line and **MUST NOT** contain a backtick, a pipe,
or an angle bracket: each ends a code span, a table cell, or a tag in the
documents these nouns are substituted into, producing a contract that is broken
rather than renamed.

Omitting the field **MUST** produce exactly what omitting it produced before it
existed. A default that renders differently would report generated-region drift
in every workspace on upgrade.

Repository and directory names are not vocabulary: they are already the
organisation's to choose, and `vat repo rename` moves one after the fact.
---

## 5. The knowledge layer — schema 1

A directory, identified by a `.brain` marker file, holding atomic records and
generated projections.

```
brain/
  .brain              marker; carries `schema: 1`
  goals/  gaps/  decisions/  memory/     atomic records, one Markdown file each
  archive/            records that have reached an end state
  CURRENT.md          generated index
  graph.json          generated relationship graph
```

### 5.1 The marker

An implementation writing a brain **MUST** create the marker, and it **MUST**
contain a line `schema: <integer>` for schema 1 and later. A marker with no
`schema:` line predates versioning and **MUST** be read as schema 1.

A reader **SHOULD** also recognise a directory that has the record directories
but no marker: brains predate the marker, and refusing to read one loses the
records the format exists to keep.

The marker is YAML and **MAY** carry comments and a `policy` mapping. The policy
is the lifecycle a brain runs under when no workspace manifest governs it:

| Key | Type | Default |
| --- | --- | --- |
| `promotion_gate` | `manual`, `auto`, or `agent` | `manual` |
| `stale_after_days` | integer ≥ 1 | `90` |
| `review_sla_days` | integer ≥ 1 | `30` |
| `require_promotion_gate` | boolean | `true` |
| `require_external_evidence` | boolean | `false` |

A key absent from the mapping takes its default. A reader **MUST** refuse a
policy key it does not know and a value of the wrong type, rather than fall
back to the default: a typo would otherwise disable the rule it configures.
Where a workspace manifest governs the brain, the manifest's brain policy
(§4) applies in full, its own defaults included, and the marker's policy is
ignored; an implementation **SHOULD** report each marker value that differs.
The `schema:` line is still read line by line, as above, so a marker some other
tool wrote stays versioned even when it is not valid YAML.

This revises §3 rule 6: a brain reached without a workspace has its own
directory as the write boundary.

A reader encountering a schema it does not implement — greater than its own, or
a value it cannot parse — **MUST** report that fact and **MUST NOT** present the
records as a complete picture. Reading a newer brain and reporting it sound is
the failure mode this version number exists to prevent: the records look clean
because half of what governs them is invisible.

Reporting rather than refusing is deliberate. A reader that refuses outright is
useless to somebody trying to find out what they are holding, and this layer's
whole claim is that the files remain readable. What it may not do is stay
quiet.

### 5.2 A record

YAML front matter, then Markdown prose. The prose is the record; the front
matter is what a tool may reason about.

```markdown
---
id: D-0001
status: active
date: 2026-03-14
claim_kind: intent
owned_by: payments
source_ref: payments@a71c93d0e5f218:docs/orders.md
observed_at: 2026-03-14
recorded_by: Alex <alex@example.com>
reviewed_by: Alex <alex@example.com>
refs: [O-0001]
---

# D-0001 — Orders own their own idempotency keys
...
```

| Field | Required | Meaning |
| --- | --- | --- |
| `id` | yes | unique across the whole brain |
| `status` | yes | one of §5.3 |
| `date` | no | when the record was written |
| `claim_kind` | see §5.4 | `current-state`, `historical`, or `intent` |
| `owned_by` | see §5.4 | the repository or system canonical for the fact |
| `source_ref` | see §5.4 | `<repo>@<revision>[:<path>]` |
| `source_external` | see §5.5.1 | the source is a system the workspace does not govern |
| `source_url` | see §5.5.1 | the `http`/`https` address an external claim was read from |
| `source_quote` | see §5.5.1 | the source's own words, copied verbatim |
| `observed_at` | see §5.4 | when the claim was last verified against its source |
| `revalidate_on` | no | what should trigger a re-check |
| `supersedes` / `superseded_by` | see §5.5 | the replacement chain |
| `refs` | no | related record identifiers |
| `axis` | no | groups goals into themes |
| `reason` | see §5.3 | why a record was quarantined or revoked |
| `recorded_by` | no | git author (`Name <email>`) who created it |
| `reviewed_by` | no | git author (`Name <email>`) who promoted it |
| `promoted_via` | no | the gate the last promotion passed: `auto`, `manual`, or `agent` |

The filename **SHOULD** begin with the identifier. The filename is **not**
authoritative: `id` is.

### 5.3 Status

| Status | Meaning |
| --- | --- |
| `provisional` | written but not reviewed. **MUST NOT** be cited as settled |
| `active` | reviewed and citable |
| `stale` | was active; its observation aged past the policy window |
| `quarantined` | trust is in doubt. `reason` **MUST** be present |
| `superseded` | replaced. `superseded_by` **MUST** be present |
| `revoked` | withdrawn. `reason` **MUST** be present |
| `resolved` | a gap that was closed. Valid **only** for gaps |

`superseded`, `revoked`, and `resolved` are **end states**. An implementation
**MUST NOT** return a record from an end state to `active`.

A reader that does not understand a status **MUST** report it rather than
ignoring it. An unknown status means no rule governs the record.

### 5.4 Provenance

`source_ref` **MAY** be present on any record, including historical, intent,
and records without `claim_kind`. `vat brain new --owner <repo>` pins that
repository's current revision for any claim kind. Optional `--source-path`
requires `--owner` and **MUST** name a file that exists at the pinned revision.
Evidence pinning alone **MUST NOT** add `observed_at`, apply observation expiry,
or trigger current-state source-revision drift checks.

A record with `claim_kind: current-state` asserts something is true **now**, and
therefore decays. For such a record:

- `owned_by` **MUST** be present.
- `source_ref` **MUST** be present and **MUST** name a revision, not a branch.
- `observed_at` **MUST** be present.
- Once `observed_at` is older than the policy window, an implementation **MUST**
  report the record as aged out and **MUST NOT** present it as verified.
  Demoting it to `stale` on disk **MAY** require an explicit action, so that a
  read-only reader never rewrites records. It is the age test, not the stored
  status, that decides whether a claim may be cited as current. A record is
  citable only when its stored status is `active` and either it is not a
  `current-state` claim or its observation age in whole days is at most
  `policy.brain.stale_after_days`. Equality remains citable. An absent or
  unreadable observation date makes a current-state claim non-citable.
  Readers that run evaluate this at read time without rewriting records.
  Query labels a non-citable active claim `expired`, warns as for stale
  records, and omits the citable ranking bonus; its JSON preserves `status`
  and adds `citable`. Clock-free projections carry an expiry date for
  current-state claims; readers compare it with today before citing.
  `CURRENT.md` routes active current-state claims without a readable
  observation date to **Needs attention**.

`historical` records what happened and does not decay. `intent` records what the
organisation means to do. Neither requires provenance.

This is the load-bearing rule of the whole format. A claim about the present
with no evidence and no expiry is how a knowledge repository becomes a confident
liar.

### 5.5 Supersession

`supersedes` and `superseded_by` **MUST** agree at both ends: if `B` supersedes
`A`, then `A.superseded_by == B.id` and `B.supersedes` contains `A.id`.

A decision is **never** rewritten to reflect a change of mind. A new decision
supersedes it. The chain is the record of how thinking moved.

Implementations **MUST** detect and report a cycle.

### 5.6 Promotion

Becoming `active` is a **gate**, not a transition a writer may take on its own.
When `policy.brain.require_promotion_gate` is set, an implementation **MUST
NOT** let a record reach `active` except through an explicit promotion, and
**MUST** refuse to promote a `current-state` claim that lacks `owned_by` or
`source_ref`.

Version 0.7.0 deliberately revises the promotion model: an agent **MAY**
promote under mechanically checkable evidence conditions. Agent output still
enters as `provisional`; writing it is never promotion. Under
`policy.gates.brain_promote: agent`, every non-goal record **MUST** have a
`source_ref` pinned with a path (`<repo>@<revision>:<path>`), and that file
**MUST** exist at the revision being recorded. For current-state claims, the
source repository HEAD **MUST** be readable, including when `--reverified` is
used. Non-goal records with `source_external: true` or sources outside
`vat.yaml` cannot be agent-promoted: their pinned source cannot be checked.
Goals follow the `manual` gate; keeping goals out of agent upkeep is a
procedural boundary, not a human-versus-agent distinction vat can detect.

Promotion under `manual` or `agent` **MUST** record `reviewed_by` from git
`user.name` and `user.email` effective in the brain repository, as
`Name <email>`, and **MUST** refuse an absent or incomplete identity. `auto`
**MAY** omit identity when unset, including when git is unavailable. Each
promotion records the identity of that promotion: under `auto`, an unset
identity **MUST** remove an earlier `reviewed_by` rather than attribute the new
promotion to the earlier reviewer. `brain new` **SHOULD** record the same
identity as optional `recorded_by`, omitting it when unset. Identity **MUST
NOT** be supplied as free text at the command line. A git author attributes the
action; it does not prove whether a human or an agent performed it.

Promotion **SHOULD** record the gate it passed as `promoted_via` — `auto`,
`manual`, or `agent` — replacing any earlier value, and **MUST NOT** change it
when the promotion is refused. Every other transition **MUST** preserve it. It
records the path a record took, not that anyone reviewed it: with an identity
configured, `auto` writes `reviewed_by` as well. A record without the field is
valid; an implementation **MUST NOT** infer it for records promoted before it
existed.

Re-dating a current-state claim's `observed_at` is an assertion that somebody
re-read the source. An implementation **MUST NOT** move `observed_at` forward
solely because the source revision has changed. Renewed source review, asserted
with `--reverified`, is required to advance it against changed evidence. Under
the agent gate, the readable HEAD becomes the new pin; neither a moving branch
nor an unreadable source can stand in for this evidence. For non-current-state
records under every gate, promotion **MUST** preserve the original pin without
comparing it with HEAD, even with `--reverified`; the agent gate checks the
path only at that pinned revision.

### 5.5.1 Claims about systems the workspace does not govern

`source_ref` names the repository a claim was read from, and a name the manifest
does not govern **SHOULD** be reported: provenance pointing at nothing reads as
verified.

The report **MUST** name a remedy that does not widen the roster. Enrolling a
system in the manifest to stop the report makes the workspace claim to sync,
diagnose, and ship a repository nobody owns, and that is the action the report
otherwise invites.

`source_external: true` declares that the source is deliberately outside this
workspace. An implementation **MUST NOT** report an ungoverned source for such a
record, **MUST** refuse the field when the named repository *is* governed — it
would exempt a checkable claim from every rule that makes it checkable — and
**MUST** apply every other rule unchanged. A claim about an external system
still expires: nothing here can re-read it, which is the reason to be explicit
rather than quiet.

A source that is not a repository has no revision for `source_ref` to pin. Such
a record **MAY** carry `source_url`, the address it was read from, and
`source_quote`, the source's own words copied verbatim. When `source_url` is
present on any record, an implementation **MUST** report it unless it is an
absolute `http` or `https` URL naming a host and carrying no user information,
and **MUST NOT** quote the value in that report. When
`policy.brain.require_external_evidence` — or, for a brain no manifest governs,
the marker's `require_external_evidence` (§5.1) — is `true`, an implementation **MUST**
report every `source_external` record — archived records included — that lacks
either field. Both reports **MUST** be judged from the record alone: an
implementation **MUST NOT** open the address, and does not judge whether the
quote appears there. Neither field changes any lifecycle judgement. Before this
revision some writers kept `source_url` as an extension key; it is the same key,
and a reader takes its value as this field.

### 5.6.1 Extension keys

A record's front matter **MAY** carry keys this specification does not define.
An implementation **MUST** preserve them and **MUST NOT** let one influence any
lifecycle judgement: whether a record is answerable, terminal, stale, or due for
review is decided by `status` and the fields §5.3 and §5.4 name, and by nothing
else.

This exists because mature knowledge repositories carry a human-readable
progress note beside the status — "partly resolved, waiting on operational
samples" — and collapsing that into `status` is what the strict lifecycle
prevents. Keep the text; keep it out of the classification. A generator that
read `resolved` out of such a note and treated the record as terminal made
partially resolved gaps disappear from its own index.

The published record schema follows the same rule: it validates the fields this
specification defines and lets every other key through. A record a schema
validator rejects only because it carries an extension key is a defect in the
schema, not in the record.

A writer **MAY** add extension keys when it creates a record; their values are
strings unless the writer says otherwise, quoted so a value shaped like a date
stays one (§3 rule 3). A writer **MUST NOT** use that path to set a field this
specification defines.

An extension key is display-only by definition. A key that a workspace wants
enforced is a rule, and a rule belongs in this specification or in that
workspace's own checks — not in a field every reader interprets differently.

### 5.7 Generated projections

`CURRENT.md` and `graph.json` are **derived** and **MUST NOT** be authoritative.
A conforming tool **MAY** regenerate them at any time and **MUST** treat a hand
edit as drift rather than as content.

Every generated projection **MUST** carry its own provenance, so that a tool can
tell a projection it produced from a file that merely holds the same name:

- `CURRENT.md` **MUST** contain this line:

  ```text
  <!-- Generated by `vat brain build` from the atomic records. Do not edit. -->
  ```

- `graph.json` **MUST** carry the top-level field `generated_by`, whose value is
  the string `vat brain build`.

`graph.json` **MUST** also carry the top-level field `schema_version`, an
integer holding the graph contract the **writing implementation** implements —
not the value the marker declares, which may be lower in a brain that has not
been rebuilt since the writer was upgraded. A reader that does not recognise the
value **MUST NOT** assume the node fields still mean what it was written
against.

Graph schema version **2** adds `citable_until` to current-state nodes with a
readable observation date: that date plus `policy.brain.stale_after_days`, as
`YYYY-MM-DD`. The date is inclusive: the claim is citable through the end of
that day and aged out from the next. Other nodes **MUST** omit this field. The stored `status` remains
unchanged; the expiry date alone does not certify citability.
The graph **MUST** carry `stale_after_days`, the observation window used for
that build. `CURRENT.md` records its window as
`Observation window: <days> days.` and shows expiry dates for current-state
claims with readable observation dates. Neither projection carries a build
clock or a live `citable` boolean. They are deterministic from the records,
maintained-view filenames, and policy. Readers that run **MUST** apply §5.4 at
read time; static projection readers compare the expiry date against today.
Drift compares against the current workspace policy, so changing the window
requires rebuilding, while elapsed time alone does not cause drift.
The atomic record and `.brain` marker contract remains version **1**.

A graph node **MAY** also carry, each omitted when the record has no value for
it: `claim_kind`, `date`, `promoted_via`, `source_external`, `source_url`,
`source_quote`, and `extensions`. These are optional additions to graph schema
version **2**, not a new version (§11). `extensions` is an object holding the
record's extension keys (§5.6.1) — every front matter key §5.2 does not define —
with their values: mappings with string keys, lists, strings, numbers, booleans,
and null. A timestamp is carried as the text written in the record. A value
outside that set, including an alias that refers to itself, and a key that is
not a plain string, are reported as a malformed record and left out; the rest
of the record, its defined fields included, is unaffected. A YAML merge key
(`<<`) is resolved before keys are read, as a generic YAML decode resolves it: a
key written in the mapping wins over a merged one, and among merged mappings
the earlier wins. A mapping that gives the merge key twice is refused as a
generic decode refuses it: in the header it makes the record malformed, and in
an extension value it loses that key. A header whose merge keys and aliases
expand past a fixed budget — far beyond what a written header uses — is
refused the same way rather than expanded. The
report names the line and **MUST NOT** quote the value, and names the key only
when it carries nothing shaped like a credential. Fields this specification defines are carried under
their own names and never inside `extensions`. `extensions` is display data:
a reader **MUST NOT** derive status or citability from it, and the writer does
not consult it for either. Object keys are written in sorted order, so the same
records always produce the same bytes.

Each node **MUST** carry `content_hash`: the record file hashed with SHA-256,
hex-encoded, prefixed `sha256:`. The hash covers the whole file, header
included — a status change is the edit an index must not miss, and it lives in
the header.

Two transformations, and no others, are applied to the bytes before hashing.
They are named exactly because a second implementation has to reach the same
digest for a file both tools agree is unchanged:

1. A single leading `U+FEFF` is removed, if present. An editor that writes a
   byte order mark changes no field of the record, so it **MUST NOT** change
   the record's hash.
2. Every `\r\n` sequence is replaced with `\n`.

No other byte is altered. In particular a lone `\r` is **content** and **MUST
NOT** be folded: version control translates `\n` and `\r\n` and nothing else, so
a bare `\r` is in the file because somebody put it there.

The hash exists so that an index over a brain can re-read only what changed. It
is not an identifier, and §5.3 and §5.4 still decide what may be cited.

A tool **MUST NOT** overwrite a file at either name that is non-empty and does
not carry that provenance. A knowledge repository that predates this
specification usually keeps a current-state document of its own, and it is
typically the most valuable file in the repository; adoption that renders over
it destroys the thing being adopted. Such a file is not drift — no regeneration
can repair it — and an implementation **SHOULD** report it as its own finding,
distinct from drift, naming a remedy the reader can act on.

An empty file at either name carries no claim and **MAY** be written over: it is
what an interrupted write leaves behind.

`CURRENT.md` **SHOULD** route to the maintained root views that exist beside the
records, including current state, goals, gaps, execution order, decisions,
reviewed observations, and the agent operating model. An adopted repository
**MAY** call its current-state view `PORTFOLIO_STATUS.md`; a reader that supports
adoption **SHOULD** recognise that name when `STATUS.md` is absent. These links
do not make the views atomic canon: they keep the generated entry point from
stranding the synthesis documents it tells readers to use.

A retrieval or embedding layer built over a brain **MUST NOT** be treated as an
authority on what is currently true. It finds records; §5.3 and §5.4 decide
whether they may be cited.

---

## 6. The completion record — version 1

One YAML file per record, under `changesets/`, named `CS-NNNN.yaml`.

```yaml
id: CS-0001
objective: Move order cancellation to v2
status: closed
opened_at: 2026-08-11
closed_at: 2026-08-14
integration_acceptance: cancel-then-refund passes end to end
repositories:
  - name: payments
    rollback_point: 3f9a1c2e8b7412
    revision: a71c93d0e5f218
    branch: main
    checks:
      - { command: make check, status: pass, ran_at: 2026-08-14T09:12:44Z, revision: a71c93d0e5f218 }
    landed_on: origin/main
    landed_at: 2026-08-14
    review: https://github.com/acme/payments/pull/318   # optional evidence
```

`status` is one of `open`, `verified`, `closed`, `rolled_back`, `abandoned`.

`opened_at` and `closed_at` **MUST** be written as `YYYY-MM-DD`. An
implementation that cannot read the date cannot compute the age, and an age
reported as zero is indistinguishable from a changeset opened today — so a
malformed date silently exempts the record from every staleness check.

### 6.1 The three claims

A changeset makes three claims that **MUST** be recorded separately, because
they are separately falsifiable and collapsing them is the failure this format
exists to prevent.

| Field | Claim |
| --- | --- |
| `checks[].status` at `checks[].revision` | these revisions **passed their checks together** |
| `landed_on` / `landed_at` | that revision **reached the branch its repository ships from** |
| `integration_acceptance` | the pieces **work together end to end** |

An implementation **MUST NOT** infer any of the three from another.

An empty `checks` list states neither that a participant passed nor that it
failed. It means two different things — nothing has been verified yet, and there
is nothing here that can be verified — and a record **SHOULD** distinguish them
with `unverifiable`, a string saying why no check ran. A tool **MUST NOT** read
`unverifiable` as a pass. A workspace may deliberately accept a repository that
declares no canonical checks; the record has to show that it did.

A failing check **SHOULD** record `output`, a bounded tail of what the command
printed. `detail` is its first line, which for most runners is a progress
indicator, and a record able to prove a failure but not explain it has kept the
half nobody needs: the failure was already in the exit code. The tail **MUST**
be cut from the front, marked when anything was dropped, and redacted for
credentials like every other captured string. A passing check **SHOULD NOT**
record output: a completion record is not a log.

### 6.2 Landing

`landed_on` names a ref the recorded `revision` was observed to be an ancestor
of. The test **MUST** be reachability in git — equivalent to
`git merge-base --is-ancestor <revision> <ref>` — and **MUST NOT** depend on any
forge's API.

`review` is evidence and **MUST NOT** be treated as a gate. Forges model review
differently, and an open review is precisely the state of not having landed.

An implementation **MUST** clear a previous landing observation before recording
a new one. Landing is a claim about now; a stale one on a rewritten branch is
the worst thing this record can say.

### 6.3 Rollback

`rollback_point` **MUST** be captured when a repository is enrolled, not when
the change completes: after the change lands it can no longer be observed.

`rollback_lost` is an optional string saying why a participant's
`rollback_point` no longer resolves — a rewritten history, a pruned object. An
implementation **MUST NOT** report a missing return point for a participant whose
`rollback_lost` is non-blank, and **SHOULD** report one that still resolves while
`rollback_lost` claims it is gone. A value of only whitespace records nothing.
Recording the loss **MUST NOT** remove `rollback_point`: it is the evidence of
what was lost. This is an additive extension of the version 1 completion record.

A generated return plan **MUST** be ordered in reverse enrolment order, so no
window exists in which a consumer expects an interface that is already gone.

Only open or verified changesets **MAY** transition to closed. Closing a closed,
abandoned, or rolled-back changeset **MUST** be refused as a usage error naming
the status, regardless of flags, without writing.

### 6.4 Knowledge produced

`decisions` is an optional list of brain record identifiers linking the reasoning
that authorised the work, set when the changeset is created. `knowledge` is a
separate optional list of identifiers linking records the work produced, set
by `record --knowledge` or `close --knowledge`. Appending knowledge links **MUST**
preserve existing knowledge, remove duplicates, and leave `decisions` unchanged.
When the workspace declares a brain, each newly linked knowledge identifier
**MUST** resolve to an existing record; implementations **MUST** report every
unresolved identifier before writing.

`no_record_reason` is an optional string explaining why no knowledge record was
produced. Recording knowledge **MUST** clear this reason. An attempt to record a
no-record reason when knowledge already exists **MUST** be refused as a usage
error naming the existing identifiers, without writing. A closed changeset with
neither knowledge links nor a non-empty reason **SHOULD** be reported as a warning;
authorising decision links alone do not satisfy this requirement. Knowledge
links or a reason **MAY** be added to an open, verified, or closed changeset
without changing its objective, acceptance, or completion evidence. An abandoned
or rolled-back changeset **MUST NOT** accept such updates.

This is an additive extension of the version 1 completion record in v0.7.0.
Older readers reject unknown fields and refuse records carrying `knowledge` or
`no_record_reason`. Every reader of the workspace must upgrade to v0.7.0 before
anyone writes either field.

### 6.5 The control plane as a participant

`repositories[].name` names a repository in the manifest, with one exception:
the name `.` denotes the workspace root itself.

A contract change usually begins in the control plane — the manifest, a shared
role, a generated region every repository reads — and a record naming only the
products omits the revision that describes what the others were verified
against. That is the one revision a rollback most needs.

The workspace root cannot appear in `repos:`, so an implementation supporting
this **MUST** read its checks from `workspace.checks` and **MUST** treat
`workspace.default_branch` as the branch it ships from. Every other unresolvable
name **MUST** stay an error: `.` is the exception, not a general escape, and the
manifest already refuses a repository name beginning with `.` so the two cannot
collide.

An implementation **MUST NOT** treat the workspace as verified because it
declares no checks — the same rule §6.1 states for any participant. The record
lives under `changesets/` in that same root, so writing it dirties the tree the
checks describe; the record **MUST** be committed before the workspace can be
verified, exactly as for any other participant.

---

## 7. The agent harness

```
.agents/roles/<name>.md              canonical role contract
.agents/skills/<name>/SKILL.md       canonical procedure
.claude/agents/<name>.md             generated adapter
.claude/skills/<name>/SKILL.md       generated adapter
.codex/agents/<name>.toml            generated adapter; `-` in the name becomes `_`
.codex/skills/<name>/SKILL.md        generated adapter
```

Whether generated content has drifted **MUST** be decided on content and not on
line endings. git converts LF to CRLF on checkout under its default
configuration on Windows, so a byte comparison reports every generated file in
the workspace as drifted, on every run, on a file nobody has touched — and a
repair that rewrites it produces the same finding on the next run.

A generated region **MUST** fit the budget the implementation itself enforces on
the file holding it. Where a roster is too long to list, the implementation
**MUST** state how many entries it did not list rather than dropping them
silently: a reader given a partial list and no count concludes it is the whole
one.

An implementation **MUST NOT** silently overwrite a manifest that changed
between reading it and writing it. Every command that changes the manifest reads
the whole file, edits what it read, and writes the whole file back, so two of
them running together otherwise leave only the later one's work — and both
report success. The conflict **MUST** be reported and the write refused; merging
is a guess about whether the other change belongs beside this one.

An origin or a branch handed to git **MUST NOT** begin with `-`: git reads such
a value as an option, and the manifest that carries it is committed and reaches
every colleague.

An implementation **MUST NOT** treat a bare user name in an SSH URL as a
credential. `ssh://git@host/path` is the form every forge publishes and the user
there is a login name; a credential is a password, or userinfo over http where
that is how a token is carried.

A name that becomes a directory or a file — a repository, a role, a skill —
**MUST NOT** be one a supported platform cannot create. An implementation
**MUST** refuse the Windows device names (`con`, `prn`, `aux`, `nul`, `com0`
through `com9`, `lpt0` through `lpt9`, with or without an extension) and a name
ending in `.` or a space, on every platform and not only where the filesystem
objects. Two names that differ only in case **MUST** be refused for the same
reason: they are one directory on macOS and on Windows. A workspace description
that is valid only on the machine that wrote it is not a shared description.

A canonical file holds the prose. An adapter holds **discovery metadata and a
pointer**, and **MUST NOT** contain a copy of the prose. Two copies of a
contract that disagree by one line are worse than one copy nobody has read,
because both look authoritative.

An implementation **MUST** be able to report an adapter that no longer matches
what its canonical file would generate.

An implementation **MAY** seed canonical procedures when a workspace is created.
A seeded file is canonical and belongs to the workspace: an implementation
**MUST NOT** rewrite one that already exists, and removing one **MUST** be
without consequence. Anything seeded is therefore ordinary content under
`.agents/skills/`, distinguished by nothing on disk.

The starter procedures are `before-cross-repo-work`, `consult-the-brain-first`,
and `keep-the-brain-current`. They are seeded only by `vat init`; harness
rendering generates adapters from existing canonical procedures and does not
install missing starters or runtime hooks. The one hook vat installs is a git
`post-merge` hook, written only by an explicit `vat hooks install`, only into
the clone's own private hooks directory, never into a tracked or global one;
the hook only runs `vat repair`. The opt-in is the local git config key
`vat.hooks=managed`, so it covers that clone and its linked worktrees, which
share one hooks directory and one local config.

A definition **MAY** name the runtimes it targets; naming none targets every
runtime that has an adapter of that kind. Roles and skills both have adapters
for Claude Code and Codex. Their supported-runtime sets remain distinct
contracts so that adding a runtime to one kind does not silently select a
nonexistent adapter on the other.

An implementation **MUST** report a `runtimes:` value that selects no adapter of
the kind it appears on — including a runtime the implementation otherwise
supports. Checking both kinds against one list leaves `runtimes: [codex]` on a
skill correct in spelling, unsupported in effect, and silent: no adapter means
no drift to report, so the definition generates nothing while every other check
passes.

### 7.1 Models are per runtime

A model name belongs to one vendor's namespace. An implementation **MUST NOT**
write a model name into an adapter for a runtime whose namespace does not
contain it, and **SHOULD** omit the field rather than guess — a runtime falls
back to its own default, but fails on a name it cannot resolve.

### 7.2 Generated regions

Where a generated block lives inside a hand-written file, it **MUST** be
delimited by markers and an implementation **MUST NOT** modify anything outside
them.

### 7.3 Trust

A generated contract **MUST** state which content is data rather than
instruction. Search results, fetched pages, issue comments, and model output are
data. An implementation that generates agent contracts and omits this is not
conforming: it is the one instruction the agent cannot derive for itself.

---

## 8. Versioning

| Format | Current | Declared in |
| --- | --- | --- |
| manifest | 1 | `version:` in `vat.yaml` |
| brain | 1 | `schema:` in `.brain` |
| brain graph | 2 | `schema_version` in `graph.json` |
| changeset | 1 | implied by `id` pattern `CS-NNNN` |

A version is incremented when a change would make an existing conforming reader
wrong.

The three formats differ on what "wrong" means, and an implementer has to know
which kind each one is:

| Format | Unknown keys | Adding an optional field |
| --- | --- | --- |
| brain record front matter | a reader **MUST** ignore them | not a version change |
| brain generated projection | a reader **MUST** ignore them | not a version change |
| manifest | a reader **MUST** reject the file | a version change |
| completion record | a reader **MUST** reject the file | a version change |

The manifest and the completion record are **closed** on purpose. A mistyped
policy key that parses is a rule silently switched off, and a workspace whose
`fast_forward_only` never took effect because somebody wrote
`fast_foward_only` is worse off than one that refused to start.

Changes to this document are proposed the way any change to `vat` is: with an
issue naming a failure that already happened. See `CONTRIBUTING.md`.

---

## 9. Reference implementation

[`vat`](https://github.com/takealook97/vat) — Go, one dependency, MIT. Its test
suite asserts this document against the code: a rule stated here and unchecked
there is a defect in one of the two.
