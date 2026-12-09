#!/usr/bin/env bash
# compat-check.sh: prove that a workspace written by an older vat behaves under
# the candidate binary as it does under the reference release, and that older
# binaries still read a workspace after the candidate's `vat repair`.
#
# It is not part of `make check`: it builds five binaries and runs several
# hundred commands. Run it before tagging a release (see CONTRIBUTING.md).
#
# Environment:
#   VAT_COMPAT_VERSIONS            old releases to test (default: v0.6.5 v0.7.0 v0.8.0 v0.8.2)
#   VAT_COMPAT_REFERENCE           the release the candidate must match (default: v0.8.2)
#   VAT_COMPAT_CANDIDATE_VERSION   version the candidate is built as (default: the tag on
#                                  HEAD, else the next minor after the newest reachable tag)
#   VAT_COMPAT_WORKSPACES          absolute directories separated by ':'; each is copied
#                                  and checked, never modified (default: none)
#   VAT_COMPAT_NO_PYTHON           when set, compare JSON without python3
#
# Exit status: 0 when every check holds, 1 when one fails, 2 for a usage or
# environment error (a missing tool, a missing tag, a build that failed).

set -euo pipefail

# --- Permitted differences between the candidate and the reference ----------
# Every other difference in exit code, stdout or stderr fails the check. An
# entry here needs a decision it traces to in the release's decision record.
#
#  1. The version string. The two binaries name different releases, so the
#     candidate's version is rewritten to the reference's before comparing.
#     Reason: it is the one thing a release changes by definition.
#  2. JSON keys that a decision added to an existing row. `vat repo list
#     --json` rows gain `workspace_default_branch` and `effective_branch`
#     (decision D5, item C5). The comparison requires every key and value of
#     the reference row to be present and equal in the candidate row, and
#     names no other extra key as acceptable.
#  3. Older binaries after repair on a workspace with no `requires.vat` range:
#     a binary older than 0.8.0 may report `brain/generated-drift` on
#     brain/CURRENT.md and brain/graph.json, because repair rebuilt them in the
#     current format and no range names that binary (decision D1, revision 5).
#     Each such line is printed as `expect`; any other new error still fails.
PERMITTED_JSON_KEYS="workspace_default_branch effective_branch"

DEFAULT_VERSIONS="v0.6.5 v0.7.0 v0.8.0 v0.8.2"
DEFAULT_REFERENCE="v0.8.2"
READ_NAMES="status doctor lint harness-check brain-check repo-list repo-list-json changeset-list changeset-list-json"
VERSION_VAR_SUFFIX="internal/version.Version"

KEEP=0
VERBOSE=0
PASSED=0
FAILED=0
TMP=""
HAS_GIT_FILES=0

usage() {
  cat <<'EOF'
usage: scripts/compat-check.sh [--keep] [--verbose] [-h|--help]

  --keep      leave the temporary directory in place and print its path
  --verbose   print every command the script runs

See the header of the script for the environment variables it reads.
EOF
}

die() {
  printf 'compat-check: %s\n' "$*" >&2
  exit 2
}

ok() {
  PASSED=$((PASSED + 1))
  printf 'ok   %s\n' "$1"
}

fail() {
  FAILED=$((FAILED + 1))
  printf 'FAIL %s\n' "$1"
  shift
  if [ $# -gt 0 ] && [ -n "$1" ]; then
    printf '%s\n' "$1" | head -n 40 | sed 's/^/     /'
  fi
}

note() { printf '%s\n' "$*"; }

# udiff A B [LINES]: a unified diff cut to a readable length. It always succeeds,
# so a difference never ends the script under set -e.
udiff() { diff -u "$1" "$2" | head -n "${3:-20}" || true; }

cleanup() {
  if [ -z "$TMP" ] || [ ! -f "$TMP/.compat-check-owner" ]; then
    return 0
  fi
  if [ "$KEEP" -eq 1 ]; then
    printf 'compat-check: kept %s\n' "$TMP"
    return 0
  fi
  # The marker file proves this script created the directory; nothing else is
  # ever removed.
  # Git object files are read-only, and rm asks about each one on a terminal.
  chmod -R u+w "$TMP" 2>/dev/null || true
  rm -r "$TMP" 2>/dev/null || true
}
trap cleanup EXIT
# A command that fails where the script did not expect it must not end the run
# in silence: name the line, and report it as an environment error.
set -E
trap 'printf "compat-check: internal error near line %s (exit status %s)\n" "$LINENO" "$?" >&2; exit 2' ERR

for arg in "$@"; do
  case "$arg" in
    --keep) KEEP=1 ;;
    --verbose) VERBOSE=1 ;;
    -h | --help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done

# --- Environment -------------------------------------------------------------
command -v go >/dev/null 2>&1 || die "go is not on PATH"
command -v git >/dev/null 2>&1 || die "git is not on PATH"
SCRIPT_DIR=$(cd "$(dirname "$0")" && pwd -P)
ROOT=$(git -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null) || die "this script must live in a git checkout of vat"
ROOT=$(cd "$ROOT" && pwd -P)

VERSIONS=${VAT_COMPAT_VERSIONS:-$DEFAULT_VERSIONS}
REF_VERSION=${VAT_COMPAT_REFERENCE:-$DEFAULT_REFERENCE}
case " $VERSIONS " in
  *" $REF_VERSION "*) ;;
  *) die "reference $REF_VERSION is not in VAT_COMPAT_VERSIONS ($VERSIONS)" ;;
esac
for tag in $VERSIONS; do
  git -C "$ROOT" rev-parse -q --verify "refs/tags/$tag^{commit}" >/dev/null ||
    die "tag $tag is not in this clone; run git fetch --tags"
done

PYTHON=""
if [ -z "${VAT_COMPAT_NO_PYTHON:-}" ] && command -v python3 >/dev/null 2>&1; then
  PYTHON=python3
fi

if command -v sha256sum >/dev/null 2>&1; then
  HASH_CMD=(sha256sum)
else
  HASH_CMD=(shasum -a 256)
fi
if [ "$(uname -s)" = Darwin ]; then
  STAT_FMT=(-f '%N %z %Fm')
else
  STAT_FMT=(-c '%n %s %y')
fi

