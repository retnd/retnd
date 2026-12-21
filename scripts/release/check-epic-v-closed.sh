#!/usr/bin/env bash
set -uo pipefail

root="${EPIC_V_ROOT:-$(cd "$(dirname "$0")/../.." && pwd)}"
base="${EPIC_V_BASE:-087f6cd1b0089b34bfdb4c3f5b2e9c4fb05b8897}"
tip="${EPIC_V_TIP:-68ed1f286b11cc17da60ec80b57e1d958c880068}"
here="$(cd "$(dirname "$0")" && pwd)"
cd "$root" || exit 2

fails=0
bad() { fails=$((fails + 1)); printf 'epic-v-closed: FAIL %s\n' "$1" >&2; }
ok() { printf 'epic-v-closed: ok   %s\n' "$1"; }

if ! git rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
  echo "epic-v-closed: the base commit $base is not in this checkout, so nothing can be compared to it (fetch the full history)" >&2
  exit 2
fi
if [ "$tip" != "WORKTREE" ] && ! git rev-parse --verify --quiet "$tip^{commit}" >/dev/null; then
  echo "epic-v-closed: the tip commit $tip is not in this checkout (fetch the full history)" >&2
  exit 2
fi

moved="$(bash "$here/contract-unchanged.sh" "$base")"
if [ -n "$moved" ]; then
  bad "the canonical container contract moved since $base (a release version bump alone is not a move):$(printf '\n         %s' $moved)"
else
  ok "the canonical container contract is an empty diff against $base, apart from the release version"
fi

changes() {
  if [ "$tip" = "WORKTREE" ]; then
    git diff --name-status "$base" -- "$1"
    git ls-files --others --exclude-standard -- "$1" | sed 's/^/A\t/'
  else
    git diff --name-status "$base" "$tip" -- "$1"
  fi
}

started_at="$(git ls-tree --name-only "$base" core/migrations/ | sed -n 's#^core/migrations/\([0-9][0-9][0-9][0-9]\)_.*#\1#p' | sort | tail -n 1)"
migrations_moved="$(changes core/migrations | tr '\t\n' '  ')"
if [ -z "$started_at" ]; then
  bad "no numbered migration under core/migrations at $base, so there is no number EPIC V started at to compare with"
elif [ -n "$migrations_moved" ]; then
  bad "core/migrations ended at $started_at when EPIC V started and EPIC V adds none, so it must not move. Moved since $base: [$migrations_moved]"
else
  ok "core/migrations still ends at $started_at, where EPIC V started, and nothing in it moved"
fi

fixtures=core/tests/compat/testdata/configs
pair_15="$fixtures/15-previous-external-keys.yaml"
pair_70="$fixtures/70-invalid-previous-external-key-two-sources.yaml"
fixture_problems=""
if [ ! -f "$pair_15" ] || [ ! -f "$pair_70" ]; then
  fixture_problems="the two EPIC V compat fixtures are not both there (want $(basename "$pair_15"), $(basename "$pair_70"))."
fi
fixture_changes="$(changes "$fixtures")"
altered="$(awk -F'\t' '$1 !~ /^A/ { n = split($NF, p, "/"); printf "%s ", p[n] }' <<<"$fixture_changes")"
if [ -n "$altered" ]; then
  fixture_problems="$fixture_problems A compat fixture that existed when EPIC V started changed or went: [$altered]."
fi
extra=""
while IFS=$'\t' read -r st path; do
  [ "$st" = "A" ] || continue
  [ -f "$path" ] || continue
  if [ "$path" = "$pair_15" ] || [ "$path" = "$pair_70" ]; then continue; fi
  if grep -qE 'previous_external_keys|keep_previous|forget_previous' "$path"; then
    extra="$extra $(basename "$path")"
  fi
done <<<"$fixture_changes"
if [ -n "$extra" ]; then
  fixture_problems="$fixture_problems A compat fixture beyond 15 and 70 carries EPIC V's field:$extra."
fi
if [ -n "$fixture_problems" ]; then
  bad "compat fixtures: $fixture_problems"
