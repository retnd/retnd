#!/usr/bin/env bash
set -uo pipefail

root="${EPIC_W_ROOT:-$(cd "$(dirname "$0")/../.." && pwd)}"
base="${EPIC_W_BASE:-31e1b86ce1b49bd0c2b5ccaeb870baa4c118b839}"
tip="${EPIC_W_TIP:-ed69d790604b895c8e0a1b341ab4ebf7f204937b}"
here="$(cd "$(dirname "$0")" && pwd)"
cd "$root" || exit 2

fails=0
bad() { fails=$((fails + 1)); printf 'epic-w-closed: FAIL %s\n' "$1" >&2; }
ok() { printf 'epic-w-closed: ok   %s\n' "$1"; }

if ! git rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
  echo "epic-w-closed: the base commit $base is not in this checkout, so nothing can be compared to it (fetch the full history)" >&2
  exit 2
fi

if [ "$tip" != "WORKTREE" ] && ! git rev-parse --verify --quiet "$tip^{commit}" >/dev/null; then
  echo "epic-w-closed: the tip commit $tip is not in this checkout, so the epic's own migrations cannot be told from a later epic's (fetch the full history)" >&2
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

if [ "$tip" = "WORKTREE" ]; then
  changed="$(git diff --name-status "$base" -- core/migrations; git ls-files --others --exclude-standard -- core/migrations | sed 's/^/??\t/')"
  upto="the work tree"
else
  changed="$(git diff --name-status "$base" "$tip" -- core/migrations)"
  upto="$tip"
fi
if [ -z "$changed" ]; then
  ok "core/migrations did not move between $base and $upto (EPIC W adds no migration)"
else
  bad "core/migrations must not move for EPIC W, which adds no migration. Moved between $base and $upto: [$(printf '%s' "$changed" | tr '\t\n' '  ')]"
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

epic=docs/EPIC-W-incremental-by-default.md
if [ ! -f "$epic" ]; then
  bad "$epic does not exist, so the exit gate cannot be read"
elif ! grep -q '^### Phase 2 exit gate' "$epic"; then
  bad "$epic has no '### Phase 2 exit gate' section to read"
else
  unticked=""
  boxno=0
  while IFS= read -r line; do
    boxno=$((boxno + 1))
    case "$line" in
      "- [ ]"*)
        case "$boxno:,${open:--}" in
          4:*",W2.4,"*|6:*",W2.6,"*) ;;
          *) unticked="$unticked
         $line" ;;
        esac ;;
    esac
  done < <(awk '/^### Phase 2 exit gate/ { on = 1; next } on && /^(#|---)/ { on = 0 } on && /^- \[[ x]\]/ { print }' "$epic")
  if [ -n "$unticked" ]; then
    bad "the Phase 2 exit gate in $epic has boxes that are not ticked. Only box 4 (W2.4) and box 6 (W2.6) may stay unticked, and only while their matrix row is PARTIAL or BY HAND and named as a known limit:$unticked"
  else
    ok "every box of the Phase 2 exit gate in $epic is ticked, or is box 4 or 6 on a PARTIAL or BY HAND row that is named as a known limit"
  fi
  if [ "${open:--}" != "-" ]; then
    limits="$(awk '/^### Known limits at the close/ { on = 1; next } on && /^(#|---)/ { on = 0 } on && /^- / { print }' "$epic")"
    unnamed=""
    noreason=""
    for id in $(printf '%s' "${open%,}" | tr ',' ' '); do
      grep -E "^- \\*{0,2}$id\\b" <<<"$limits" >/dev/null || unnamed="$unnamed $id"
      grep -E "^- \\*{0,2}$id\\*{0,2}:\\*{0,2}[[:space:]]*[^[:space:]*]" <<<"$limits" >/dev/null || noreason="$noreason $id"
    done
    if [ -n "$unnamed" ]; then
      bad "rows that close PARTIAL or BY HAND must each be named under '### Known limits at the close' in $epic, with what was not proven. Not named:$unnamed"
    elif [ -n "$noreason" ]; then
      bad "rows that close PARTIAL or BY HAND must say after the colon what was not proven. No reason given for:$noreason"
    else
      ok "every PARTIAL or BY HAND row is named as a known limit in $epic, with a reason"
    fi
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