# A semver bump of a vX.Y.Z string: prints X.Y.Z with the minor increased.
next_minor() {
  local bare=${1#v}
  local major=${bare%%.*}
  local rest=${bare#*.}
  local minor=${rest%%.*}
  printf '%s.%s.0\n' "$major" "$((minor + 1))"
}

minor_line() {
  local bare=${1#v}
  local major=${bare%%.*}
  local rest=${bare#*.}
  printf '%s.%s.0\n' "$major" "${rest%%.*}"
}

candidate_version() {
  if [ -n "${VAT_COMPAT_CANDIDATE_VERSION:-}" ]; then
    printf '%s\n' "$VAT_COMPAT_CANDIDATE_VERSION"
    return 0
  fi
  local exact newest
  exact=$(git -C "$ROOT" tag --points-at HEAD --list 'v[0-9]*' | sort -V | tail -n 1)
  if [ -n "$exact" ]; then
    printf '%s\n' "$exact"
    return 0
  fi
  newest=$(git -C "$ROOT" describe --tags --abbrev=0 --match 'v[0-9]*' HEAD 2>/dev/null) ||
    die "no release tag is reachable from HEAD; set VAT_COMPAT_CANDIDATE_VERSION"
  printf 'v%s\n' "$(next_minor "$newest")"
}
CAND_VERSION=$(candidate_version)

# --- Workspace of the script itself -----------------------------------------
TMP=$(mktemp -d "${TMPDIR:-/tmp}/vat-compat.XXXXXX") || die "cannot create a temporary directory"
TMP=$(cd "$TMP" && pwd -P)
printf '%s\n' "$$" >"$TMP/.compat-check-owner"
BIN_DIR=$TMP/bin
SRC_DIR=$TMP/src
FX=$TMP/fixtures
VAR=$TMP/variants
OUT=$TMP/out
SCRATCH_PARENT=$TMP/scratch
SCRATCH=$SCRATCH_PARENT/ws
SB_HOME=$TMP/home
SB_GITCONFIG=$TMP/gitconfig
mkdir -p "$BIN_DIR" "$SRC_DIR" "$FX" "$VAR" "$OUT" "$SB_HOME" "$TMP/logs"
printf '[user]\n\tname = Compat Fixture\n\temail = fixture@example.invalid\n[init]\n\tdefaultBranch = main\n[protocol "file"]\n\tallow = always\n' >"$SB_GITCONFIG"

# Everything that runs vat or git against a fixture goes through sb, so none of
# the person's configuration leaks in and nothing is written outside TMP. The
# docker host points at a socket that does not exist, and no docker context or
# configuration directory is inherited: vat clean follows DOCKER_CONTEXT before
# DOCKER_HOST, so a command that looks for containers finds no engine and never
# reaches a real one.
sb() {
  env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE -u GIT_COMMON_DIR \
    -u GIT_AUTHOR_NAME -u GIT_AUTHOR_EMAIL -u GIT_AUTHOR_DATE \
    -u GIT_COMMITTER_NAME -u GIT_COMMITTER_EMAIL -u GIT_COMMITTER_DATE \
    -u DOCKER_CONTEXT -u DOCKER_CONFIG \
    HOME="$SB_HOME" XDG_CONFIG_HOME="$SB_HOME/.config" \
    GIT_CONFIG_GLOBAL="$SB_GITCONFIG" GIT_CONFIG_NOSYSTEM=1 \
    GIT_OPTIONAL_LOCKS=0 GIT_TERMINAL_PROMPT=0 NO_COLOR=1 \
    DOCKER_HOST="unix://$TMP/no-docker.sock" "$@"
}

vlog() {
  if [ "$VERBOSE" -eq 1 ]; then
    printf '  + %s\n' "$*" >&2
  fi
  return 0
}

# --- Binaries ----------------------------------------------------------------
# The version variable's import path is read from the tree's own Makefile, so
# each binary is stamped the way that release stamped itself.
ldflag_for() {
  local makefile=$1 module path
  module=$(sed -n 's/^MODULE[[:space:]]*:\{0,1\}=[[:space:]]*//p' "$makefile" | head -n 1)
  path=$(grep -o -E -- "-X [^ ]*$VERSION_VAR_SUFFIX=" "$makefile" | head -n 1 || true)
  [ -n "$module" ] && [ -n "$path" ] || return 1
  path=${path#-X }
  path=${path%=}
  # shellcheck disable=SC2016 # the Makefile variable is literal text to match
  path=$(printf '%s' "$path" | sed 's|\$(MODULE)|'"$module"'|')
  printf -- '-X %s=%s\n' "$path" "$2"
}

build_into() {
  local srcdir=$1 version=$2 out=$3 flag
  flag=$(ldflag_for "$srcdir/Makefile" "$version") || die "cannot read the version linker variable from $srcdir/Makefile"
  vlog "go build $flag -> $out"
  (cd "$srcdir" && go build -trimpath -ldflags "$flag" -o "$out" ./cmd/vat) >"$TMP/logs/build-$version.log" 2>&1 ||
    { tail -n 20 "$TMP/logs/build-$version.log" >&2; die "go build failed for $version"; }
  local reported
  reported=$("$out" version | head -n 1)
  case "$reported" in
    "vat $version" | "vat $version "*) ;;
    *) die "binary built as $version reports: $reported" ;;
  esac
}

for tag in $VERSIONS; do
  mkdir -p "$SRC_DIR/$tag"
  git -C "$ROOT" archive "$tag" | tar -x -C "$SRC_DIR/$tag"
  build_into "$SRC_DIR/$tag" "$tag" "$BIN_DIR/vat-$tag"
done
build_into "$ROOT" "$CAND_VERSION" "$BIN_DIR/vat-candidate"
REF_BIN=$BIN_DIR/vat-$REF_VERSION
CAND_BIN=$BIN_DIR/vat-candidate
note "info binaries built: $VERSIONS and candidate $CAND_VERSION (reference $REF_VERSION)"

has_command() {
  local bin=$1
  shift
  sb "$bin" "$@" --help >/dev/null 2>&1
}

# --- Small helpers -----------------------------------------------------------
# requires_of prints the requires.vat value of a workspace, or nothing.
requires_of() {
  awk '
    /^requires:/ { inreq = 1; next }
    inreq && /^[^ \t#]/ { inreq = 0 }
    inreq && /^[ \t]+vat:/ {
      v = $0; sub(/^[ \t]+vat:[ \t]*/, "", v)
      q = substr(v, 1, 1)
      if (q == "\047" || q == "\"") { v = substr(v, 2); i = index(v, q); v = substr(v, 1, i - 1) }
      else { sub(/[ \t]+#.*$/, "", v); sub(/[ \t]+$/, "", v) }
      print v; exit
    }' "$1/vat.yaml" 2>/dev/null || true
}

# version_admits CONSTRAINT VERSION: success when every term holds, or when the
# constraint is empty. A prerelease suffix is ignored; the versions this script
# compares are releases.
version_admits() {
  awk -v c="$1" -v v="$2" '
    function num(s,   a) { sub(/^v/, "", s); sub(/[-+].*$/, "", s); split(s, a, "."); return a[1] * 1000000 + a[2] * 1000 + a[3] }
    BEGIN {
      n = split(c, t, /[ \t]+/); vv = num(v)
      for (i = 1; i <= n; i++) {
        if (t[i] == "") continue
        op = t[i]; sub(/[0-9v].*$/, "", op)
        tv = num(substr(t[i], length(op) + 1))
        if (op == ">=" && !(vv >= tv)) exit 1
        if (op == "<=" && !(vv <= tv)) exit 1
        if (op == ">" && !(vv > tv)) exit 1
        if (op == "<" && !(vv < tv)) exit 1
        if ((op == "=" || op == "==") && vv != tv) exit 1
      }
      exit 0
    }'
}

# expected_requires CONSTRAINT RUNNING prints what `vat repair` must do to the
# constraint, from decision D2: "none", "unchanged", "widen OLD NEW" or "blocked".
expected_requires() {
  local constraint=$1 running=$2 lower upper bound line
  if [ -z "$constraint" ]; then
    echo none
    return 0
  fi
  if version_admits "$constraint" "$running"; then
    echo unchanged
    return 0
  fi
  # shellcheck disable=SC2086 # the constraint is split into its terms on purpose
  set -- $constraint
  if [ $# -ne 2 ]; then
    echo blocked
    return 0
  fi
  lower=$1
  upper=$2
  case "$lower" in ">="*) ;; *) echo blocked; return 0 ;; esac
  case "$upper" in "<="*) echo blocked; return 0 ;; "<"*) ;; *) echo blocked; return 0 ;; esac
  case "$running" in *-*) echo blocked; return 0 ;; esac
  bound=${upper#<}
  line=$(minor_line "$running")
  if [ "$bound" = "$line" ] && version_admits ">=$bound" "$running"; then
    echo "widen $bound $(next_minor "$running")"
    return 0
  fi
  echo blocked
}

# copy_tree SRC DST copies a directory with its mtimes and, where the file
# system has it, copy-on-write. When a workspace holds git files that carry
# absolute paths, the copy is rebased so it points at itself.
copy_tree() {
  local src=$1 dst=$2
  mkdir -p "$(dirname "$dst")"
  case "$(uname -s)" in
    Darwin) cp -Rpc "$src" "$dst" 2>/dev/null || cp -Rp "$src" "$dst" ;;
    *) cp -Rp --reflink=auto "$src" "$dst" 2>/dev/null || cp -Rp "$src" "$dst" ;;
  esac
  if [ "$HAS_GIT_FILES" -eq 1 ]; then
    rebase_paths "$src" "$dst"
  fi
}

