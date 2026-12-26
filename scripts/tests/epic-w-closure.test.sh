#!/usr/bin/env bash
set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
CHECK="$REPO_ROOT/scripts/release/check-epic-w-closed.sh"

echo "==> EPIC W closing check: each guard fires on its violation and stays quiet on the control"

checks=0
failures=0
pass() { checks=$((checks + 1)); printf '    ok   %s\n' "$1"; }
fail() {
  checks=$((checks + 1)); failures=$((failures + 1))
  printf '    FAIL %s\n' "$1" >&2
  [ $# -gt 1 ] && printf '%s\n' "$2" | sed 's/^/         | /' >&2
}

[ -f "$CHECK" ] || { fail "scripts/release/check-epic-w-closed.sh exists"; echo "epic-w-closure: $checks checks, $failures failures"; exit 1; }

SANDBOX="$(mktemp -d "${TMPDIR:-/tmp}/epic-w-closure.XXXXXX")"
case "$SANDBOX" in
  /*/epic-w-closure.*) ;;
  *) echo "refusing to use sandbox path [$SANDBOX]" >&2; exit 1 ;;
esac
trap 'rm -rf "$SANDBOX"' EXIT

matrix() {
  printf '%s\n' \
    '| ID | Claim | Executable proof | Falsification | Status | Waits on |' \
    '|---|---|---|---|---|---|' \
    "| W1.1 | a claim | \`pkg:TestReal\` | a plant, run 2026-12-18 | $1 | |" \
    '' \
    '| ID | Claim | Executable proof | Falsification | Status | Waits on |' \
    '|---|---|---|---|---|---|' \
    "| W2.1 | a claim | \`pkg:TestReal\` | a plant, run 2026-12-18 | $2 | |" \
    '' \
    '| ID | Guard | Executable proof | Falsification | Status | Waits on |' \
    '|---|---|---|---|---|---|' \
    "| WV.1 | a guard | \`pkg:TestReal\` | a plant, run 2026-12-18 | $3 | |"
}

matrix246() {
  printf '%s\n' \
    '| ID | Claim | Executable proof | Falsification | Status | Waits on |' \
    '|---|---|---|---|---|---|' \
    "| W1.1 | a claim | \`pkg:TestReal\` | a plant | PASS | |" \
    '' \
    '| ID | Claim | Executable proof | Falsification | Status | Waits on |' \
    '|---|---|---|---|---|---|' \
    "| W2.1 | a claim | \`pkg:TestReal\` | a plant | $1 | |" \
    "| W2.3 | a claim | \`pkg:TestReal\` | a plant | PASS | |" \
    "| W2.4 | a claim | \`pkg:TestReal\` | a plant | $2 | |" \
    "| W2.6 | a claim | \`pkg:TestReal\` | a plant | $3 | |" \
    '' \
    '| ID | Guard | Executable proof | Falsification | Status | Waits on |' \
    '|---|---|---|---|---|---|' \
    "| WV.1 | a guard | \`pkg:TestReal\` | a plant | PASS | |"
}

epic_doc6() {
  mkdir -p docs
  {
    printf '%s\n' '### Phase 2 exit gate' ''
    for n in 1 2 3 4 5 6; do
      mark=x
      for u in $1; do [ "$u" = "$n" ] && mark=" "; done
      printf -- '- [%s] box %s\n' "$mark" "$n"
    done
    printf '%s\n' '' '### Known limits at the close' ''
    [ -z "$2" ] || printf '%s\n' "$2"
    printf '%s\n' '' '---'
  } >docs/EPIC-W-incremental-by-default.md
}

epic_doc() {
  mkdir -p docs
  {
    printf '%s\n' '### Phase 2 exit gate' '' "- [$1] a box" "- [x] another box" '' '### Known limits at the close' ''
    for id in $2; do printf -- '- %s: what was not proven\n' "$id"; done
    printf '%s\n' '' '---' '' '- [ ] a box in a later section'
  } >docs/EPIC-W-incremental-by-default.md
}

wording() {
  mkdir -p scripts/docs
  printf '#!/usr/bin/env bash\n%s\n' "$1" >scripts/docs/check-engine-default-wording.sh
}

make_repo() {
  local dir="$SANDBOX/$1"
  mkdir -p "$dir" && cd "$dir" || return 1
  git init -q . && git config user.name t && git config user.email t@example.invalid
  mkdir -p container apps/a/compose apps/unraid/template apps/truenas/catalog \
    distribution/packaging apps/common/platform/capabilities core/migrations apps/a/docs docs/conformance
  printf 'services:\n  retnd:\n    environment:\n      LOG_LEVEL: info\n' >container/compose.yaml
  echo "a: 1" >apps/a/compose/compose.yaml
  echo "<x/>" >apps/unraid/template/retnd.xml
  echo "name: x" >apps/truenas/catalog/app.yaml
  for f in canonical compliance conformance submission; do echo "{}" >"distribution/packaging/$f.json"; done
  echo "package capabilities" >apps/common/platform/capabilities/capabilities.go
  echo "-- 23" >core/migrations/0023_retired_artifacts.sql
  echo "readme" >apps/a/docs/README.md
  git add -A && git commit -q -m base
  git rev-parse HEAD >"$SANDBOX/$1.base"
  printf 'services:\n  retnd:\n    environment:\n      LOG_LEVEL: info\n      RETND_INCREMENTAL_ENGINE: ${RETND_INCREMENTAL_ENGINE:-}\n' >container/compose.yaml
  matrix PASS PASS PASS >docs/conformance/epic-w-matrix.md
  wording 'exit 0'
  epic_doc x ""
  git add -A && git commit -q -m epic
  cd "$SANDBOX" || return 1
  printf '%s' "$dir"
}

run_check() { (cd "$1" && EPIC_W_ROOT="$1" EPIC_W_BASE="${BASE_OVERRIDE:-$(cat "$SANDBOX/$(basename "$1").base")}" EPIC_W_TIP="${TIP_OVERRIDE:-WORKTREE}" bash "$CHECK" 2>&1); }

expect_pass() {
  local out rc
  out="$(run_check "$2")"; rc=$?
  if [ "$rc" -eq 0 ] && grep 'epic-w-closed: ok$' <<<"$out" >/dev/null; then pass "$1"; else fail "$1" "$out"; fi
}
expect_fail() {
  local out rc
  out="$(run_check "$2")"; rc=$?
  if [ "$rc" -ne 0 ] && grep -F -- "$3" <<<"$out" >/dev/null; then pass "$1"; else fail "$1" "exit $rc, wanted: $3
$out"; fi
}
commit() { (cd "$1" && git add -A && git commit -qm x); }

r="$(make_repo control)"
expect_pass "control: the passthrough, no migration, no BLOCKED row and the wording check green pass" "$r"

r="$(make_repo partial)"
matrix PASS "PARTIAL (the real bucket is not run from here)" "BY HAND" >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && epic_doc x "W2.1 WV.1"); commit "$r"
expect_pass "control: PARTIAL and BY HAND rows do not stop a close" "$r"
out="$(run_check "$r")"
if grep -F 'close PARTIAL or BY HAND' <<<"$out" | grep -F 'W2.1 WV.1' >/dev/null; then pass "control: the PARTIAL and BY HAND rows are named in the output"; else fail "the PARTIAL and BY HAND rows are named" "$out"; fi

r="$(make_repo outside)"
echo "more" >>"$r/apps/a/docs/README.md"; commit "$r"
expect_pass "control: a change beside the guarded places does not fire the guard" "$r"

msg='the canonical deployment moved'
r="$(make_repo g1-port)"; echo "      PORT: 9100" >>"$r/container/compose.yaml"; commit "$r"
expect_fail "the canonical deployment: a second environment line in container/compose.yaml is refused" "$r" "$msg"
r="$(make_repo g1-app)"; echo "b: 1" >>"$r/apps/a/compose/compose.yaml"; commit "$r"
expect_fail "the canonical deployment: an edit under apps/*/compose is refused, and named" "$r" "apps/a/compose/compose.yaml"
r="$(make_repo g1-packaging)"; echo '{"x":1}' >"$r/distribution/packaging/conformance.json"; commit "$r"
expect_fail "the canonical deployment: an edit to a packaging record is refused, and named" "$r" "distribution/packaging/conformance.json"

r="$(make_repo g2-no-passthrough)"; printf 'services:\n  retnd:\n    environment:\n      LOG_LEVEL: info\n' >"$r/container/compose.yaml"; commit "$r"
expect_fail "the passthrough: a compose file that lost the RETND_INCREMENTAL_ENGINE line is refused" "$r" "does not pass RETND_INCREMENTAL_ENGINE through"

msg='core/migrations must not move'
r="$(make_repo g3-added)"; echo "-- 24" >"$r/core/migrations/0024_maintenance.sql"; commit "$r"
expect_fail "migrations: a new migration is refused, and named" "$r" "0024_maintenance.sql"
r="$(make_repo g3-untracked)"; echo "-- 24" >"$r/core/migrations/0024_maintenance.sql"
expect_fail "migrations: a new, untracked migration is refused" "$r" "$msg"
r="$(make_repo g3-edit)"; echo "-- changed" >>"$r/core/migrations/0023_retired_artifacts.sql"; commit "$r"
expect_fail "migrations: an edit to an earlier migration is refused, and named" "$r" "0023_retired_artifacts.sql"

r="$(make_repo g3-later-epic)"; echo "-- 24" >"$r/core/migrations/0024_maintenance.sql"; commit "$r"
sha="$(cd "$r" && git rev-parse HEAD~1)"
out="$(TIP_OVERRIDE="$sha" run_check "$r")"; rc=$?
if [ "$rc" -eq 0 ] && grep 'epic-w-closed: ok$' <<<"$out" >/dev/null; then pass "migrations: a later epic's migration after EPIC_W_TIP is not this epic's"; else fail "a later epic's migration after EPIC_W_TIP" "exit $rc: $out"; fi
r="$(make_repo g3-before-tip)"; echo "-- 24" >"$r/core/migrations/0024_maintenance.sql"; commit "$r"
sha="$(cd "$r" && git rev-parse HEAD)"
out="$(TIP_OVERRIDE="$sha" run_check "$r")"; rc=$?
if [ "$rc" -ne 0 ] && grep -F 'core/migrations must not move' <<<"$out" >/dev/null && grep -F '0024_maintenance.sql' <<<"$out" >/dev/null; then pass "migrations: a migration at or before EPIC_W_TIP is refused, and named"; else fail "a migration at or before EPIC_W_TIP" "exit $rc: $out"; fi
r="$(make_repo g3-edit-after-tip)"; echo "-- changed" >>"$r/core/migrations/0023_retired_artifacts.sql"; commit "$r"
sha="$(cd "$r" && git rev-parse HEAD~1)"
out="$(TIP_OVERRIDE="$sha" run_check "$r")"; rc=$?
if [ "$rc" -eq 0 ] && grep 'epic-w-closed: ok$' <<<"$out" >/dev/null; then pass "migrations: the range ends at EPIC_W_TIP, so an edit after it is read as the next epic's"; else fail "an edit after EPIC_W_TIP" "exit $rc: $out"; fi
r="$(make_repo g3-missing-tip)"
out="$(TIP_OVERRIDE=1111111111111111111111111111111111111111 run_check "$r")"; rc=$?
if [ "$rc" -eq 2 ] && grep 'the tip commit 1111111111111111111111111111111111111111 is not in this checkout' <<<"$out" >/dev/null; then pass "a tip commit that is not in the checkout is refused, not skipped"; else fail "a missing tip is refused" "exit $rc: $out"; fi

r="$(make_repo g4-phase1)"; matrix "BLOCKED (#1707)" PASS PASS >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the matrix: a BLOCKED phase 1 row is refused, and named" "$r" "BLOCKED rows, and this epic does not close with one: W1.1"
r="$(make_repo g4-phase2)"; matrix PASS "BLOCKED (#1707)" PASS >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the matrix: a BLOCKED phase 2 row is refused, and named" "$r" "W2.1"
r="$(make_repo g4-ledger)"; matrix PASS PASS "BLOCKED (#1707)" >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the matrix: a BLOCKED ledger row is refused, and named" "$r" "WV.1"
r="$(make_repo g4-bold)"; matrix PASS "**BLOCKED** (#1707)" PASS >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the matrix: a BLOCKED row written in bold is still refused, and named" "$r" "W2.1"
r="$(make_repo g4-unknown)"; matrix PASS "TODO (#1707)" PASS >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the matrix: a status the check cannot read is refused rather than read as clean, and named" "$r" "no status the check can read: W2.1"
r="$(make_repo g4-no-status)"; matrix PASS PASS "" >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the matrix: an empty status cell is refused rather than read as clean, and named" "$r" "no status the check can read: WV.1"
r="$(make_repo g4-falsification-says-pass)"; printf '%s\n' '| ID | Claim | Executable proof | Falsification | Status | Waits on |' '|---|---|---|---|---|---|' '| W1.1 | a claim | `pkg:TestReal` | PASS once the plant goes red | BLOCKED (#1707) | |' >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the matrix: a falsification cell that starts with PASS does not hide the BLOCKED status beside it" "$r" "W1.1"
r="$(make_repo g4-absent)"; rm "$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the matrix: a missing matrix file is refused" "$r" "docs/conformance/epic-w-matrix.md does not exist"
r="$(make_repo g4-empty)"; printf '| ID | Claim |\n|---|---|\n' >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the matrix: a matrix with no row at all is refused rather than read as clean" "$r" "no EPIC W row"

r="$(make_repo g6-unticked)"; (cd "$r" && epic_doc " " ""); commit "$r"
expect_fail "the exit gate: an unticked Phase 2 box is refused, and quoted" "$r" "- [ ] a box"
r="$(make_repo g6-later-section)"
if (cd "$r" && grep -c 'a box in a later section' docs/EPIC-W-incremental-by-default.md >/dev/null); then expect_pass "the exit gate: an unticked box in a later section is not read as Phase 2's" "$r"; else fail "the later-section fixture"; fi
r="$(make_repo g6-no-section)"; echo "# nothing" >"$r/docs/EPIC-W-incremental-by-default.md"; commit "$r"
expect_fail "the exit gate: a document with no Phase 2 exit gate section is refused" "$r" "no '### Phase 2 exit gate' section"
r="$(make_repo g6-no-doc)"; rm "$r/docs/EPIC-W-incremental-by-default.md"; commit "$r"
expect_fail "the exit gate: a missing epic document is refused" "$r" "EPIC-W-incremental-by-default.md does not exist"
r="$(make_repo g6-partial-named)"; matrix PASS PARTIAL PASS >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && epic_doc " " "W2.1"); commit "$r"
expect_fail "the exit gate: box 1 may not stay unticked even on a PARTIAL row that is named, only boxes 4 and 6" "$r" "Only box 4 (W2.4) and box 6 (W2.6) may stay unticked"
r="$(make_repo g6-w24-w26)"; matrix246 PASS PARTIAL PARTIAL >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && epic_doc6 "4 6" "- W2.4: no real bucket was run
- **W2.6**: the arm64 run is made by hand"); commit "$r"
expect_pass "the exit gate: boxes 4 and 6 may stay unticked on PARTIAL rows named with a reason" "$r"
r="$(make_repo g6-w24-pass)"; matrix246 PASS PASS PASS >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && epic_doc6 "4" ""); commit "$r"
expect_fail "the exit gate: box 4 unticked on a PASS row is refused" "$r" "- [ ] box 4"
r="$(make_repo g6-w23-partial)"; matrix246 PARTIAL PASS PASS >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && epic_doc6 "3" "- W2.3: something"); commit "$r"
expect_fail "the exit gate: box 3 unticked is refused, whatever its row says" "$r" "- [ ] box 3"
r="$(make_repo g6-no-reason)"; matrix246 PASS PARTIAL PARTIAL >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && epic_doc6 "4 6" "- W2.4:
- W2.6: the arm64 run is made by hand"); commit "$r"
expect_fail "the known limits: a row named with nothing after the colon is refused, and named" "$r" "No reason given for: W2.4"
r="$(make_repo g6-no-colon)"; matrix246 PASS PARTIAL PARTIAL >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && epic_doc6 "4 6" "- W2.4 was not run
- W2.6: by hand"); commit "$r"
expect_fail "the known limits: a row named with no colon at all is refused, and named" "$r" "No reason given for: W2.4"
r="$(make_repo g6-partial-unnamed)"; matrix PASS PARTIAL PASS >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && epic_doc " " ""); commit "$r"
expect_fail "the exit gate: an unticked box on a PARTIAL row nobody named as a known limit is refused, and named" "$r" "Not named: W2.1"
r="$(make_repo g6-pass-unticked)"; matrix PASS PASS PASS >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && epic_doc " " ""); commit "$r"
expect_fail "the exit gate: an unticked box on a PASS row is refused, and quoted" "$r" "- [ ] a box"
r="$(make_repo g7-unnamed)"; matrix PASS PARTIAL PASS >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the known limits: a PARTIAL row nobody named is refused, and named" "$r" "Not named: W2.1"
r="$(make_repo g7-named-elsewhere)"; matrix PASS PARTIAL PASS >"$r/docs/conformance/epic-w-matrix.md"; (cd "$r" && printf '\n- W2.1 is mentioned outside the section\n' >>docs/EPIC-W-incremental-by-default.md); commit "$r"
expect_fail "the known limits: a row named outside the section does not count" "$r" "Not named: W2.1"
r="$(make_repo g7-by-hand)"; matrix PASS PASS "BY HAND" >"$r/docs/conformance/epic-w-matrix.md"; commit "$r"
expect_fail "the known limits: a BY HAND row nobody named is refused, and named" "$r" "Not named: WV.1"