else
  ok "compat fixtures: 15 and 70 are the only ones about EPIC V's field, and none that existed at $base changed"
fi

matrix=docs/conformance/epic-v-matrix.md
if [ ! -f "$matrix" ]; then
  bad "$matrix does not exist"
else
  read -r rows blocked unread < <(awk -F'|' '
    function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
    {
      id = trim($2)
      if (id !~ /^(V-[0-9][0-9]|V[12]\.[0-9]+|VV\.[0-9]+)$/) next
      n++
      found = 0
      for (i = 3; i < NF; i++) {
        c = trim($i)
        if (c ~ /^(PASS|PARTIAL|BLOCKED|BY HAND)/) { found = 1; if (c ~ /^BLOCKED/) b = b id ","; break }
      }
      if (!found) u = u id ","
    }
    END { printf "%d %s %s\n", n + 0, (b == "" ? "-" : b), (u == "" ? "-" : u) }
  ' "$matrix")
  if [ "${rows:-0}" -eq 0 ]; then
    bad "$matrix has no EPIC V row (V-nn, V1.n, V2.n or VV.n) at all, so there is nothing to read as clean"
  else
    if [ "${unread:--}" != "-" ]; then
      bad "$matrix has rows with no outcome the check can read: $(printf '%s' "${unread%,}" | tr ',' ' '). An outcome cell starts with PASS, PARTIAL, BLOCKED or BY HAND"
    fi
    if [ "$blocked" != "-" ]; then
      bad "$matrix still has BLOCKED rows, and this epic does not close with one: $(printf '%s' "${blocked%,}" | tr ',' ' ')"
    fi
    if [ "${unread:--}" = "-" ] && [ "$blocked" = "-" ]; then
      ok "no row of $matrix is BLOCKED or unreadable ($rows rows read)"
    fi
  fi
fi

spec=docs/EPIC-V-encryption-residue.md
if [ ! -f "$spec" ]; then
  bad "$spec does not exist"
else
  for phase in 1 2; do
    boxes="$(awk -v heading="### Phase $phase exit gate" '
      $0 == heading { inside = 1; next }
      inside && /^#/ { exit }
      inside && /^[ \t]*[-*] \[[ xX]\]/ { print }
    ' "$spec")"
    unticked="$(grep -E '^[[:space:]]*[-*] \[ \]' <<<"$boxes" | sed 's/^[[:space:]]*//' | cut -c1-120 || true)"
    if [ -z "$boxes" ]; then
      bad "$spec has no checkbox line under \"### Phase $phase exit gate\", so there is no exit gate to read as finished"
    elif [ -n "$unticked" ]; then
      bad "$spec has unticked exit-gate boxes under \"### Phase $phase exit gate\", and this epic does not close with one:$(printf '\n         %s' "$unticked")"
    else
      ok "every box under \"### Phase $phase exit gate\" in $spec is ticked ($(grep -c . <<<"$boxes") lines)"
    fi
  done
fi

if [ "${EPIC_V_SKIP_GO:-0}" = "1" ]; then
  echo "epic-v-closed: skipped the ADR 0036 check (EPIC_V_SKIP_GO=1)"
else
  go_out="$(cd core && GOWORK=off go test -count=1 -run '^TestADR0036RecordsTheSevenDispositionsAndWhatHoldsThem_1513$' ./tests/encryptiongate/ -v 2>&1)"
  go_rc=$?
  printf '%s\n' "$go_out" >&2
  if [ "$go_rc" -eq 0 ] && grep -F -- '--- PASS: TestADR0036RecordsTheSevenDispositionsAndWhatHoldsThem_1513' >/dev/null <<<"$go_out"; then
    ok "ADR 0036 names all seven dispositions and what holds each rejection"
  else
    bad "the ADR 0036 check in core/tests/encryptiongate did not pass (output above)"
  fi
fi

if [ "$fails" -ne 0 ]; then
  echo "epic-v-closed: $fails failure(s). EPIC V is not closed, so this release does not go out." >&2
  exit 1
fi
echo "epic-v-closed: ok"