# fresh_scratch SRC puts a copy of SRC at the one fixed path every command runs
# in, so output that names the workspace is identical between binaries.
fresh_scratch() {
  if [ -d "$SCRATCH_PARENT" ]; then
    chmod -R u+w "$SCRATCH_PARENT"
    rm -r "$SCRATCH_PARENT"
  fi
  mkdir -p "$SCRATCH_PARENT"
  copy_tree "$1" "$SCRATCH"
}

# fingerprint DIR prints every path with its size, mtime and content hash,
# including inside .git, in a stable order.
fingerprint() {
  (
    cd "$1"
    find . -type d | LC_ALL=C sort | sed 's/^/d /'
    find . ! -type d ! -type l -exec stat "${STAT_FMT[@]}" {} + | LC_ALL=C sort | sed 's/^/s /'
    find . -type l -exec stat "${STAT_FMT[@]}" {} + | LC_ALL=C sort | sed 's/^/l /'
    find . -type f -exec "${HASH_CMD[@]}" {} + | LC_ALL=C sort -k 2 | sed 's/^/h /'
  )
}

# --- Running commands --------------------------------------------------------
read_args() {
  case "$1" in
    status) echo status ;;
    doctor) echo doctor ;;
    lint) echo lint ;;
    harness-check) echo harness check ;;
    brain-check) echo brain check ;;
    repo-list) echo repo list ;;
    repo-list-json) echo repo list --json ;;
    changeset-list) echo changeset list ;;
    changeset-list-json) echo changeset list --json ;;
  esac
}

# run_one BIN KEY NAME ARGS...: run in the scratch directory, store code, stdout
# and stderr under OUT/KEY.
run_one() {
  local bin=$1 key=$2 name=$3 rc=0
  shift 3
  mkdir -p "$OUT/$key"
  vlog "$bin $*"
  (cd "$SCRATCH" && sb "$bin" "$@" >"$OUT/$key/$name.out" 2>"$OUT/$key/$name.err" </dev/null) || rc=$?
  printf '%s\n' "$rc" >"$OUT/$key/$name.code"
}

# reads BIN SRC KEY [extras]: copy SRC to the scratch path, fingerprint it, run
# every read command, fingerprint again. A difference is recorded in
# OUT/KEY/wrote. With "extras", the candidate-only plan commands run as well.
reads() {
  local bin=$1 src=$2 key=$3 extras=${4:-} name
  rm -f "$OUT/$key/wrote" 2>/dev/null || true
  mkdir -p "$OUT/$key"
  fresh_scratch "$src"
  fingerprint "$SCRATCH" >"$OUT/$key/fp.before"
  for name in $READ_NAMES; do
    # shellcheck disable=SC2046 # the command line is split into words on purpose
    run_one "$bin" "$key" "$name" $(read_args "$name")
  done
  if [ -n "$extras" ]; then
    if [ "$HAVE_REPAIR" -eq 1 ]; then run_one "$bin" "$key" repair-check repair --check; fi
    if [ "$HAVE_HOOKS" -eq 1 ]; then run_one "$bin" "$key" hooks-check hooks check; fi
    if [ "$HAVE_CLEAN" -eq 1 ]; then run_one "$bin" "$key" clean clean; fi
  fi
  fingerprint "$SCRATCH" >"$OUT/$key/fp.after"
  if ! diff -u "$OUT/$key/fp.before" "$OUT/$key/fp.after" >"$OUT/$key/wrote"; then
    :
  else
    rm -f "$OUT/$key/wrote"
  fi
}

report_writes() {
  local label=$1 key=$2
  if [ -f "$OUT/$key/wrote" ]; then
    fail "$label" "the directory changed while read commands ran:
$(cat "$OUT/$key/wrote")"
  else
    ok "$label"
  fi
}

