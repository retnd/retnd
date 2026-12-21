#!/usr/bin/env bash
set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
CHECK="$REPO_ROOT/scripts/docs/check-engine-default-wording.sh"

echo "==> engine default wording: each claim is refused, and the records and the right words pass"

checks=0
failures=0
pass() { checks=$((checks + 1)); printf '    ok   %s\n' "$1"; }
fail() {
  checks=$((checks + 1)); failures=$((failures + 1))
  printf '    FAIL %s\n' "$1" >&2
  [ $# -gt 1 ] && printf '%s\n' "$2" | sed 's/^/         | /' >&2
}

[ -f "$CHECK" ] || { fail "scripts/docs/check-engine-default-wording.sh exists"; echo "engine-default-wording: $checks checks, $failures failures"; exit 1; }

SANDBOX="$(mktemp -d "${TMPDIR:-/tmp}/engine-default-wording.XXXXXX")"
case "$SANDBOX" in
  /*/engine-default-wording.*) ;;
  *) echo "refusing to use sandbox path [$SANDBOX]" >&2; exit 1 ;;
esac
trap 'rm -rf "$SANDBOX"' EXIT

tree() {
  local dir
  dir="$(mktemp -d "$SANDBOX/t.XXXXXX")"
  mkdir -p "$dir/docs/adr" "$dir/docs/site" && cd "$dir" || return 1
  git init -q . && git config user.name t && git config user.email t@example.invalid
  printf '# x\n\nThe incremental engine is on by default, and one line turns it off.\n' >README.md
  printf '# Changelog\n\n## [Unreleased]\n\n- nothing yet\n\n## [0.7.0]\n\n- A second backup engine: incremental snapshots, off by default.\n' >CHANGELOG.md
  printf '# 0018\n\nShip the incremental engine off by default, behind one flag.\n' >docs/adr/0018-shipping-the-incremental-engine-behind-a-gate.md
  echo "$dir"
}

refused() {
  local name=$1 file=$2 body=$3 dir out
  dir="$(tree)"
  printf '%b' "$body" >"$dir/$file"
  out="$(ENGINE_DEFAULT_ROOT="$dir" bash "$CHECK" 2>&1)"
  if [ $? -ne 0 ] && grep -F -- "$file:" <<<"$out" >/dev/null; then
    pass "$name is refused, naming $file"
  else
    fail "$name is refused, naming $file" "$out"
  fi
}

accepted() {
  local name=$1 file=$2 body=$3 dir out
  dir="$(tree)"
  [ -z "$file" ] || printf '%b' "$body" >"$dir/$file"
  out="$(ENGINE_DEFAULT_ROOT="$dir" bash "$CHECK" 2>&1)"
  if [ $? -eq 0 ]; then
    pass "$name passes"
  else
    fail "$name passes" "$out"
  fi
}

accepted "a tree that says on by default" "" ""
refused "\"off by default\" in the README" README.md '# x\n\nThe incremental engine is **off by default** and turned on deliberately.\n'
refused "\"off by default\" wrapped over two lines" docs/guide.md 'The kopia engine is off\nby default.\n'
refused "\"disabled by default\"" docs/guide.md 'Incremental snapshots are disabled by default.\n'
refused "\"defaults to off\" inside HTML" docs/site/reference.html '<p>Every <code>kopia</code> set is gated on one setting that defaults to <strong>off</strong>.</p>\n'
refused "\"is off until\"" docs/site/reference.html '<span>The incremental engine is off until you turn it on</span>\n'
refused "\"not turned on for this deployment\"" docs/guide.md 'Incremental backup is not turned on for this deployment.\n'
refused "a claim in the unreleased part of the changelog" CHANGELOG.md '# Changelog\n\n## [Unreleased]\n\n- The incremental engine stays off by default.\n\n## [0.7.0]\n\n- old\n'
refused "\"the first set has to be an artifact set\" inside HTML" docs/site/reference.html '<li>On a deployment with no config.yaml, <code>repository create</code> refuses until a config.yaml exists, so today the first set has to be an artifact set, or the file has to be written first.</li>\n'
refused "\"the first set has to be an artifact set\" wrapped over two lines" docs/guide.md 'A fresh install cannot take the default engine, so the first set has to be an\nartifact set.\n'
accepted "the first create declaring the domain it names" docs/guide.md 'The first create declares the repository domain it names, so a fresh install takes an incremental first set.\n'
accepted "ADR 0018 saying it" docs/adr/0018-shipping-the-incremental-engine-behind-a-gate.md '# 0018\n\nThe incremental engine ships off by default.\n'
accepted "a released changelog entry saying it" CHANGELOG.md '# Changelog\n\n## [Unreleased]\n\n- on now\n\n## [0.7.0]\n\n- incremental snapshots, off by default\n'
accepted "an epic specification quoting it" docs/EPIC-W-incremental-by-default.md 'Every document says the incremental engine is "off by default".\n'
accepted "\"off by default\" about something that is not the engine" docs/guide.md 'The metrics route is off by default.\n'

out="$(ENGINE_DEFAULT_ROOT="$REPO_ROOT" bash "$CHECK" 2>&1)"
if [ $? -eq 0 ]; then
  pass "the real tree: no document says the engine is off by default"
else
  fail "the real tree: no document says the engine is off by default" "$out"
fi

echo "engine-default-wording: $checks checks, $failures failures"
[ "$failures" -eq 0 ]
