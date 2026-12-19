#!/usr/bin/env bash
set -uo pipefail

root="${EPIC_W_ROOT:-$(cd "$(dirname "$0")/../.." && pwd)}"
base="${EPIC_W_BASE:-31e1b86ce1b49bd0c2b5ccaeb870baa4c118b839}"
here="$(cd "$(dirname "$0")" && pwd)"
cd "$root" || exit 2

fails=0
bad() { fails=$((fails + 1)); printf 'epic-w-closed: FAIL %s\n' "$1" >&2; }
ok() { printf 'epic-w-closed: ok   %s\n' "$1"; }

if ! git rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
  echo "epic-w-closed: the base commit $base is not in this checkout, so nothing can be compared to it (fetch the full history)" >&2
  exit 2
fi

moved="$(bash "$here/contract-unchanged.sh" "$base")"
if [ -n "$moved" ]; then
  bad "the canonical deployment moved since $base beyond the RETND_INCREMENTAL_ENGINE passthrough and a release version:$(printf '\n         %s' $moved)"
else
  ok "the canonical deployment is an empty diff against $base, apart from the release version and the RETND_INCREMENTAL_ENGINE passthrough"
fi

if grep -E '^[[:space:]]*RETND_INCREMENTAL_ENGINE:[[:space:]]*\$\{RETND_INCREMENTAL_ENGINE:-\}[[:space:]]*$' container/compose.yaml >/dev/null 2>&1; then
  ok "container/compose.yaml passes RETND_INCREMENTAL_ENGINE through to the engine by name"
else
  bad "container/compose.yaml does not pass RETND_INCREMENTAL_ENGINE through to the engine, so the kill switch does not reach it on compose"
fi

changed="$(git diff --name-status "$base" -- core/migrations; git ls-files --others --exclude-standard -- core/migrations | sed 's/^/??\t/')"
if [ -z "$changed" ]; then
  ok "core/migrations did not move since $base (EPIC W adds no migration)"
else
  bad "core/migrations must not move for EPIC W, which adds no migration. Moved since $base: [$(printf '%s' "$changed" | tr '\t\n' '  ')]"
fi

matrix=docs/conformance/epic-w-matrix.md
if [ ! -f "$matrix" ]; then
  bad "$matrix does not exist"
else
  read -r rows blocked open unread < <(awk -F'|' '
    function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
    {
      id = trim($2)
      if (id !~ /^(W1\.[0-9]+|W2\.[0-9]+|WV\.[0-9]+)$/) next
      n++
      c = $(NF - 2)
      gsub(/[*_`]/, "", c)
      c = trim(c)
      if (NF < 8 || c !~ /^(PASS|PARTIAL|BLOCKED|BY HAND)/) u = u id ","
      else if (c ~ /^BLOCKED/) b = b id ","
      else if (c !~ /^PASS/) p = p id ","
    }
    END { printf "%d %s %s %s\n", n + 0, (b == "" ? "-" : b), (p == "" ? "-" : p), (u == "" ? "-" : u) }
  ' "$matrix")
  if [ "${rows:-0}" -eq 0 ]; then
    bad "$matrix has no EPIC W row (W1.n, W2.n or WV.n) at all, so there is nothing to read as clean"
  elif [ "${unread:--}" != "-" ]; then
    bad "$matrix has rows with no status the check can read: $(printf '%s' "${unread%,}" | tr ',' ' '). The Status cell is the one before Waits on, and it starts with PASS, PARTIAL, BLOCKED or BY HAND"
    [ "$blocked" = "-" ] || bad "$matrix still has BLOCKED rows, and this epic does not close with one: $(printf '%s' "${blocked%,}" | tr ',' ' ')"
  elif [ "$blocked" != "-" ]; then
    bad "$matrix still has BLOCKED rows, and this epic does not close with one: $(printf '%s' "${blocked%,}" | tr ',' ' ')"
  else
    ok "no row of $matrix is BLOCKED ($rows rows read)"
  fi
  if [ "${open:--}" != "-" ]; then
    echo "epic-w-closed: note these rows close PARTIAL or BY HAND, each saying in its own status cell what was not proven: $(printf '%s' "${open%,}" | tr ',' ' ')"
  fi
fi

if [ -f scripts/docs/check-engine-default-wording.sh ]; then
  if bash scripts/docs/check-engine-default-wording.sh >/dev/null 2>"${TMPDIR:-/tmp}/epic-w-wording.$$"; then
    ok "no document says the incremental engine is off by default outside ADR 0018 and the records that quote it"
  else
    bad "a document still says the incremental engine is off by default: $(cat "${TMPDIR:-/tmp}/epic-w-wording.$$")"
  fi
  rm -f "${TMPDIR:-/tmp}/epic-w-wording.$$"
else
  bad "scripts/docs/check-engine-default-wording.sh does not exist, so nothing holds the documents to the default"
fi

if [ "$fails" -ne 0 ]; then
  echo "epic-w-closed: $fails failure(s). EPIC W is not closed." >&2
  exit 1
fi
echo "epic-w-closed: ok"