# normalise_candidate FILE: permitted difference 1, the version string.
normalise_candidate() {
  local bare_cand=${CAND_VERSION#v} bare_ref=${REF_VERSION#v}
  bare_cand=${bare_cand//./\\.}
  sed -e "s/v$bare_cand/v$bare_ref/g" -e "s/\([^0-9.]\)$bare_cand\([^0-9.]\)/\1$bare_ref\2/g" "$1"
}

# json_compatible REF CAND: permitted difference 2. Success when every key and
# value of REF is in CAND and CAND adds only permitted keys.
json_compatible() {
  if [ -n "$PYTHON" ]; then
    "$PYTHON" -I - "$1" "$2" "$PERMITTED_JSON_KEYS" <<'PY'
import json, sys
ref_path, cand_path, allowed = sys.argv[1], sys.argv[2], set(sys.argv[3].split())

def covers(ref, cand, where):
    if isinstance(ref, dict):
        if not isinstance(cand, dict):
            return "%s: expected an object" % where
        for key in ref:
            if key not in cand:
                return "%s: key %r is missing" % (where, key)
            problem = covers(ref[key], cand[key], where + "." + key)
            if problem:
                return problem
        for key in cand:
            if key not in ref and key not in allowed:
                return "%s: unexpected extra key %r" % (where, key)
        return None
    if isinstance(ref, list):
        if not isinstance(cand, list) or len(ref) != len(cand):
            return "%s: lists differ in length" % where
        for index, pair in enumerate(zip(ref, cand)):
            problem = covers(pair[0], pair[1], "%s[%d]" % (where, index))
            if problem:
                return problem
        return None
    return None if ref == cand else "%s: %r != %r" % (where, ref, cand)

def load(path):
    with open(path, "rb") as handle:
        data = handle.read()
    try:
        return json.loads(data.decode("utf-8")), data
    except ValueError:
        return None, data

ref, ref_raw = load(ref_path)
cand, cand_raw = load(cand_path)
if ref is None or cand is None:
    sys.exit(0 if ref_raw == cand_raw else 1)
problem = covers(ref, cand, "$")
if problem:
    print(problem)
    sys.exit(1)
PY
  else
    # Without python3: the output is indented JSON with one key per line, so
    # the permitted keys are removed line by line, and a comma left dangling
    # before a closing bracket is repaired. This cannot see a changed value
    # inside a removed key; it only needs to see the rest equal.
    strip_permitted_keys "$2" | cmp -s "$1" -
  fi
}

strip_permitted_keys() {
  awk -v keys="$PERMITTED_JSON_KEYS" '
    BEGIN { n = split(keys, k, " ") }
    {
      for (i = 1; i <= n; i++) if ($0 ~ ("^[ \t]*\"" k[i] "\":")) next
      if (have) {
        if ($0 ~ /^[ \t]*[}\]]/) sub(/,$/, "", prev)
        print prev
      }
      prev = $0; have = 1
    }
    END { if (have) print prev }' "$1"
}

# compare_reads LABEL REFKEY CANDKEY: the candidate's code, stdout and stderr
# equal the reference's, apart from the permitted differences above.
compare_reads() {
  local label=$1 refkey=$2 candkey=$3 name problems="" cand_out cand_err
  for name in $READ_NAMES; do
    [ -f "$OUT/$refkey/$name.code" ] && [ -f "$OUT/$candkey/$name.code" ] || continue
    if ! cmp -s "$OUT/$refkey/$name.code" "$OUT/$candkey/$name.code"; then
      problems="$problems
$name: exit $(cat "$OUT/$candkey/$name.code"), the reference exits $(cat "$OUT/$refkey/$name.code")"
    fi
    cand_out=$OUT/$candkey/$name.norm.out
    cand_err=$OUT/$candkey/$name.norm.err
    normalise_candidate "$OUT/$candkey/$name.out" >"$cand_out"
    normalise_candidate "$OUT/$candkey/$name.err" >"$cand_err"
    case "$name" in
      *-json)
        if ! json_compatible "$OUT/$refkey/$name.out" "$cand_out" >"$OUT/$candkey/$name.jsonwhy" 2>&1; then
          problems="$problems
$name: JSON differs beyond the permitted keys: $(cat "$OUT/$candkey/$name.jsonwhy")
$(udiff "$OUT/$refkey/$name.out" "$cand_out" 20)"
        fi
        ;;
      *)
        if ! cmp -s "$OUT/$refkey/$name.out" "$cand_out"; then
          problems="$problems
$name: stdout differs
$(udiff "$OUT/$refkey/$name.out" "$cand_out" 20)"
        fi
        ;;
    esac
    if ! cmp -s "$OUT/$refkey/$name.err" "$cand_err"; then
      problems="$problems
$name: stderr differs
$(udiff "$OUT/$refkey/$name.err" "$cand_err" 20)"
    fi
  done
  if [ -z "$problems" ]; then
    ok "$label"
  else
    fail "$label" "$problems"
  fi
}

# --- Fixtures ----------------------------------------------------------------
# Each fixture is written by that version's own binary and git, nothing else.
fixture_step() {
  local version=$1 description=$2 rc=0
  shift 2
  local log=$TMP/logs/fixture-$version.log
  vlog "$*"
  (cd "$FIXTURE_WS" && sb "$@") >>"$log" 2>&1 </dev/null || rc=$?
  if [ "$rc" -ne 0 ]; then
    note "skip $version: $description (exit $rc: $(tail -n 1 "$log" | cut -c 1-100))"
  fi
  return 0
}

fixture_commit() {
  local dir=$1
  sb git -C "$dir" add -A >/dev/null 2>&1
  sb git -C "$dir" commit -q --allow-empty -m "fixture" >/dev/null 2>&1
  sb git -C "$dir" push -q origin main >/dev/null 2>&1 || true
}

