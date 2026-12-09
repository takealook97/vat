# Contributing to vat

Thank you for considering it. This document is short because most of what
matters is enforced by `make check` rather than by convention.

## Before you start

For anything larger than a bug fix, open an issue or a discussion first. `vat`
refuses features that only *might* be useful, and it is kinder to say so before
you have written the code than after.

The strongest proposals name a failure that already happened to you.

## Getting set up

```bash
git clone https://github.com/takealook97/vat.git
cd vat
make hooks
make check
```

You need Go 1.25 or newer and `git`. Nothing else. The test suite creates real
git repositories in temporary directories, so `git` must have a user identity
configured.

```bash
make help      # every available target
make test      # the suite, with the race detector
make cover     # coverage: 80% overall, and no package below 75%
make lint      # golangci-lint alone; `make check` already runs it
```

## Commit convention

`make hooks` points this clone at `.githooks`, so the rule below is checked as
you commit rather than after the history is written. The same script runs in CI
over a pull request's range, which is the copy that decides — a clone without
the hook is not rejected, and `--no-verify` buys nothing.

```
{category}: {description}
```

The category is one of:

| | |
| --- | --- |
| `feat` | new capability |
| `fix` | corrected behaviour |
| `refactor` | behaviour preserved, structure changed |
| `docs` | documentation only |
| `test` | tests only |
| `chore` | dependencies, tooling, housekeeping |
| `perf` | measurably faster |
| `ci` | build and release pipeline |

Write the description in the imperative, lower case, with no trailing full
stop. Explain *why* in the body when the reason is not obvious from the diff.

```
feat: demote a claim whose observation aged past the policy window

Without this the review queue only grows, and a knowledge repository quietly
becomes a confident liar: a claim recorded once stays active forever and an
agent quotes a two-year-old observation as the present.
```

Commit messages, code, comments, and documentation are all in English.

## What a change needs

- **A test that fails without it.** New behaviour, and every bug fix, needs one.
  A bug fix without a regression test is an invitation for the bug to return.
- **`make check` passing.** Formatting, vet for this platform and for each of
  the three CI builds on, the linter, the race-enabled suite, the coverage
  floors below, and a build. This
  is the canonical proof; nothing else counts as one — but it runs the *suite*
  on one operating system only, so it is not evidence that CI will pass. The
  cross-platform vet catches an API that does not exist elsewhere; nothing local
  catches a behaviour that differs at run time. A permission bit one platform
  ignores, an error another words differently, a signal a third cannot deliver:
  CI is what finds those, and a change touching paths, permissions, signals, or
  file locking should say so rather than claim more than was checked.
- **Coverage holding.** `make cover` enforces 80% overall *and* a 75% floor per
  package. `make check` runs it, so this is not a separate step to remember —
  it was one until CI became the only place the floor was enforced, which meant
  the gate written to stop coverage sliding could only report the slide once it
  had been pushed. The per-package floor exists because the total was hiding
  what it was meant to expose: at 80.5% overall, the three packages holding nearly all the logic were
  each under the stated line, floated there by small pure packages in the
  nineties. An average over unequal packages is not a floor.
- **The spec, when the format changes.** `docs/SPEC.md` is normative and other
  tools may already read what it describes. A change to a file vat writes
  belongs there in the same commit; a test compares its enumerations against the
  code, so an omission fails the suite rather than shipping quietly.
- **A stated ordering before a retuned constant.** Ranking in
  `internal/brain/query.go` rests on constants nobody fitted to data. Changing
  one starts by writing down which result should come first and why, as a test,
  before looking at what the new value produces — decided afterwards, the
  expectation is whatever the new number happened to do. Each mechanism is
  pinned by a test that fails when that mechanism alone is switched off; check
  that it still does, because a suite that passes with a mechanism removed says
  nothing about it. The suite once passed with three of the five zeroed. Say in
  the pull request what the change was not measured against.
- **Doc comments on exported names.** Every package has a package comment
  saying what it owns.
- **Comments that explain why.** The code already says what it does. A comment
  earns its place by recording the reasoning, the trade-off, or the failure
  that a future reader would otherwise re-discover.

## Compatibility check

`make check` proves the tree against itself. It does not prove that a workspace
written by an older vat still behaves under this one. `scripts/compat-check.sh`
does. It builds v0.6.5, v0.7.0, v0.8.0 and v0.8.2 from their tags and the
working tree as the candidate, writes one small workspace with each old binary,
and checks, for each workspace with and without a `requires.vat` range, that:

- every read command writes nothing, and the candidate prints what v0.8.2
  prints (exit code, stdout and stderr), except for a short, commented list of
  permitted differences at the top of the script;
- a range that ends below the candidate makes every read command refuse with the
  code and message the too-new refusal has always had, naming `vat repair`;
- `vat repair` moves only the upper bound of that range, changes nothing on a
  second run, and leaves a workspace every older binary the range admits still
  reads without a new error.

Run it before a release, from a clean checkout with the tags fetched:

```sh
./scripts/compat-check.sh
```

It exits 0 only when every check holds, 1 when one fails, and 2 when it could
not run (a missing tag or tool, a failed build). Three environment variables
change what it covers: `VAT_COMPAT_VERSIONS` and `VAT_COMPAT_REFERENCE` choose
the old releases and the one the candidate must match, and
`VAT_COMPAT_CANDIDATE_VERSION` names the release the candidate is built as.
`VAT_COMPAT_WORKSPACES`, a colon-separated list of absolute directories, adds
the same checks on a copy of each one. The original is never written, and the
script reports it if a person changed it during the run.

It is not part of `make check` because it builds five binaries and runs several
hundred commands, which takes a few minutes. It runs on one operating system, so
CI remains the only proof for behaviour that differs between them.

## Design rules this project holds itself to

These are not style preferences. A pull request that breaks one of them will be
asked to change, however good it otherwise is.

1. **A rule that cannot be checked is not added.** If a new convention cannot
   become a `vat lint` rule or a `vat doctor` finding, it belongs in a document
   somewhere else.
2. **Never silently modify a working tree.** No stash, no reset, no checkout, no
   automatic merge. A state `vat` cannot resolve safely is reported and left
   alone.
3. **Never rewrite a remote to make something work.** A mismatch is a
   supply-chain signal, not a convenience problem.
4. **Never print a secret.** Findings about credentials are limited to
   existence, permissions, and age.
5. **Diagnosis and repair are separate commands.** `doctor` judges; it never
   fixes. `lint --fix` only regenerates what is generated.
6. **Report every finding at once.** These commands are run in a loop while
   cleaning a repository, and one finding per run makes that loop unbearable.
7. **Immutability by default.** Functions return new values rather than mutating
   arguments; `WithRepo` and `WithParticipant` are the pattern to follow.
8. **Dependencies stay near zero.** The current count is one. Adding a second
   needs a strong argument in the pull request.
9. **A new rule does not turn old records red.** A rule added in a release does
   not report an error on records written before it. It enters as a warning for
   one minor version, or it ships with a `vat repair` step that satisfies it.

## Package layout

| | |
| --- | --- |
| `cmd/vat` | entry point, signal handling |
| `internal/cli` | command tree, flags, output |
| `internal/manifest` | `vat.yaml` schema, validation, immutable updates |
| `internal/workspace` | root discovery, paths, `.gitignore` region |
| `internal/gitx` | the git command line |
| `internal/syncx` | the update state machine |
| `internal/doctor` | environment diagnosis |
| `internal/lint` | workspace rules and safe repair |
| `internal/harness` | generated regions, roles, runtime adapters |
| `internal/brain` | records, projections, lifecycle, query |
| `internal/changeset` | multi-repository completion records |
| `internal/evidence` | worker contracts |
| `internal/metrics` | measurement and the local ledger |
| `internal/fit` | the adoption break-even advisor |
| `internal/runner` | command execution across repositories |
| `internal/frontmatter` | YAML headers in Markdown |
| `internal/fsx` | atomic writes |
| `internal/ui` | terminal output |
| `internal/version` | build metadata |

`internal/brain` deliberately imports neither `manifest` nor `gitx`. A workspace
that never adopts the knowledge layer pays nothing for it, and the seam stays
clean enough that the package could be lifted out entirely. Please keep it that
way.

## Test style

Arrange, act, assert — with those comments when the sections are not obvious.
Name a test after the behaviour it pins down, not the function it calls:

```go
func TestADirtyWorkingTreeIsReportedAndLeftUntouched(t *testing.T)
func TestPromoteRefusesAClaimWithNoProvenance(t *testing.T)
```

When a test protects against a specific disaster, say so in a comment. The next
person to read it needs to know what it is defending.

## Reporting a security issue

Do not open a public issue. See [SECURITY.md](SECURITY.md).

## Code of conduct

By participating you agree to the [Code of Conduct](CODE_OF_CONDUCT.md).
