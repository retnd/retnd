#!/usr/bin/env bash
set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
CHECK="$REPO_ROOT/scripts/release/check-epic-v-closed.sh"

echo "==> EPIC V closing check: each guard fires on its violation and stays quiet on the control"

checks=0
failures=0
pass() { checks=$((checks + 1)); printf '    ok   %s\n' "$1"; }
fail() {
  checks=$((checks + 1)); failures=$((failures + 1))
  printf '    FAIL %s\n' "$1" >&2
  [ $# -gt 1 ] && printf '%s\n' "$2" | sed 's/^/         | /' >&2
}

[ -f "$CHECK" ] || { fail "scripts/release/check-epic-v-closed.sh exists"; echo "epic-v-closure: $checks checks, $failures failures"; exit 1; }

SANDBOX="$(mktemp -d "${TMPDIR:-/tmp}/epic-v-closure.XXXXXX")"
case "$SANDBOX" in
  /*/epic-v-closure.*) ;;
  *) echo "refusing to use sandbox path [$SANDBOX]" >&2; exit 1 ;;
esac
trap 'rm -rf "$SANDBOX"' EXIT
. "$REPO_ROOT/scripts/tests/lib/closure-to-file.sh"

FIXTURES=core/tests/compat/testdata/configs
V_PAIR_15="$FIXTURES/15-previous-external-keys.yaml"
V_PAIR_70="$FIXTURES/70-invalid-previous-external-key-two-sources.yaml"

matrix() {
  printf '%s\n' \
    '| # | Outcome | Certifies | Where | Falsification |' \
    '| --- | --- | --- | --- | --- |' \
    "| V-01 | $1 | a claim | pkg/a_test.go | a plant, run 2026-12-18 |" \
    '' \
    '| ID | Claim | Executable proof | Falsification | Status | Waits on |' \
    '|---|---|---|---|---|---|' \
    "| V1.1 | a claim (V-01) | pkg:TestReal | a plant, run 2026-12-18 | $2 | - |" \
    "| V2.1 | a claim (V-01) | pkg:TestReal | a plant, run 2026-12-18 | $2 | - |" \
    "| VV.1 | a guard | pkg:TestReal | a plant, run 2026-12-18 | $3 | - |"
}

spec() {
  printf '%s\n' '# spec' '' '## Phase 1' '' '### Phase 1 exit gate' '' "- $1 **A phase one claim.**" '' \
    '### Phase 2 entry gate' '' '- [ ] not an exit-gate box' '' \
    '### Phase 2 exit gate' '' "- $2 **A phase two claim.**" '' '# 8. TDD contract' '' '- [ ] not an exit-gate box either'
}

migration() { printf -- '-- %s\n' "$1" > "$2/core/migrations/$1.sql"; }

make_repo() {
  local dir="$SANDBOX/$1" top="${2:-23}" n
  mkdir -p "$dir" && cd "$dir" || return 1
  git init -q . && git config user.name t && git config user.email t@example.invalid
  mkdir -p container apps/a/compose apps/b/compose apps/unraid/template apps/truenas/catalog \
    distribution/packaging apps/common/platform/capabilities core/migrations apps/a/docs docs/conformance "$FIXTURES"
  echo "services: {}" > container/compose.yaml
  echo "a: 1" > apps/a/compose/compose.yaml
  echo "b: 1" > apps/b/compose/compose.yaml
  echo "<x/>" > apps/unraid/template/retnd.xml
  echo "name: x" > apps/truenas/catalog/app.yaml
  for f in canonical compliance conformance submission; do echo "{}" > "distribution/packaging/$f.json"; done
  echo "package capabilities" > apps/common/platform/capabilities/capabilities.go
  for n in $(seq 21 "$top"); do printf -- '-- %s\n' "$n" > "core/migrations/00${n}_m${n}.sql"; done
  echo "readme" > apps/a/docs/README.md
  echo "poll_interval: 15m" > "$FIXTURES/01-legacy-scalars.yaml"
  echo "poll_interval: 30m" > "$FIXTURES/14-no-observability-block.yaml"
  git add -A && git commit -q -m base
  git rev-parse HEAD > "$SANDBOX/$1.base"
  printf 'retained_copy_encryption:\n  previous_external_keys:\n    - file: /k\n' > "$V_PAIR_15"
  printf 'retained_copy_encryption:\n  previous_external_keys:\n    - file: /k\n      env: K\n' > "$V_PAIR_70"
  matrix PASS PASS PASS > docs/conformance/epic-v-matrix.md
  spec "[x]" "[x]" > docs/EPIC-V-encryption-residue.md
  git add -A && git commit -q -m epic
  cd "$SANDBOX" || return 1
  printf '%s' "$dir"
}

run_check() { (cd "$1" && EPIC_V_ROOT="$1" EPIC_V_BASE="${BASE_OVERRIDE:-$(cat "$SANDBOX/$(basename "$1").base")}" EPIC_V_TIP="${TIP_OVERRIDE:-WORKTREE}" EPIC_V_SKIP_GO=1 bash "$CHECK" 2>&1); }

expect_pass() {
  local out rc
  out="$(run_check "$2")"; rc=$?
  if [ "$rc" -eq 0 ] && grep -q 'epic-v-closed: ok$' <<<"$out"; then pass "$1"; else fail "$1" "$out"; fi
}
expect_fail() {
  local out rc
  out="$(run_check "$2")"; rc=$?
  if [ "$rc" -ne 0 ] && grep -qF "$3" <<<"$out"; then pass "$1"; else fail "$1" "exit $rc, wanted: $3
$out"; fi
}

r="$(make_repo control)"
expect_pass "control: no migration, both fixtures, no BLOCKED row and every exit-gate box ticked pass" "$r"

r="$(make_repo partial)"
matrix "BY HAND" PARTIAL PARTIAL > "$r/docs/conformance/epic-v-matrix.md"; (cd "$r" && git commit -qam x)
expect_pass "control: BY HAND and PARTIAL rows are not refused by the closing check" "$r"

r="$(make_repo outside)"
echo "more" >> "$r/apps/a/docs/README.md"; (cd "$r" && git commit -qam "docs")
expect_pass "control: a change beside the guarded places does not fire a guard" "$r"

r="$(make_repo other-box)"
printf '%s\n' '' '- [ ] a later section box' >> "$r/docs/EPIC-V-encryption-residue.md"; (cd "$r" && git commit -qam x)
expect_pass "control: an unticked box outside the two exit gates is not read as an exit-gate box" "$r"

msg='the canonical container contract moved'
r="$(make_repo g1-compose)"; echo "ports: ['9100:8080']" >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "the canonical deployment: a port added to container/compose.yaml is refused" "$r" "$msg"
r="$(make_repo g1-app-compose)"; echo "c: 1" >> "$r/apps/b/compose/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "the canonical deployment: an edit under apps/*/compose is refused, and named" "$r" "apps/b/compose/compose.yaml"
r="$(make_repo g1-new-compose)"; echo "n: 1" > "$r/apps/a/compose/compose.extra.yaml"
expect_fail "the canonical deployment: a new, untracked file under apps/*/compose is refused" "$r" "apps/a/compose/compose.extra.yaml"
r="$(make_repo g1-unraid)"; echo "<y/>" >> "$r/apps/unraid/template/retnd.xml"; (cd "$r" && git commit -qam x)
expect_fail "the canonical deployment: an edit to the Unraid template is refused" "$r" "apps/unraid/template/retnd.xml"
r="$(make_repo g1-truenas)"; echo "v: 2" >> "$r/apps/truenas/catalog/app.yaml"; (cd "$r" && git commit -qam x)
expect_fail "the canonical deployment: an edit to the TrueNAS catalog is refused" "$r" "apps/truenas/catalog/app.yaml"
for f in canonical compliance conformance submission; do
  r="$(make_repo "g1-$f")"; echo '{"x":1}' > "$r/distribution/packaging/$f.json"; (cd "$r" && git commit -qam x)
  expect_fail "the canonical deployment: an edit to packaging/$f.json is refused" "$r" "distribution/packaging/$f.json"
done
r="$(make_repo g1-caps)"; echo "// x" >> "$r/apps/common/platform/capabilities/capabilities.go"; (cd "$r" && git commit -qam x)
expect_fail "the capability contract: an edit under apps/common/platform/capabilities is refused" "$r" "apps/common/platform/capabilities/capabilities.go"

r="$(make_repo g2-added)"; migration 0024_key_usage "$r"; (cd "$r" && git add -A && git commit -qm x)
expect_fail "migrations: one added after V started at 0023 is refused, naming the number it started at" "$r" "ended at 0023 when EPIC V started"
expect_fail "migrations: the refusal names the added file" "$r" "0024_key_usage.sql"
r="$(make_repo g2-untracked)"; migration 0024_key_usage "$r"
expect_fail "migrations: a new, untracked migration is refused" "$r" "ended at 0023 when EPIC V started"
r="$(make_repo g2-edit)"; echo "-- changed" >> "$r/core/migrations/0023_m23.sql"; (cd "$r" && git commit -qam x)
expect_fail "migrations: an edit to the migration V started from is refused, and named" "$r" "0023_m23.sql"
r="$(make_repo g2-removed)"; (cd "$r" && git rm -q core/migrations/0022_m22.sql && git commit -qm x)
expect_fail "migrations: a removed migration is refused, and named" "$r" "0022_m22.sql"
r="$(make_repo g2-high 24)"; migration 0025_key_usage "$r"; (cd "$r" && git add -A && git commit -qm x)
expect_fail "migrations: the number is read from the base, so a repository that started at 0024 refuses a 0025" "$r" "ended at 0024 when EPIC V started"
r="$(make_repo g2-high-clean 24)"
expect_pass "control: a repository that started at 0024 and added nothing passes, so no literal number is compared" "$r"
r="$(make_repo g2-later 23)"; migration 0024_later_epic "$r"; (cd "$r" && git add -A && git commit -qm "later epic")
sha="$(cd "$r" && git rev-parse HEAD~1)"
out="$(TIP_OVERRIDE="$sha" run_check "$r")"; rc=$?
if [ "$rc" -eq 0 ] && grep -q 'epic-v-closed: ok$' <<<"$out"; then pass "control: a later epic's migration after EPIC_V_TIP is not this epic's"; else fail "a later epic's migration after EPIC_V_TIP" "$out"; fi

r="$(make_repo g3-missing-15)"; (cd "$r" && git rm -q "$V_PAIR_15" && git commit -qm x)
expect_fail "fixtures: a missing 15 is refused" "$r" "the two EPIC V compat fixtures are not both there"
r="$(make_repo g3-missing-70)"; (cd "$r" && git rm -q "$V_PAIR_70" && git commit -qm x)
expect_fail "fixtures: a missing 70 is refused" "$r" "15-previous-external-keys.yaml, 70-invalid-previous-external-key-two-sources.yaml"
r="$(make_repo g3-third)"; printf 'retained_copy_encryption:\n  previous_external_keys: []\n' > "$r/$FIXTURES/20-previous-again.yaml"; (cd "$r" && git add -A && git commit -qm x)
expect_fail "fixtures: a third fixture about previous_external_keys is refused, and named" "$r" "20-previous-again.yaml"
r="$(make_repo g3-third-keep)"; printf 'x: keep_previous\n' > "$r/$FIXTURES/21-keep.yaml"; (cd "$r" && git add -A && git commit -qm x)
expect_fail "fixtures: a third fixture that names keep_previous is refused" "$r" "21-keep.yaml"
r="$(make_repo g3-untracked)"; printf 'previous_external_keys: []\n' > "$r/$FIXTURES/22-untracked.yaml"
expect_fail "fixtures: a new, untracked fixture about the field is refused" "$r" "22-untracked.yaml"
r="$(make_repo g3-edited)"; echo "poll_interval: 99m" > "$r/$FIXTURES/01-legacy-scalars.yaml"; (cd "$r" && git commit -qam x)
expect_fail "fixtures: an edit to a fixture that existed when V started is refused, and named" "$r" "01-legacy-scalars.yaml"
r="$(make_repo g3-deleted)"; (cd "$r" && git rm -q "$FIXTURES/14-no-observability-block.yaml" && git commit -qm x)
expect_fail "fixtures: a fixture that existed when V started and is gone is refused, and named" "$r" "14-no-observability-block.yaml"
r="$(make_repo g3-other-epic)"; printf 'poll_interval: 5m\n' > "$r/$FIXTURES/18-another-epic.yaml"; (cd "$r" && git add -A && git commit -qm x)
expect_pass "control: a fixture another epic added, that never names V's field, is not this epic's" "$r"

r="$(make_repo g4-detail)"; matrix "BLOCKED (#1517)" PASS PASS > "$r/docs/conformance/epic-v-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a BLOCKED detailed row is refused, and named" "$r" "BLOCKED rows, and this epic does not close with one: V-01"
r="$(make_repo g4-gate)"; matrix PASS "BLOCKED (#1517)" PASS > "$r/docs/conformance/epic-v-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a BLOCKED phase 1 exit-gate row is refused, and named" "$r" "V1.1"
expect_fail "the matrix: a BLOCKED phase 2 exit-gate row is refused, and named" "$r" "V2.1"
r="$(make_repo g4-ledger)"; matrix PASS PASS "BLOCKED (#1517)" > "$r/docs/conformance/epic-v-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a BLOCKED ledger row is refused, and named" "$r" "VV.1"
r="$(make_repo g4-unread)"; matrix "FAIL (2026-12-18)" PASS PASS > "$r/docs/conformance/epic-v-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a detailed row whose outcome is not PASS, PARTIAL, BLOCKED or BY HAND is refused, and named" "$r" "no outcome the check can read: V-01"
r="$(make_repo g4-unread-empty)"; matrix "" PASS PASS > "$r/docs/conformance/epic-v-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a detailed row with an empty outcome is refused rather than read as clean" "$r" "no outcome the check can read: V-01"
r="$(make_repo g4-unread-gate)"; matrix PASS "TODO" PASS > "$r/docs/conformance/epic-v-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: an exit-gate row whose status is not one the check knows is refused, and named" "$r" "V1.1 V2.1"
r="$(make_repo g4-absent)"; rm "$r/docs/conformance/epic-v-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a missing matrix file is refused" "$r" "docs/conformance/epic-v-matrix.md does not exist"
r="$(make_repo g4-empty)"; printf '| # | Outcome |\n|---|---|\n' > "$r/docs/conformance/epic-v-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a matrix with no row at all is refused rather than read as clean" "$r" "no EPIC V row"

r="$(make_repo g5-phase1)"; spec "[ ]" "[x]" > "$r/docs/EPIC-V-encryption-residue.md"; (cd "$r" && git commit -qam x)
expect_fail "the spec: an unticked phase 1 exit-gate box is refused, and quoted" "$r" "A phase one claim."
r="$(make_repo g5-phase2)"; spec "[x]" "[ ]" > "$r/docs/EPIC-V-encryption-residue.md"; (cd "$r" && git commit -qam x)
expect_fail "the spec: an unticked phase 2 exit-gate box is refused, and quoted" "$r" "A phase two claim."
r="$(make_repo g5-nested)"; printf '%s\n' '# spec' '' '### Phase 1 exit gate' '' '- [x] **A phase one claim.**' '  - [ ] **A nested step left open.**' '' '### Phase 2 exit gate' '' '- [x] **A phase two claim.**' > "$r/docs/EPIC-V-encryption-residue.md"; (cd "$r" && git commit -qam x)
expect_fail "the spec: an unticked box indented under an exit-gate line is refused, and quoted" "$r" "A nested step left open."
r="$(make_repo g5-no-boxes)"; printf '%s\n' '### Phase 1 exit gate' '' '1. **A claim.**' '' '### Phase 2 exit gate' '' '- [x] **Two.**' > "$r/docs/EPIC-V-encryption-residue.md"; (cd "$r" && git commit -qam x)
expect_fail "the spec: an exit gate with no checkbox line is refused" "$r" "no checkbox line"

r="$(make_repo default-tip)"
out="$(cd "$r" && env -u EPIC_V_TIP EPIC_V_ROOT="$r" EPIC_V_BASE="$(cat "$SANDBOX/default-tip.base")" EPIC_V_SKIP_GO=1 bash "$CHECK" 2>&1)"; rc=$?
if [ "$rc" -eq 2 ] && grep -q 'the tip commit [0-9a-f]\{40\} is not in this checkout' <<<"$out"; then pass "the tip defaults to a commit that closed the epic's implementation, not to the work tree"; else fail "the default tip is a commit" "exit $rc: $out"; fi

default_tip="$(sed -n 's/^tip="${EPIC_V_TIP:-\([0-9a-f]\{40\}\)}"$/\1/p' "$CHECK")"
default_base="$(sed -n 's/^base="${EPIC_V_BASE:-\([0-9a-f]\{40\}\)}"$/\1/p' "$CHECK")"
if [ -n "$default_tip" ] && git -C "$REPO_ROOT" cat-file -e "$default_tip^{commit}" 2>/dev/null \
  && git -C "$REPO_ROOT" merge-base --is-ancestor "$default_base" "$default_tip" \
  && git -C "$REPO_ROOT" merge-base --is-ancestor "$default_tip" HEAD; then
  pass "the default tip is a commit of this history, after the base and not after HEAD"
else
  fail "the default tip is a commit of this history, after the base and not after HEAD (fetch the full history)" "tip [$default_tip] base [$default_base]"
fi

r="$(make_repo to-file)"; 
closure_to_file_case "the Go run: a check whose output goes to a file keeps its earlier lines and gains no NUL byte" "$CHECK" "$r" TestADR0036RecordsTheSevenDispositionsAndWhatHoldsThem_1513 EPIC_V_TIP=WORKTREE

r="$(make_repo nobase)"
out="$(BASE_OVERRIDE=0000000000000000000000000000000000000000 run_check "$r")"; rc=$?
if [ "$rc" -eq 2 ] && grep -q 'is not in this checkout' <<<"$out"; then pass "a base commit that is not in the checkout is refused, not skipped"; else fail "a missing base is refused" "exit $rc: $out"; fi

echo "epic-v-closure: $checks checks, $failures failures"
[ "$failures" -eq 0 ]