build_fixture() {
  local version=$1 bin=$BIN_DIR/vat-$1 dir=$FX/$1 name
  FIXTURE_WS=$dir/ws
  mkdir -p "$dir/remotes" "$dir/seed" "$FIXTURE_WS"
  : >"$TMP/logs/fixture-$version.log"
  for name in alpha beta brain; do
    sb git init -q --bare "$dir/remotes/$name.git"
    sb git init -q "$dir/seed/$name"
    printf '# %s\n' "$name" >"$dir/seed/$name/README.md"
    sb git -C "$dir/seed/$name" add README.md
    sb git -C "$dir/seed/$name" commit -q -m "seed $name"
    sb git -C "$dir/seed/$name" remote add origin "$dir/remotes/$name.git"
    sb git -C "$dir/seed/$name" push -q origin main
  done
  sb git -C "$FIXTURE_WS" init -q
  (cd "$FIXTURE_WS" && sb "$bin" init --name fixture) >>"$TMP/logs/fixture-$version.log" 2>&1 ||
    die "$version: vat init failed in the fixture: $(tail -n 3 "$TMP/logs/fixture-$version.log")"
  local checks=""
  if sb "$bin" repo add --help 2>&1 | grep -q -- '--checks'; then checks="--checks true"; fi
  for name in alpha beta; do
    # shellcheck disable=SC2086 # $checks is empty or two words
    fixture_step "$version" "repo add $name" "$bin" repo add "$name" --origin "$dir/remotes/$name.git" --branch main $checks
  done
  fixture_step "$version" "repo add brain" "$bin" repo add brain --origin "$dir/remotes/brain.git" --role brain --branch main
  if has_command "$bin" harness render; then
    fixture_step "$version" "harness render" "$bin" harness render
  else
    note "skip $version: harness render (the command does not exist)"
  fi
  fixture_step "$version" "brain init" "$bin" brain init brain
  fixture_step "$version" "brain new decision" "$bin" brain new decision --title "Orders own idempotency keys" --claim historical --owner alpha
  fixture_step "$version" "brain new gap" "$bin" brain new gap --title "Retries can double submit" --claim current-state --owner beta --source-path README.md
  # v0.6.5 takes the reviewer on the command line; later releases read the git author.
  local reviewer=""
  if sb "$bin" brain promote --help 2>&1 | grep -q -- '--reviewer'; then reviewer="--reviewer fixture"; fi
  # shellcheck disable=SC2086 # $reviewer is empty or two words
  fixture_step "$version" "brain promote" "$bin" brain promote D-0001 $reviewer
  fixture_step "$version" "brain build" "$bin" brain build
  for name in alpha beta brain; do
    if [ -d "$FIXTURE_WS/$name/.git" ]; then fixture_commit "$FIXTURE_WS/$name"; fi
  done
  fixture_step "$version" "changeset new CS-0001" "$bin" changeset new "First change" --repos alpha,beta
  fixture_step "$version" "changeset new CS-0002" "$bin" changeset new "Second change" --repos alpha
  fixture_step "$version" "changeset verify CS-0001" "$bin" changeset verify CS-0001
  local record="--acceptance fixture-accepted --force"
  if sb "$bin" changeset close --help 2>&1 | grep -q -- '--no-record'; then
    record="$record --no-record fixture-has-no-knowledge"
  fi
  # shellcheck disable=SC2086 # $record is words on purpose
  fixture_step "$version" "changeset close CS-0001" "$bin" changeset close CS-0001 $record
  fixture_commit "$FIXTURE_WS"
  local line
  line=$(grep -n 'requires' "$FIXTURE_WS/vat.yaml" || true)
  note "info $version: fixture written; requires block: ${line:-none}"
}

# make_adopted DIR makes the second variant: the fixture plus the block real
# workspaces carry, appended as they write it, quoted.
make_adopted() {
  local src=$1 dst=$2 range
  range=">=$(minor_line "$REF_VERSION") <$(next_minor "$REF_VERSION")"
  copy_tree "$src" "$dst"
  printf "requires:\n  vat: '%s'\n" "$range" >>"$dst/vat.yaml"
}