r="$(make_repo g5-wording)"; (cd "$r" && wording 'echo "README.md:3: it is off by default" >&2; exit 1'); commit "$r"
expect_fail "the wording: a document that still says off by default is refused, and quoted" "$r" "README.md:3: it is off by default"
r="$(make_repo g5-absent)"; rm "$r/scripts/docs/check-engine-default-wording.sh"; commit "$r"
expect_fail "the wording: a tree with no wording check is refused" "$r" "does not exist, so nothing holds the documents"

r="$(make_repo default-tip)"
out="$(cd "$r" && env -u EPIC_W_TIP EPIC_W_ROOT="$r" EPIC_W_BASE="$(cat "$SANDBOX/default-tip.base")" bash "$CHECK" 2>&1)"; rc=$?
if [ "$rc" -eq 2 ] && grep 'the tip commit [0-9a-f]\{40\} is not in this checkout' <<<"$out" >/dev/null; then pass "the tip defaults to a commit that ended EPIC W's implementation, not to the work tree"; else fail "the default tip is a commit" "exit $rc: $out"; fi

default_tip="$(sed -n 's/^tip="${EPIC_W_TIP:-\([0-9a-f]\{40\}\)}"$/\1/p' "$CHECK")"
default_base="$(sed -n 's/^base="${EPIC_W_BASE:-\([0-9a-f]\{40\}\)}"$/\1/p' "$CHECK")"
if [ -n "$default_tip" ] && git -C "$REPO_ROOT" cat-file -e "$default_tip^{commit}" 2>/dev/null \
  && git -C "$REPO_ROOT" merge-base --is-ancestor "$default_base" "$default_tip" \
  && git -C "$REPO_ROOT" merge-base --is-ancestor "$default_tip" HEAD; then
  pass "the default tip is a commit of this history, after the base and not after HEAD"
else
  fail "the default tip is a commit of this history, after the base and not after HEAD (fetch the full history)" "tip [$default_tip] base [$default_base]"
fi
if [ -n "$default_tip" ] && [ -z "$(git -C "$REPO_ROOT" diff --name-status "$default_base" "$default_tip" -- core/migrations)" ]; then
  pass "core/migrations is the same at the default tip as at the base"
else
  fail "core/migrations is the same at the default tip as at the base" "tip [$default_tip] base [$default_base]"
fi

r="$(make_repo nobase)"
out="$(BASE_OVERRIDE=0000000000000000000000000000000000000000 run_check "$r")"; rc=$?
if [ "$rc" -eq 2 ] && grep 'is not in this checkout' <<<"$out" >/dev/null; then pass "a base commit that is not in the checkout is refused, not skipped"; else fail "a missing base is refused" "exit $rc: $out"; fi

echo "epic-w-closure: $checks checks, $failures failures"
[ "$failures" -eq 0 ]