# --- The checks for one workspace directory ----------------------------------
# run_variant KEY LABEL DIR FORCE_GATE
run_variant() {
  local key=$1 label=$2 dir=$3 force_gate=$4 constraint admitted=0 verdict kind old new
  constraint=$(requires_of "$dir")
  verdict=$(expected_requires "$constraint" "$CAND_VERSION")
  read -r kind old new <<EOF
$verdict
EOF

  reads "$REF_BIN" "$dir" "$key.ref"
  report_writes "$label: reference read commands write nothing" "$key.ref"
  reads "$CAND_BIN" "$dir" "$key.cand" extras
  report_writes "$label: candidate read commands, repair --check and the plan commands write nothing" "$key.cand"

  if [ -z "$constraint" ] || version_admits "$constraint" "$CAND_VERSION"; then admitted=1; fi

  if [ "$force_gate" -eq 1 ] || [ "$admitted" -eq 0 ]; then
    check_too_new_gate "$label" "$key"
  else
    compare_reads "$label: candidate output on the workspace as found equals $REF_VERSION" "$key.ref" "$key.cand"
    if grep -q -e 'requires vat' -e 'vat repair' "$OUT/$key.cand"/*.err 2>/dev/null; then
      fail "$label: candidate reads a workspace with no refusing constraint" "$(grep -h -e 'requires vat' -e 'vat repair' "$OUT/$key.cand"/*.err | head -n 3)"
    else
      ok "$label: candidate reads the workspace without a refusal"
    fi
  fi

  check_repair "$key" "$label" "$dir" "$constraint" "$kind" "$old" "$new"
}

# check 4c: the too-new refusal.
check_too_new_gate() {
  local label=$1 key=$2 name bad="" code
  for name in $READ_NAMES; do
    code=$(cat "$OUT/$key.cand/$name.code")
    if [ "$code" != "$TOO_NEW_CODE" ]; then
      bad="$bad
$name: exit $code, the reference's too-new refusal exits $TOO_NEW_CODE"
    elif ! grep -q 'vat repair' "$OUT/$key.cand/$name.err"; then
      bad="$bad
$name: the refusal does not name vat repair: $(head -n 2 "$OUT/$key.cand/$name.err")"
    fi
  done
  if [ -z "$bad" ]; then
    ok "$label: every read command refuses the too-new binary, exits $TOO_NEW_CODE, and names vat repair"
  else
    fail "$label: too-new gate" "$bad"
  fi
  if [ "$HAVE_REPAIR" -eq 1 ]; then
    code=$(cat "$OUT/$key.cand/repair-check.code")
    if [ "$code" != 0 ] && grep -q 'requires' "$OUT/$key.cand/repair-check.out"; then
      ok "$label: vat repair --check runs and reports the pending requires change"
    else
      fail "$label: vat repair --check on a too-new workspace" "exit $code; stdout: $(head -n 5 "$OUT/$key.cand/repair-check.out")"
    fi
  fi
}

# checks 4d to 4f.
check_repair() {
  local key=$1 label=$2 dir=$3 constraint=$4 kind=$5 old=$6 new=$7 repaired code
  if [ "$HAVE_REPAIR" -eq 0 ]; then
    note "skip $label: repair (the candidate has no repair command)"
    return 0
  fi
  repaired=$VAR/$key.repaired
  fresh_scratch "$dir"
  code=0
  (cd "$SCRATCH" && sb "$CAND_BIN" repair >"$OUT/$key.repair.out" 2>"$OUT/$key.repair.err" </dev/null) || code=$?
  if [ "$kind" = blocked ]; then
    if [ "$code" -ne 0 ]; then
      ok "$label: repair refuses a range it may not widen (exit $code) and writes nothing"
    else
      fail "$label: repair on a range it may not widen" "exit 0, the range is $constraint"
    fi
    note "skip $label: old binaries after repair (repair changed nothing)"
    return 0
  fi
  if [ "$code" -ne 0 ]; then
    fail "$label: repair exits 0" "exit $code
$(head -n 12 "$OUT/$key.repair.err") $(head -n 12 "$OUT/$key.repair.out")"
  else
    ok "$label: repair exits 0"
  fi
  check_requires_diff "$label" "$dir/vat.yaml" "$SCRATCH/vat.yaml" "$kind" "$old" "$new"

  fingerprint "$SCRATCH" >"$OUT/$key.fp1"
  code=0
  (cd "$SCRATCH" && sb "$CAND_BIN" repair >"$OUT/$key.repair2.out" 2>"$OUT/$key.repair2.err" </dev/null) || code=$?
  fingerprint "$SCRATCH" >"$OUT/$key.fp2"
  if [ "$code" -eq 0 ] && cmp -s "$OUT/$key.fp1" "$OUT/$key.fp2"; then
    ok "$label: a second repair exits 0 and changes no byte and no mtime"
  else
    fail "$label: a second repair changes nothing" "exit $code
$(udiff "$OUT/$key.fp1" "$OUT/$key.fp2" 30)"
  fi
  copy_tree "$SCRATCH" "$repaired"

  check_old_binaries "$key" "$label" "$dir" "$repaired" "$kind" "$old" "$new"
  reads "$REF_BIN" "$repaired" "$key.rep.ref"
  report_writes "$label: reference read commands on the repaired workspace write nothing" "$key.rep.ref"
  reads "$CAND_BIN" "$repaired" "$key.rep.cand"
  report_writes "$label: candidate read commands on the repaired workspace write nothing" "$key.rep.cand"
  compare_reads "$label: candidate output on the repaired workspace equals $REF_VERSION" "$key.rep.ref" "$key.rep.cand"
}

# check 4d: what repair did to vat.yaml.
check_requires_diff() {
  local label=$1 before=$2 after=$3 kind=$4 old=$5 new=$6 removed added expected
  case "$kind" in
    none | unchanged)
      if cmp -s "$before" "$after"; then
        ok "$label: repair leaves vat.yaml byte-identical ($kind)"
      else
        fail "$label: repair leaves vat.yaml byte-identical ($kind)" "$(udiff "$before" "$after" 20)"
      fi
      ;;
    widen)
      removed=$(diff "$before" "$after" | grep '^< ' | sed 's/^< //' || true)
      added=$(diff "$before" "$after" | grep '^> ' | sed 's/^> //' || true)
      expected=${removed/<$old/<$new}
      if [ -n "$removed" ] && [ "$(printf '%s\n' "$removed" | wc -l | tr -d ' ')" -eq 1 ] &&
        [ "$(printf '%s\n' "$added" | wc -l | tr -d ' ')" -eq 1 ] && [ "$added" = "$expected" ] &&
        [ "$removed" != "$added" ]; then
        ok "$label: repair rewrites one line of vat.yaml, only the upper bound, <$old to <$new"
      else
        fail "$label: repair rewrites exactly one line, only the upper bound" "$(udiff "$before" "$after" 20)"
      fi
      ;;
  esac
}

# check 4e: older binaries after repair.
check_old_binaries() {
  local key=$1 label=$2 dir=$3 repaired=$4 kind=$5 old=$6 new=$7 constraint tag admits name bad before_key after_key case_name
  constraint=$(requires_of "$dir")
  for tag in $VERSIONS; do
    before_key=$key.old-$tag.before
    after_key=$key.old-$tag.after
    reads "$BIN_DIR/vat-$tag" "$dir" "$before_key"
    reads "$BIN_DIR/vat-$tag" "$repaired" "$after_key"
    admits=1
    if [ -n "$constraint" ] && ! version_admits "$constraint" "$tag"; then admits=0; fi
    # Permitted difference 3 (decision D1, revision 5): with no range, nothing
    # names an older binary, and repair rebuilds the brain projections in the
    # candidate's format as `vat brain build` does. A binary that predates the
    # 0.8.0 projection format then reports drift on them; that, and only that,
    # is expected, and it is printed rather than passed silently.
    drift=""
    if [ -z "$constraint" ] && version_admits "<0.8.0" "$tag"; then drift=1; fi
    bad=""
    for name in $READ_NAMES; do
      rm -f "$OUT/$after_key/$name.expected" 2>/dev/null || true
      if [ "$admits" -eq 1 ]; then
        bad="$bad$(old_after_problem "$name" "$OUT/$before_key" "$OUT/$after_key" "$drift")"
        if [ -s "$OUT/$after_key/$name.expected" ]; then
          note "expect $label: $tag $name reports brain/generated-drift on the projections after repair; no requires.vat range names $tag, which predates the 0.8.0 projection format:"
          sed 's/^/     output: /' "$OUT/$after_key/$name.expected"
        fi
      else
        bad="$bad$(old_refused_problem "$name" "$OUT/$before_key" "$OUT/$after_key" "$old" "$new")"
      fi
    done
    if [ "$admits" -eq 1 ]; then case_name="the range admits it"; else case_name="the range does not admit it: output compared with its own before repair, range text normalised"; fi
    if [ -z "$bad" ]; then
      ok "$label: $tag reads the repaired workspace ($case_name)"
    else
      fail "$label: $tag reads the repaired workspace ($case_name)" "$bad"
    fi
  done
}

# error_lines FILES...: the lines that say something failed. A count summary
# such as "2 errors, 3 warnings across 42 rules" is judged by error_total
# instead, so a repair that fixed a warning does not look like a new failure.
error_lines() {
  cat "$@" | grep -E 'FAIL|[Ee]rror' | grep -v -E '[0-9]+ errors?, [0-9]+ warnings?' || true
}

# error_total FILES...: the sum of the error counts in the count summaries.
error_total() {
  cat "$@" | sed -n -E 's/.*[^0-9]([0-9]+) errors?, [0-9]+ warnings?.*/\1/p' |
    awk '{ total += $1 } END { print total + 0 }'
}

# old_after_problem NAME BEFORE AFTER [DRIFT] prints a line for a new failure.
# With DRIFT set, a new brain/generated-drift line on CURRENT.md or graph.json
# is written to AFTER/NAME.expected instead, and the exit 1 and error count it
# accounts for are not a failure. Any other new error line still is.
old_after_problem() {
  local name=$1 before=$2 after=$3 drift=${4:-} code_before code_after new_lines expected="" count_before count_after
  code_before=$(cat "$before/$name.code")
  code_after=$(cat "$after/$name.code")
  error_lines "$before/$name.out" "$before/$name.err" >"$after/$name.before-errors"
  new_lines=$(error_lines "$after/$name.out" "$after/$name.err" |
    grep -F -x -v -f "$after/$name.before-errors" || true)
  if [ -n "$drift" ] && [ -n "$new_lines" ]; then
    expected=$(printf '%s\n' "$new_lines" | grep -E 'brain/generated-drift.*(CURRENT\.md|graph\.json)' || true)
    new_lines=$(printf '%s\n' "$new_lines" | grep -v -E 'brain/generated-drift.*(CURRENT\.md|graph\.json)' || true)
    [ -z "$expected" ] || printf '%s\n' "$expected" >"$after/$name.expected"
  fi
  if [ "$code_after" -ne 0 ] && [ "$code_after" != "$code_before" ] &&
    ! { [ -n "$expected" ] && [ -z "$new_lines" ] && [ "$code_after" -eq 1 ]; }; then
    printf '\n%s: exit %s after repair, %s before' "$name" "$code_after" "$code_before"
  fi
  if [ -n "$new_lines" ]; then
    printf '\n%s: new error line after repair: %s' "$name" "$(printf '%s' "$new_lines" | head -n 3)"
  fi
  count_before=$(error_total "$before/$name.out" "$before/$name.err")
  count_after=$(error_total "$after/$name.out" "$after/$name.err")
  if [ -n "$expected" ]; then
    count_after=$((count_after - $(printf '%s\n' "$expected" | wc -l | tr -d ' ')))
  fi
  if [ "$count_after" -gt "$count_before" ]; then
    printf '\n%s: %s errors reported after repair, %s before' "$name" "$count_after" "$count_before"
  fi
}

# old_refused_problem: for a binary the range does not admit, its behaviour on
# the repaired directory equals its own behaviour before the repair, once the
# new bound is read as the old one in its message.
old_refused_problem() {
  local name=$1 before=$2 after=$3 old=$4 new=$5 stream
  if ! cmp -s "$before/$name.code" "$after/$name.code"; then
    printf '\n%s: exit changed from %s to %s' "$name" "$(cat "$before/$name.code")" "$(cat "$after/$name.code")"
  fi
  for stream in out err; do
    if [ -n "$old" ]; then
      sed "s/<$new/<$old/g" "$after/$name.$stream" >"$after/$name.$stream.norm"
    else
      cp "$after/$name.$stream" "$after/$name.$stream.norm"
    fi
    if ! cmp -s "$before/$name.$stream" "$after/$name.$stream.norm"; then
      printf '\n%s: %s changed after repair' "$name" "$stream"
    fi
  done
}

# --- Probes of the candidate -------------------------------------------------
HAVE_REPAIR=0
HAVE_HOOKS=0
HAVE_CLEAN=0
if has_command "$CAND_BIN" repair; then HAVE_REPAIR=1; else note "skip candidate: repair (the command does not exist on this tree)"; fi
if has_command "$CAND_BIN" hooks check; then HAVE_HOOKS=1; else note "skip candidate: hooks check (the command does not exist on this tree)"; fi
if has_command "$CAND_BIN" clean; then HAVE_CLEAN=1; else note "skip candidate: clean (the command does not exist on this tree)"; fi

# --- Real workspaces ----------------------------------------------------------
# A path prefix rewrite for the files git keeps that hold absolute paths.
rewrite_prefix() {
  local file=$1 from=$2 to=$3
  FROM="$from" TO="$to" awk '
    BEGIN { o = ENVIRON["FROM"]; n = ENVIRON["TO"]; lo = length(o) }
    {
      prefix = ""; rest = $0
      if (substr($0, 1, 8) == "gitdir: ") { prefix = "gitdir: "; rest = substr($0, 9) }
      if (index(rest, o) == 1) {
        after = substr(rest, lo + 1, 1)
        if (after == "" || after == "/") rest = n substr(rest, lo + 1)
      }
      print prefix rest
    }' "$file" >"$file.compat-tmp" && cat "$file.compat-tmp" >"$file" && rm -f "$file.compat-tmp"
}

# rebase_paths FROM TO: in the copy at TO, rewrite every absolute path that
# starts with FROM to start with TO.
rebase_paths() {
  local from=$1 to=$2 from_phys file
  from_phys=$(cd "$from" && pwd -P)
  find "$to" \( -name node_modules -o \( -name .git -type d \) \) -prune -o -name .git -type f -print 2>/dev/null |
    while IFS= read -r file; do
      rewrite_prefix "$file" "$from" "$to"
      [ "$from_phys" = "$from" ] || rewrite_prefix "$file" "$from_phys" "$to"
    done
  find "$to" -path '*/.git/worktrees/*' \( -name gitdir -o -name commondir \) -type f 2>/dev/null |
    while IFS= read -r file; do
      rewrite_prefix "$file" "$from" "$to"
      [ "$from_phys" = "$from" ] || rewrite_prefix "$file" "$from_phys" "$to"
    done
}

# gitfile_target FILE prints the directory a .git file points at, resolved.
gitfile_target() {
  local file=$1 target base
  target=$(sed -n 's/^gitdir: //p' "$file" | head -n 1)
  [ -n "$target" ] || return 1
  case "$target" in /*) ;; *) target=$(dirname "$file")/$target ;; esac
  base=$(dirname "$target")
  if [ -d "$base" ]; then
    printf '%s/%s\n' "$(cd "$base" && pwd -P)" "$(basename "$target")"
  else
    printf '%s\n' "$target"
  fi
}

# originals_fingerprint DIR prints what must not change in the original: for
# the root and each directory below it (depth three at most) holding a .git
# entry, HEAD, status, stashes and the stat of the index and of vat.yaml, plus
# the same for a repository a .git file points to outside the workspace.
originals_fingerprint() {
  local root=$1 repo gitdir common
  {
    printf 'root %s\n' "$root"
    printf 'vat.yaml %s\n' "$(stat "${STAT_FMT[@]}" "$root/vat.yaml" 2>/dev/null || echo missing)"
    {
      printf '%s\n' "$root"
      find "$root" -maxdepth 4 -name .git -prune -print 2>/dev/null | sed 's|/\.git$||'
    } | LC_ALL=C sort -u | while IFS= read -r repo; do
      printf 'repo %s\n' "$repo"
      printf 'head %s\n' "$(sb git -C "$repo" rev-parse HEAD 2>&1 || true)"
      printf 'status\n%s\n' "$(sb git -C "$repo" status --porcelain 2>&1 || true)"
      printf 'stash\n%s\n' "$(sb git -C "$repo" stash list 2>&1 || true)"
      gitdir=$(sb git -C "$repo" rev-parse --git-path index 2>/dev/null || true)
      case "$gitdir" in "") ;; /*) ;; *) gitdir=$repo/$gitdir ;; esac
      printf 'index %s\n' "$(stat "${STAT_FMT[@]}" "$gitdir" 2>/dev/null || echo missing)"
      if [ -f "$repo/.git" ]; then
        gitdir=$(gitfile_target "$repo/.git" || true)
        if [ -n "$gitdir" ]; then
          common=$(cd "$gitdir" 2>/dev/null && sb git rev-parse --git-common-dir 2>/dev/null || true)
          [ -z "$common" ] || case "$common" in /*) ;; *) common=$gitdir/$common ;; esac
          printf 'outside-worktree-index %s\n' "$(stat "${STAT_FMT[@]}" "$gitdir/index" 2>/dev/null || echo missing)"
          printf 'outside-common-index %s\n' "$(stat "${STAT_FMT[@]}" "$common/index" 2>/dev/null || echo missing)"
          printf 'outside-common-head %s\n' "$(sb git --git-dir="$common" rev-parse HEAD 2>&1 || true)"
        fi
      fi
    done
  }
}

# detach_outside COPY: remove every .git file in the copy that points outside
# it, logging each; then assert none remains.
detach_outside() {
  local copy=$1 file target count=0 rel
  while IFS= read -r file; do
    target=$(gitfile_target "$file" || true)
    case "$target" in
      "$copy"/*) ;;
      *)
        rel=${file#"$copy"/}
        note "info detached $rel: its repository lives outside the workspace"
        rm -f "$file"
        ;;
    esac
  done < <(find "$copy" \( -name node_modules -o \( -name .git -type d \) \) -prune -o -name .git -type f -print 2>/dev/null)
  while IFS= read -r file; do
    target=$(gitfile_target "$file" || true)
    case "$target" in "$copy"/*) ;; *) count=$((count + 1)) ;; esac
  done < <(find "$copy" \( -name node_modules -o \( -name .git -type d \) \) -prune -o -name .git -type f -print 2>/dev/null)
  [ "$count" -eq 0 ]
}

check_real_workspace() {
  local index=$1 original=$2 copy before after label
  label="real workspace $index"
  case "$original" in /*) ;; *) fail "$label: $original is not an absolute path"; return 0 ;; esac
  if [ ! -f "$original/vat.yaml" ]; then
    fail "$label: $original has no vat.yaml"
    return 0
  fi
  original=$(cd "$original" && pwd -P)
  before=$TMP/real-$index.before
  after=$TMP/real-$index.after
  originals_fingerprint "$original" >"$before"
  copy=$VAR/real-$index/ws
  mkdir -p "$VAR/real-$index"
  case "$(uname -s)" in
    Darwin) cp -Rpc "$original" "$copy" 2>/dev/null || cp -Rp "$original" "$copy" ;;
    *) cp -Rp --reflink=auto "$original" "$copy" 2>/dev/null || cp -Rp "$original" "$copy" ;;
  esac
  HAS_GIT_FILES=1
  rebase_paths "$original" "$copy"
  if ! detach_outside "$copy"; then
    fail "$label: a .git file in the copy still points outside it; this workspace was skipped"
    originals_fingerprint "$original" >"$after"
    return 0
  fi
  run_variant "real$index" "$label" "$copy" 0
  originals_fingerprint "$original" >"$after"
  if cmp -s "$before" "$after"; then
    ok "$label: the original did not change during the run"
  else
    fail "$label: the original changed during the run; concurrent work by a person is the other possible cause" "$(udiff "$before" "$after" 30)"
  fi
}

# --- Main ---------------------------------------------------------------------
# The refusal code a too-new binary uses is read from the reference binary: a
# copy of its own fixture whose range ends below its version.
for tag in $VERSIONS; do
  build_fixture "$tag"
done

tooold_dir=$VAR/reference-refusal
copy_tree "$FX/$REF_VERSION/ws" "$tooold_dir"
printf "requires:\n  vat: '>=0.1.0 <%s'\n" "$(minor_line "$REF_VERSION")" >>"$tooold_dir/vat.yaml"
fresh_scratch "$tooold_dir"
TOO_NEW_CODE=0
(cd "$SCRATCH" && sb "$REF_BIN" status >/dev/null 2>&1 </dev/null) || TOO_NEW_CODE=$?
[ "$TOO_NEW_CODE" -ne 0 ] || die "the reference $REF_VERSION did not refuse a workspace whose range ends below it"
note "info the too-new refusal exits $TOO_NEW_CODE under $REF_VERSION"

for tag in $VERSIONS; do
  make_adopted "$FX/$tag/ws" "$VAR/$tag.adopted"
  run_variant "$tag.plain" "$tag/plain" "$FX/$tag/ws" 0
  run_variant "$tag.adopted" "$tag/adopted" "$VAR/$tag.adopted" 1
done

if [ -n "${VAT_COMPAT_WORKSPACES:-}" ]; then
  index=0
  old_ifs=$IFS
  IFS=:
  # shellcheck disable=SC2086 # split on the colon set above
  set -- $VAT_COMPAT_WORKSPACES
  IFS=$old_ifs
  for workspace in "$@"; do
    [ -n "$workspace" ] || continue
    index=$((index + 1))
    check_real_workspace "$index" "$workspace"
  done
else
  note "skip real workspaces: VAT_COMPAT_WORKSPACES is not set"
fi

printf 'compat-check: %d passed, %d failed\n' "$PASSED" "$FAILED"
if [ "$FAILED" -ne 0 ]; then
  exit 1
fi
