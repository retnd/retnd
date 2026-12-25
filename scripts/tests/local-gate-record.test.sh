#!/usr/bin/env bash
# The local-gate recorder's refusals, and the record it writes (#1260).
#
# scripts/release/record-local-gate.sh is the one step in release prep
# that turns "the full gate was green" into something a later job can
# check: it runs scripts/ci-local.sh in a fresh detached worktree at HEAD
# and writes provenance/local-gate.json and provenance/local-gate.log.
# require-release-gate in .github/workflows/release.yml then reads that
# record off the commit it is about to publish and refuses without it.
# With ci.yml gone there is no other gate in front of a signed image on a
# public registry, so a recorder that could be talked into writing a
# record for a run that was not full, or not on this tree, would be the
# whole chain's weakest link.
#
# So every refusal is driven here, against the real script, in throwaway
# git repositories, one per case, asserting the exit code AND the distinct
# message. All of the refusals exit 2, so an exit-code-only assertion
# cannot tell "the tree is dirty" from "the hook is not installed", and
# those are fixed by different people doing different things.
#
# The gate itself is a stub committed into each throwaway repository,
# because the recorder runs the gate of the tree it records (from inside
# the worktree it creates), not the gate of the repository this test lives
# in. The stub prints the same last line the real gate prints, and it
# prints the CI variable it sees, which is how the "the recorder sets CI=1
# itself" half of #1260's item 7 is measured rather than assumed.
#
# Eleven behaviours (plus the signing cases of #1373: the record is signed and
# the signature verifies, a missing key, an impostor's key and a key-less
# allowed_signers are refused):
#
#    1. a clean checkout with a green gate writes a record whose gate_tree
#       is what scripts/release/gate-tree.sh says, with an empty ledger, a
#       log, the log's hash, and the tool versions;
#    2. the worktree it ran in is gone afterwards, and the checkout it
#       was run from is untouched;
#    3. a dirty working tree is refused, because ci-local.sh tests the
#       working tree rather than the index, so a run in a dirty tree
#       describes no commit at all;
#    4. CI_LOCAL_FAST and every CI_LOCAL_SKIP_* variable are refused, even
#       set to 0, because the record claims a FULL run and the only
#       honest way to make that claim is with none of them in the
#       environment;
#    5. a clone without the pre-commit hook installed is refused and told
#       how to install it;
#    6. a gate that ends INCOMPLETE writes nothing and exits 3;
#    7. a gate that FAILS writes nothing and exits 1;
#    8. gate-tree.sh leaves out exactly the record and its log, so
#       committing them does not move the hash, and a product change does;
#    9. the record the recorder writes is accepted by the require-release-gate
#       script pulled out of release.yml, which is the end-to-end proof
#       that the writer and the reader agree;
#   10. the gate is run with CI=1 in its environment;
#   11. the record is written only after the gate, from the gate's own
#       verdict line, so a gate that printed ok and then died still
#       writes nothing.
#
# The recorder's front door (#1672 P0.1 to P0.4) is driven here too: the
# preflight and its refusals (each with a stand-in for ssh-add, node, gh or
# docker on PATH), the recorder lock (a second recorder exits 2 and leaves the
# first one's worktree alone; a lock left by a kill -9 is reclaimed), --status
# (read-only, every reason a shard is not reusable, and what changed since the
# tree that has signed shards), and the JS install in a sharded run's worktree.
#
# Run directly (`bash scripts/tests/local-gate-record.test.sh`) or let the
# gate run it: scripts/ci-local.sh invokes it in a non-FAST run.
set -uo pipefail

SCRIPTS_DIR="$(cd "$(dirname "$0")/.." && pwd)"
REPO_ROOT="$(cd "$SCRIPTS_DIR/.." && pwd)"
RECORDER="$SCRIPTS_DIR/release/record-local-gate.sh"
GATE_TREE="$SCRIPTS_DIR/release/gate-tree.sh"

echo "==> local-gate recorder: only a full green run on a clean tree becomes a record"

checks=0
failures=0
pass() { checks=$((checks + 1)); printf '    ok   %s\n' "$1"; }
fail() {
  checks=$((checks + 1))
  failures=$((failures + 1))
  printf '    FAIL %s\n' "$1" >&2
  if [ $# -gt 1 ] && [ -n "$2" ]; then
    printf '%s\n' "$2" | sed 's/^/         | /' >&2
  fi
}

# Inside the checkout and gitignored, like every other sandbox here:
# nothing in this repository should need a recursive delete outside the
# working tree to clean up after itself.
SANDBOX="$REPO_ROOT/.local-gate-record-test"
case "$SANDBOX" in
  /*/.local-gate-record-test) ;;
  *) echo "refusing to use sandbox path [$SANDBOX]" >&2; exit 1 ;;
esac
rm -rf "$SANDBOX"
mkdir -p "$SANDBOX"
trap 'rm -rf "$SANDBOX"' EXIT

# Throwaway ed25519 keys (#1373): the owner's stand-in and an impostor's.
ssh-keygen -q -t ed25519 -N '' -C test -f "$SANDBOX/owner" >/dev/null
ssh-keygen -q -t ed25519 -N '' -C test -f "$SANDBOX/impostor" >/dev/null
export RETND_GATE_KEY="$SANDBOX/owner"

# Stand-ins for the tools the preflight asks (#1672 P0.1), first on PATH for
# every recorder run below. Each answers the way a ready Mac does unless a case
# sets its STUB_* variable: the agent holds the owner's key, Node is the pinned
# major, gh is logged in, docker answers and builds. npm leaves a marker in the
# directory it ran in, so a case can tell whether a workspace was installed.
STUB_BIN="$SANDBOX/bin"
mkdir -p "$STUB_BIN"
cat >"$STUB_BIN/ssh-add" <<'STUB'
#!/usr/bin/env bash
agent="${STUB_AGENT:-owner}"
if [ "$agent" = none ]; then echo "The agent has no identities." >&2; exit 1; fi
cat "$STUB_SANDBOX/$agent.pub"
STUB
cat >"$STUB_BIN/node" <<'STUB'
#!/usr/bin/env bash
echo "${STUB_NODE_VERSION:-v22.11.0}"
STUB
cat >"$STUB_BIN/gh" <<'STUB'
#!/usr/bin/env bash
echo "gh $*" >>"$STUB_SANDBOX/gh-calls"
if [ "${1:-}" = pr ] && [ "${2:-}" = create ]; then
  [ "${STUB_GH_CREATE:-ok}" = ok ] || { echo "GraphQL: Resource not accessible" >&2; exit 1; }
  prev=""
  for a in "$@"; do
    [ "$prev" = --body-file ] && cp "$a" "$STUB_SANDBOX/gh-body"
    prev="$a"
  done
  echo "https://github.com/retnd/retnd/pull/9999"
  exit 0
fi
[ "${STUB_GH:-ok}" = ok ] && exit 0
echo "You are not logged into any GitHub hosts. To log in, run: gh auth login" >&2
exit 1
STUB
cat >"$STUB_BIN/docker" <<'STUB'
#!/usr/bin/env bash
case "${STUB_DOCKER:-ok}" in
  down) echo "Cannot connect to the Docker daemon at unix:///var/run/docker.sock" >&2; exit 1 ;;
  hang) exec sleep 30 ;;
esac
case "${1:-}" in
  info) echo x86_64 ;;
  build)
    if [ "${STUB_DOCKER:-ok}" = build-broken ]; then echo "ERROR: failed to solve: layer does not exist" >&2; exit 1; fi
    echo sha256:0000 ;;
esac
exit 0
STUB
cat >"$STUB_BIN/npm" <<'STUB'
#!/usr/bin/env bash
echo "npm $* in $PWD" >>"$STUB_SANDBOX/npm-calls"
mkdir -p node_modules && : >node_modules/.stub-installed
STUB
cat >"$STUB_BIN/ssh" <<'STUB'
#!/usr/bin/env bash
while [ "${1:-}" = -o ]; do shift 2; done
echo "$1" >>"$STUB_SANDBOX/ssh-probes"
shift
exec bash -c "$*"
STUB
chmod +x "$STUB_BIN"/*

for f in "$RECORDER" "$GATE_TREE"; do
  if [ ! -f "$f" ]; then
    fail "$f exists" "every case below drives it, and a missing script fails them all for one reason"
  else
    pass "$(basename "$f") is where this expects it"
  fi
done

# --- fixtures ------------------------------------------------------------

# The git this test shells out to, with the hook-time variables scrubbed so
# a run of this suite from inside the pre-commit hook (which is how the
# gate runs it) does not have its throwaway repositories resolved against
# the real index.
git_in() { # <repo> <args...>
  local repo="$1"; shift
  env -u GIT_INDEX_FILE -u GIT_DIR -u GIT_WORK_TREE -u GIT_OBJECT_DIRECTORY \
      -u GIT_COMMON_DIR -u GIT_PREFIX git -C "$repo" "$@"
}

# The stub gate every throwaway repository commits. It takes its verdict
# from a file the case writes BEFORE the recorder runs, so the same
# committed stub can play all three outcomes without the tree changing
# between cases (the tree is what the record is about, so it must not).
# The verdict file lives outside the worktree the recorder makes, which
# is the point: a stub that read it from the tree would need a different
# commit per outcome.
STUB_GATE='#!/usr/bin/env sh
echo "==> stub gate: CI-ENV=[${CI:-unset}] FAST=[${CI_LOCAL_FAST:-unset}]"
echo "==> stub gate: running in $(pwd)"
# What the real gate prints at its start (#1260): the toolchain it used,
# which is what the record carries rather than whatever the recorder'"'"'s own
# shell happens to find.
echo "==> toolchain: go go1.27.0 darwin/arm64"
echo "==> toolchain: golangci-lint 2.15.0 built with go1.27.0"
echo "==> toolchain: node v26.12.0"
echo "==> toolchain: docker 29.0.0"
# What the real e2e gate leaves behind for the record (#1260): the browser
# lane result, in the worktree the gate ran in.
mkdir -p .e2e-gate
printf '"'"'{"pin": "9699ec5118a0d7748e988346192be37c7bbb5ec7", "passed": 213, "failed": 33, "skipped": 95, "listed_failures": 33, "judged": "ok"}\n'"'"' >.e2e-gate/web-ui-lane.json
verdict="$(cat "$LOCAL_GATE_STUB_VERDICT" 2>/dev/null || echo ok)"
case "$verdict" in
  ok)
    echo "==> ci-local: ok"
    exit 0
    ;;
  incomplete)
    echo "==> ci-local: INCOMPLETE. This run is not merge evidence. These checks did not run:"
    echo "        - the browser e2e suite (CI_LOCAL_SKIP_E2E=1)"
    exit 3
    ;;
  ok-then-die)
    echo "==> ci-local: ok"
    exit 1
    ;;
  hold)
    # Holds the run until the case says go, so a second recorder can be
    # started while this one is mid-gate (#1672 P0.2).
    echo $$ >"$LOCAL_GATE_STUB_VERDICT.held"
    i=0
    while [ ! -e "$LOCAL_GATE_STUB_VERDICT.release" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i + 1)); done
    echo "==> ci-local: ok"
    exit 0
    ;;
  ok-with-paths)
    echo "==> building in $HOME/workspace/retnd-lanes/x-wt and /Users/somebody/workspace/retnd"
    echo "==> ci-local: ok"
    exit 0
    ;;
  ok-with-secret)
    echo "Authorization: Bearer ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijkl"
    echo "==> ci-local: ok"
    exit 0
    ;;
  *)
    echo "==> ci-local: FAILED (core/ go build)" >&2
    exit 1
    ;;
esac
'

# new_repo <name> -> path. A throwaway repository with the stub gate, a
# product file, a hook directory and the hook installed in its config, so
# that the positive control passes every guard and each refusal case can
# break exactly one thing.
new_repo() {
  local repo="$SANDBOX/$1"
  mkdir -p "$repo"
  git_in "$repo" init -q -b main
  git_in "$repo" config user.email t@example.invalid
  git_in "$repo" config user.name t
  mkdir -p "$repo/scripts/release" "$repo/core" "$repo/.husky" "$repo/provenance"
  printf '%s' "$STUB_GATE" >"$repo/scripts/ci-local.sh"
  chmod +x "$repo/scripts/ci-local.sh"
  cp "$GATE_TREE" "$repo/scripts/release/gate-tree.sh" 2>/dev/null || :
  printf '#!/usr/bin/env sh\nexit 0\n' >"$repo/.husky/pre-commit"
  printf '#!/usr/bin/env sh\nexit 0\n' >"$repo/.husky/prepare-commit-msg"
  chmod +x "$repo/.husky/pre-commit" "$repo/.husky/prepare-commit-msg"
  printf 'package main\n' >"$repo/core/main.go"
  # The toolchain the release builds with, which the reader compares the
  # recorded Go against at major.minor: the real one, so the round trip
  # below is about a real record.
  cp "$REPO_ROOT/core/go.mod" "$repo/core/go.mod"
  # And the pinned linter the reader compares the recorded one against.
  mkdir -p "$repo/scripts/ci"
  cp "$REPO_ROOT/scripts/ci/pins.env" "$repo/scripts/ci/pins.env"
  printf '{"not": "the record"}\n' >"$repo/provenance/release-provenance.json"
  printf 'retnd-release namespaces="retnd-local-gate,retnd-e2e-attest" %s\n' "$(cut -d' ' -f1,2 "$SANDBOX/owner.pub")" >"$repo/provenance/allowed_signers"
  git_in "$repo" add -A
  git_in "$repo" commit -qm base
  # The trust reference the verifier compares allowed_signers with (origin/main
  # in the real repository).
  git_in "$repo" update-ref refs/remotes/origin/main HEAD
  # What run-gate-shard.sh and the preflight want from a release clone.
  git_in "$repo" update-ref refs/remotes/origin/release HEAD
  git_in "$repo" tag v0.0.0
  git_in "$repo" config core.hooksPath .husky
  printf 'ok\n' >"$SANDBOX/$1.verdict"
  printf '%s\n' "$repo"
}

OUT=""
STATUS=0

# run_recorder <repo> [VAR=VALUE ...] runs the real recorder from inside
# the throwaway repository, with every CI_LOCAL_* variable scrubbed first
# so the developer's own shell cannot decide what a case measures, then
# with the case's own variables applied on top.
# SSH_AUTH_SOCK is dropped so a real agent in the developer's shell cannot
# answer for the stand-in, and the stand-ins go first on PATH.
recorder_cmd() { # <repo> [VAR=VALUE ...]; execs, so call it in a subshell
  local repo="$1"; shift
  cd "$repo" && exec env -u CI_LOCAL_FAST -u CI_LOCAL_SKIP_JS -u CI_LOCAL_SKIP_DOCKER \
      -u CI_LOCAL_SKIP_E2E -u CI_LOCAL_SKIP_TWO_MACHINE -u CI_LOCAL_SELFTEST -u CI_LOCAL_TIER -u CI \
      -u GIT_INDEX_FILE -u GIT_DIR -u GIT_WORK_TREE -u GIT_OBJECT_DIRECTORY \
      -u GIT_COMMON_DIR -u GIT_PREFIX -u DOCKER_DEFAULT_PLATFORM -u SSH_AUTH_SOCK \
      -u RETND_TRUST_REF -u RETND_UI_BROWSER_ALLOW_LOCAL -u RETND_PW_LOCK \
      PATH="$STUB_BIN:$PATH" STUB_SANDBOX="$SANDBOX" \
      LOCAL_GATE_STUB_VERDICT="$repo.verdict" \
      "$@" bash "$RECORDER" ${RECORDER_ARGS:-}
}
run_recorder() {
  local repo="$1"; shift
  OUT="$( (recorder_cmd "$repo" "$@") 2>&1 )"
  STATUS=$?
}

expect() { # <name> <want status> <substring>
  local name="$1" want_status="$2" want_text="$3"
  if [ "$STATUS" -ne "$want_status" ]; then
    fail "$name: exit ${STATUS}, want ${want_status}" "$OUT"
    return
  fi
  case "$OUT" in
    *"$want_text"*) pass "$name" ;;
    *) fail "$name: the exit code is right and the message is not; want a mention of [${want_text}]" "$OUT" ;;
  esac
}

no_record() { # <name> <repo>
  if [ -e "$2/provenance/local-gate.json" ] || [ -e "$2/provenance/local-gate.log" ] || [ -e "$2/provenance/local-gate.json.sig" ]; then
    fail "$1: a record was written anyway" "$(ls "$2/provenance")"
  else
    pass "$1"
  fi
}

json_field() { # <file> <python expression over d>
  python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print(eval(sys.argv[2]))' "$1" "$2" 2>/dev/null
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1
  else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

# --- 1 and 2: the positive control -----------------------------------------
#
# Everything below is a refusal, and a recorder that refused every input
# would pass every one of them. This is the case that keeps them honest.
repo="$(new_repo green)"
head_before="$(git_in "$repo" rev-parse HEAD)"
run_recorder "$repo"
expect "a clean checkout with a green gate writes the record" 0 "local-gate: recorded"
record="$repo/provenance/local-gate.json"
log="$repo/provenance/local-gate.log"
if [ -f "$record" ]; then
  pass "provenance/local-gate.json exists"
  want_tree="$(cd "$repo" && bash "$GATE_TREE" HEAD 2>/dev/null)"
  got_tree="$(json_field "$record" 'd["gate_tree"]')"
  if [ -n "$want_tree" ] && [ "$want_tree" = "$got_tree" ]; then
    pass "gate_tree is what gate-tree.sh computes for HEAD ($got_tree)"
  else
    fail "gate_tree is what gate-tree.sh computes for HEAD" "want [$want_tree], got [$got_tree]"
  fi
  [ "$(json_field "$record" 'd["schema"]')" = "retnd.local-gate/1" ] \
    && pass "the schema is retnd.local-gate/1" \
    || fail "the schema is retnd.local-gate/1" "$(cat "$record")"
  [ "$(json_field "$record" 'd["result"]')" = "ok" ] \
    && pass "the result is ok" || fail "the result is ok" "$(cat "$record")"
  [ "$(json_field "$record" 'd["ledger"]')" = "[]" ] \
    && pass "the ledger is empty" || fail "the ledger is empty" "$(cat "$record")"
  [ "$(json_field "$record" 'd["head"]')" = "$head_before" ] \
    && pass "the record names the commit it ran from" || fail "the record names the commit it ran from" "$(cat "$record")"
  # The versions the GATE printed, not the recorder's shell: the gate may
  # run under a GOTOOLCHAIN of its own, and the record is about the run.
  [ "$(json_field "$record" 'd["tools"]["go"]')" = "go1.27.0" ] \
    && pass "the record carries the Go the gate said it used" \
    || fail "the record carries the Go the gate said it used" "$(cat "$record")"
  [ "$(json_field "$record" 'd["tools"]["golangci_lint"]')" = "2.15.0" ] \
    && pass "the record carries the golangci-lint the gate said it used" \
    || fail "the record carries the golangci-lint the gate said it used" "$(cat "$record")"
  [ "$(json_field "$record" 'd["tools"]["node"]')" = "v26.12.0" ] \
    && pass "the record carries the node the gate said it used" \
    || fail "the record carries the node the gate said it used" "$(cat "$record")"
  [ "$(json_field "$record" 'd["tools"]["docker"]')" = "29.0.0" ] \
    && pass "the record carries the docker the gate said it used" \
    || fail "the record carries the docker the gate said it used" "$(cat "$record")"
  [ "$(json_field "$record" 'int(d["duration_s"]) >= 0')" = "True" ] \
    && pass "the record carries the run's duration" || fail "the record carries the run's duration" "$(cat "$record")"
  [ "$(json_field "$record" 'd["web_ui_lane"]["listed_failures"]')" = "33" ] \
    && pass "the record carries the browser lane's result from the worktree the gate ran in" \
    || fail "the record carries the browser lane's result from the worktree the gate ran in" "$(cat "$record")"
  if [ -f "$record.sig" ] && ssh-keygen -Y verify -f "$repo/provenance/allowed_signers" -I retnd-release \
      -n retnd-local-gate -s "$record.sig" <"$record" >/dev/null 2>&1; then
    pass "provenance/local-gate.json.sig exists and verifies against allowed_signers"
  else
    fail "provenance/local-gate.json.sig exists and verifies against allowed_signers" "$(ls "$repo/provenance")"
  fi
  if [ -f "$log" ]; then
    pass "provenance/local-gate.log exists"
    [ "$(json_field "$record" 'd["log_sha256"]')" = "$(sha256_of "$log")" ] \
      && pass "log_sha256 is the hash of that log" || fail "log_sha256 is the hash of that log" "$(cat "$record")"
    case "$(cat "$log")" in
      *'CI-ENV=[1]'*) pass "the gate ran with CI=1 in its environment" ;;
      *) fail "the gate ran with CI=1 in its environment" "$(cat "$log")" ;;
    esac
    case "$(cat "$log")" in
      *'==> ci-local: ok'*) pass "the log is the gate's own output, verdict line included" ;;
      *) fail "the log is the gate's own output, verdict line included" "$(cat "$log")" ;;
    esac
  else
    fail "provenance/local-gate.log exists"
  fi
else
  fail "provenance/local-gate.json exists" "$OUT"
fi
# 2. The run happened in a worktree of its own and left nothing behind.
case "$OUT" in
  *'worktree'*) pass "the recorder says it ran in a detached worktree" ;;
  *) fail "the recorder says it ran in a detached worktree" "$OUT" ;;
esac
worktrees="$(git_in "$repo" worktree list | wc -l | tr -d ' ')"
[ "$worktrees" = 1 ] && pass "the worktree is removed afterwards" \
  || fail "the worktree is removed afterwards" "$(git_in "$repo" worktree list)"
[ "$(git_in "$repo" rev-parse HEAD)" = "$head_before" ] && pass "HEAD of the checkout is unchanged" \
  || fail "HEAD of the checkout is unchanged"
dirty="$(git_in "$repo" status --porcelain | grep -v '^?? provenance/local-gate' || true)"
[ -z "$dirty" ] && pass "nothing but the record and its log is new in the checkout" \
  || fail "nothing but the record and its log is new in the checkout" "$dirty"

# --- signing (#1373) -------------------------------------------------------
repo="$(new_repo no-key-file)"
run_recorder "$repo" RETND_GATE_KEY="$SANDBOX/does-not-exist"
expect "a missing signing key is refused before the gate runs" 2 "signing key"
no_record "and no record is written for it" "$repo"

repo="$(new_repo impostor-key)"
run_recorder "$repo" RETND_GATE_KEY="$SANDBOX/impostor"
if [ "$STATUS" -ne 0 ]; then
  pass "a record signed with a key that is not in allowed_signers is not accepted"
else
  fail "a record signed with a key that is not in allowed_signers is not accepted" "$OUT"
fi
no_record "and no record is left behind for it" "$repo"

repo="$(new_repo no-signers)"
printf '# no key yet\n' >"$repo/provenance/allowed_signers"
git_in "$repo" commit -qam "empty signers"
run_recorder "$repo"
expect "an allowed_signers with no key is refused before the gate runs, as it differs from the trusted one" 2 "differs from"
no_record "and no record is left behind for it" "$repo"

repo="$(new_repo swapped-signers)"
printf 'retnd-release namespaces="retnd-local-gate,retnd-e2e-attest" %s\n' "$(cut -d' ' -f1,2 "$SANDBOX/impostor.pub")" >"$repo/provenance/allowed_signers"
git_in "$repo" commit -qam "swap the signers"
run_recorder "$repo" RETND_GATE_KEY="$SANDBOX/impostor"
expect "a record signed by a key that only the same commit's allowed_signers trusts is refused before the gate runs" 2 "differs from"
no_record "and no record is left behind for it" "$repo"

repo="$(new_repo default-key-path)"
mkdir -p "$SANDBOX/home/.ssh"
run_recorder "$repo" RETND_GATE_KEY= HOME="$SANDBOX/home"
expect "the default signing key is ~/.ssh/retnd-release-attest" 2 "retnd-release-attest"

# --- 3: a dirty tree -------------------------------------------------------
repo="$(new_repo dirty)"
printf '// edited\n' >>"$repo/core/main.go"
run_recorder "$repo"
expect "a dirty working tree is refused" 2 "working tree is dirty"
expect "and the refusal says why a dirty tree cannot be recorded" 2 "tests the working tree"
no_record "and no record is written for it" "$repo"

repo="$(new_repo untracked)"
printf 'stray\n' >"$repo/core/stray.go"
run_recorder "$repo"
expect "an untracked file is a dirty tree too" 2 "working tree is dirty"

# --- 4: the skip variables -------------------------------------------------
for var in CI_LOCAL_FAST CI_LOCAL_SKIP_JS CI_LOCAL_SKIP_DOCKER CI_LOCAL_SKIP_E2E CI_LOCAL_SKIP_TWO_MACHINE; do
  repo="$(new_repo "skip-$var")"
  run_recorder "$repo" "$var=1"
  expect "$var=1 is refused" 2 "$var"
  no_record "and no record is written under $var" "$repo"
done
repo="$(new_repo skip-zero)"
run_recorder "$repo" CI_LOCAL_FAST=0
expect "CI_LOCAL_FAST=0 is refused too: the variable has to be unset, not false" 2 "unset"

# --- 4b: anything that narrows the run (#1261 review, item 4) --------------------
#
# The five names above were a hard-coded list, and GOFLAGS=-run=XXX turned
# every Go suite into "ok [no tests to run]" with the gate still printing
# ok. So: any CI_LOCAL_* at all, and a GOFLAGS that narrows (-run, -skip,
# -short, -count=0, -failfast and the like), are refused.
for var in GOFLAGS=-run=XXX GOFLAGS=-short "GOFLAGS=-count=0" GOFLAGS=-skip=Test CI_LOCAL_SELFTEST=1 CI_LOCAL_LOCK=0 CI_LOCAL_SOMETHING_NEW=1; do
  repo="$(new_repo "env-$(printf '%s' "$var" | tr -c 'A-Za-z0-9' '_')")"
  run_recorder "$repo" "$var"
  expect "$var is refused" 2 "${var%%=*}"
  no_record "and no record is written under $var" "$repo"
done
repo="$(new_repo env-goflags-harmless)"
run_recorder "$repo" "GOFLAGS=-mod=mod"
expect "a GOFLAGS that narrows nothing is allowed" 0 "local-gate: recorded"

# DOCKER_DEFAULT_PLATFORM forced to a non-amd64 platform is refused (#1410);
# unset, or naming amd64, is not.
repo="$(new_repo env-platform-arm64)"
run_recorder "$repo" DOCKER_DEFAULT_PLATFORM=linux/arm64
expect "DOCKER_DEFAULT_PLATFORM=linux/arm64 is refused" 2 "unset DOCKER_DEFAULT_PLATFORM"
no_record "and no record is written under a forced arm64 platform" "$repo"
repo="$(new_repo env-platform-amd64)"
run_recorder "$repo" DOCKER_DEFAULT_PLATFORM=linux/amd64
expect "DOCKER_DEFAULT_PLATFORM=linux/amd64 is allowed" 0 "local-gate: recorded"

# The record carries the environment the gate ran under, and the REAL
# ledger read off the log, not a hard-coded empty list.
repo="$(new_repo env-recorded)"
run_recorder "$repo" "GOFLAGS=-mod=mod"
record="$repo/provenance/local-gate.json"
[ "$(json_field "$record" 'd["env"]["GOFLAGS"]')" = "-mod=mod" ] \
  && pass "the record carries the environment the gate ran under" \
  || fail "the record carries the environment the gate ran under" "$(cat "$record" 2>/dev/null)"
[ "$(json_field "$record" 'd["env"]["CI"]')" = "1" ] \
  && pass "including CI=1" || fail "including CI=1" "$(cat "$record" 2>/dev/null)"
[ "$(json_field "$record" 'd["ledger_source"]')" = "log" ] \
  && pass "the ledger is read off the log, not assumed" \
  || fail "the ledger is read off the log, not assumed" "$(cat "$record" 2>/dev/null)"

# --- 9: the published log is scrubbed (#1261 review, item 9) -------------------------
#
# The log goes verbatim into a public repository and onto the GitHub
# Release. Home paths and anything secret-shaped are scrubbed before it is
# written, and a run whose log still matches a secret shape afterwards is
# not recorded at all.
repo="$(new_repo scrubbed)"
printf 'ok-with-paths\n' >"$SANDBOX/scrubbed.verdict"
run_recorder "$repo"
expect "a log with home paths is still recorded" 0 "local-gate: recorded"
log="$repo/provenance/local-gate.log"
# "$HOME/" and not "$HOME": in the pinned CI image HOME is /ci, and every
# "scripts/ci-local.sh" in the log contains that (#1331).
case "$(cat "$log" 2>/dev/null)" in
  *"$HOME/"*) fail "the published log carries no home path" "$(grep -n "$HOME/" "$log" | head -3)" ;;
  *) pass "the published log carries no home path" ;;
esac
assert_scrubbed() { case "$(cat "$log" 2>/dev/null)" in *"$1"*) fail "the published log does not carry $2" ;; *) pass "the published log does not carry $2" ;; esac; }
assert_scrubbed "/Users/somebody" "another user's home path"
case "$(cat "$log" 2>/dev/null)" in
  *'~/'*) pass "and the scrubbed path reads as a home" ;;
  *) fail "and the scrubbed path reads as a home" "$(head -5 "$log")" ;;
esac

repo="$(new_repo secret)"
printf 'ok-with-secret\n' >"$SANDBOX/secret.verdict"
run_recorder "$repo"
expect "a log that still matches a secret shape is not recorded" 1 "secret"
no_record "and no record is written for it" "$repo"

# --- 5: the hook is not installed --------------------------------------------
repo="$(new_repo no-hook)"
git_in "$repo" config --unset core.hooksPath
run_recorder "$repo"
expect "a clone without the hook installed is refused" 2 "core.hooksPath"
expect "and the refusal names the installer" 2 "scripts/install-hooks.sh"
no_record "and no record is written for it" "$repo"

repo="$(new_repo wrong-hook)"
git_in "$repo" config core.hooksPath /somewhere/else
run_recorder "$repo"
expect "a hooksPath pointing elsewhere is a missing hook" 2 "core.hooksPath"

# --- 6 and 7: the gate's own verdict -----------------------------------------
repo="$(new_repo incomplete)"
printf 'incomplete\n' >"$SANDBOX/incomplete.verdict"
run_recorder "$repo"
expect "an INCOMPLETE gate run is not recorded, and keeps its own exit status" 3 "INCOMPLETE"
expect "and the refusal repeats what did not run" 3 "the browser e2e suite"
no_record "and no record is written for it" "$repo"

repo="$(new_repo failed)"
printf 'failed\n' >"$SANDBOX/failed.verdict"
run_recorder "$repo"
expect "a FAILED gate run is not recorded" 1 "FAILED"
no_record "and no record is written for it" "$repo"

# --- 11: the verdict line is read, not only the exit status ------------------
#
# The record is a claim about the gate's last line. A gate that printed ok
# and then died (a trap that failed, a tee that broke) has an exit status
# that says one thing and a log that says another, and a recorder that
# read either alone could be made to write a record for the other.
repo="$(new_repo ok-then-die)"
printf 'ok-then-die\n' >"$SANDBOX/ok-then-die.verdict"
run_recorder "$repo"
if [ "$STATUS" -ne 0 ]; then
  pass "a gate whose exit status and verdict line disagree is not recorded"
else
  fail "a gate whose exit status and verdict line disagree is not recorded" "$OUT"
fi
no_record "and no record is written for it" "$repo"

# --- 8: gate-tree.sh ---------------------------------------------------------
repo="$(new_repo tree)"
if [ -f "$GATE_TREE" ]; then
  t0="$(cd "$repo" && bash "$GATE_TREE" HEAD 2>&1)"
  case "$t0" in
    [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]*) pass "gate-tree.sh prints a hash for HEAD" ;;
    *) fail "gate-tree.sh prints a hash for HEAD" "$t0" ;;
  esac
  [ "${#t0}" = 40 ] && pass "and it is a full 40-character tree hash" || fail "and it is a full 40-character tree hash" "$t0"
  t0_by_sha="$(cd "$repo" && bash "$GATE_TREE" "$(git_in "$repo" rev-parse HEAD)" 2>&1)"
  [ "$t0" = "$t0_by_sha" ] && pass "HEAD and its sha give the same hash" || fail "HEAD and its sha give the same hash" "$t0 vs $t0_by_sha"
  raw_tree="$(git_in "$repo" rev-parse 'HEAD^{tree}')"
  [ "$t0" = "$raw_tree" ] && pass "with no record in the tree, the gate tree is the commit's own tree" \
    || fail "with no record in the tree, the gate tree is the commit's own tree" "$t0 vs $raw_tree"
  printf '{"schema":"retnd.local-gate/1"}\n' >"$repo/provenance/local-gate.json"
  printf 'a log\n' >"$repo/provenance/local-gate.log"
  printf 'a signature\n' >"$repo/provenance/local-gate.json.sig"
  git_in "$repo" add -A
  git_in "$repo" commit -qm "record the gate"
  t1="$(cd "$repo" && bash "$GATE_TREE" HEAD 2>&1)"
  [ "$t0" = "$t1" ] && pass "committing the record, its log and its signature does not move the gate tree" \
    || fail "committing the record, its log and its signature does not move the gate tree" "$t0 vs $t1"
  [ "$t1" != "$(git_in "$repo" rev-parse 'HEAD^{tree}')" ] && pass "and the commit's own tree did move, so the exclusion is doing the work" \
    || fail "and the commit's own tree did move, so the exclusion is doing the work"
  printf '// product change\n' >>"$repo/core/main.go"
  git_in "$repo" commit -qam "product change"
  t2="$(cd "$repo" && bash "$GATE_TREE" HEAD 2>&1)"
  [ "$t0" != "$t2" ] && pass "a product change moves the gate tree" || fail "a product change moves the gate tree" "$t0 vs $t2"
  # The other provenance files are NOT left out: install_docker_host.py
  # and the manifest are code and data the release ships, and a wider
  # exclusion would let them change after the gate ran (#1260, item 2).
  printf '{"changed": true}\n' >"$repo/provenance/release-provenance.json"
  git_in "$repo" commit -qam "provenance change"
  t3="$(cd "$repo" && bash "$GATE_TREE" HEAD 2>&1)"
  [ "$t2" != "$t3" ] && pass "a change to another provenance file moves the gate tree: only the record is left out" \
    || fail "a change to another provenance file moves the gate tree: only the record is left out" "$t2 vs $t3"
  # Exact paths, not prefixes (#1261 review, item 8): a directory that
  # happens to carry the record's name is content, and must move the hash.
  git_in "$repo" rm -q provenance/local-gate.log
  mkdir -p "$repo/provenance/local-gate.log"
  printf 'content hiding under the record name\n' >"$repo/provenance/local-gate.log/nested.txt"
  git_in "$repo" add -A
  git_in "$repo" commit -qm "a directory named like the log"
  t4="$(cd "$repo" && bash "$GATE_TREE" HEAD 2>&1)"
  [ "$t3" != "$t4" ] && pass "a directory named like the excluded log is not excluded with it" \
    || fail "a directory named like the excluded log is not excluded with it" "$t3 vs $t4"
  index_leftovers=0
  for leftover in "$(git_in "$repo" rev-parse --absolute-git-dir)"/*gate-tree*; do
    [ -e "$leftover" ] && index_leftovers=$((index_leftovers + 1))
  done
  [ "$index_leftovers" = 0 ] && pass "gate-tree.sh leaves no temporary index behind" \
    || fail "gate-tree.sh leaves no temporary index behind" "$(ls "$(git_in "$repo" rev-parse --absolute-git-dir)")"
fi

# --- 9: the reader accepts what the writer wrote ------------------------------
#
# scripts/release/verify-local-gate.sh is what the job runs, so this is
# the real check reading a real record, in a repository where the record
# is at the published commit.
repo="$(new_repo roundtrip)"
run_recorder "$repo"
if [ "$STATUS" -eq 0 ] && [ -f "$repo/provenance/local-gate.json" ]; then
  git_in "$repo" add provenance/local-gate.json provenance/local-gate.log provenance/local-gate.json.sig
  git_in "$repo" commit -qm "Record the local gate"
  cp "$REPO_ROOT/core/go.mod" "$repo/core/go.mod"
  SCRIPT="$SCRIPTS_DIR/release/verify-local-gate.sh"
  summary="$SANDBOX/roundtrip.summary"
  : >"$summary"
  OUT="$(
    cd "$repo" && env -u GIT_INDEX_FILE -u GIT_DIR -u GIT_WORK_TREE -u GIT_OBJECT_DIRECTORY \
      -u GIT_COMMON_DIR -u GIT_PREFIX \
      PUBLISH=true GITHUB_STEP_SUMMARY="$summary" \
      bash "$SCRIPT" "$(git_in "$repo" rev-parse HEAD)" 2>&1
  )"
  STATUS=$?
  expect "require-release-gate accepts the record the recorder wrote" 0 "release gate: PASSED"
  case "$OUT" in
    *OVERRIDDEN*) fail "and it publishes on the record, not on an override" "$OUT" ;;
    *) pass "and it publishes on the record, not on an override" ;;
  esac
else
  fail "the round trip could not start: the recorder did not write a record" "$OUT"
fi

# --- sharded gate (#1455 item D) --------------------------------------------
#
# `record-local-gate.sh --shards` records a gate that ran as shards: one
# signed record per shard under <git-common-dir>/local-gate/shards/<gate_tree>/,
# resumable, and one aggregate written as schema retnd.local-gate/2. The shard
# runner is a stub here (RETND_GATE_SHARD_RUNNER); the real one is
# scripts/release/run-gate-shard.sh. The manifest is
# scripts/release/gate-shards.txt: one shard name per line, first column only,
# blank lines and # comments ignored, order is the order of the log.
STUB_RUNNER="$SANDBOX/stub-runner.sh"
cat >"$STUB_RUNNER" <<'STUB'
#!/usr/bin/env bash
shard="$1"; shift
host=auto
[ "${1:-}" = "--host" ] && host="$2"
echo "$shard $host" >>"$STUB_DIR/calls"
[ ! -e "$STUB_DIR/on-run" ] || bash "$STUB_DIR/on-run"
echo "run $shard keep=${CI_DOCKER_KEEP_CACHE:-unset} scope=${CI_DOCKER_CACHE_SCOPE:-unset}" >>"$STUB_DIR/events"
[ -e "$STUB_DIR/nogo-$shard" ] || echo "==> toolchain: go go1.27.0 darwin/arm64"
echo "==> toolchain: golangci-lint 2.15.0 built with go1.27.0"
echo "==> toolchain: node v26.12.0"
echo "==> toolchain: docker 29.0.0"
echo "==> stub shard $shard running in $(pwd) with CI=[${CI:-unset}]"
[ "$shard" = "e2e" ] && echo '==> web-ui-lane: {"pin": "9699ec5", "passed": 213, "failed": 33, "skipped": 95, "listed_failures": 33, "judged": "ok"}'
if [ -e "$STUB_DIR/needs-js" ] && [ ! -e ui/shared/node_modules/.stub-installed ]; then
  echo "==> ci-local: FAILED (shard $shard): ui/shared has no node_modules in $(pwd)" >&2; exit 1
fi
mode="$(cat "$STUB_DIR/mode-$shard" 2>/dev/null || echo ok)"
if [ "$mode" = fail-once ]; then
  if [ -e "$STUB_DIR/seen-$shard" ]; then mode=ok; else : >"$STUB_DIR/seen-$shard"; mode=fail; fi
fi
case "$mode" in
  ok) echo "==> ci-local: ok (shard $shard)"; exit 0 ;;
  hold)
    echo "$$" >"$STUB_DIR/pid-$shard"
    echo "==> stub shard $shard is sleeping until it is released"
    while [ ! -e "$STUB_DIR/release-$shard" ]; do sleep 0.1; done
    echo "==> ci-local: ok (shard $shard)"; exit 0 ;;
  hold-secret)
    echo "==> the token is ghp_$(printf '%030d' 0)"
    while [ ! -e "$STUB_DIR/release-$shard" ]; do sleep 0.1; done
    echo "==> ci-local: ok (shard $shard)"; exit 0 ;;
  fail)
    echo "--- FAIL: TestTheSourceCapsConnections (0.4s)"
    echo "--- FAIL: TestLoginUnder502 (0.1s)"
    echo "==> ci-local: FAILED (shard $shard)" >&2; exit 1 ;;
  build-error) echo "core/x.go:1: syntax error"; echo "==> ci-local: FAILED (shard $shard)" >&2; exit 1 ;;
  incomplete)
    echo "==> ci-local: INCOMPLETE. This run is not merge evidence. These checks did not run:"
    echo "        - the browser e2e suite (CI_LOCAL_SKIP_E2E=1)"
    exit 3 ;;
  secret) echo "Authorization: Bearer ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijkl"; echo "==> ci-local: ok (shard $shard)"; exit 0 ;;
  wrong-verdict) echo "==> ci-local: ok"; exit 0 ;;
esac
STUB
chmod +x "$STUB_RUNNER"

SHARD_NAMES="static core-a e2e"
new_shard_repo() { # <name> -> path; a repo with the manifest committed
  local repo
  repo="$(new_repo "$1")"
  printf '# the shards, in log order\nstatic\n\ncore-a   # go test\ne2e\n' >"$repo/scripts/release/gate-shards.txt"
  git_in "$repo" add -A
  git_in "$repo" commit -qm "manifest"
  git_in "$repo" update-ref refs/remotes/origin/main HEAD
  mkdir -p "$SANDBOX/stub-$1"
  printf '%s\n' "$repo"
}
shards_dir_of() { # <repo>
  printf '%s/.git/local-gate/shards/%s\n' "$1" "$(cd "$1" && bash "$GATE_TREE" HEAD 2>/dev/null)"
}
run_shards() { # <name> <recorder args> [VAR=VALUE ...]
  local name="$1" args="$2"; shift 2
  RECORDER_ARGS="$args" run_recorder "$SANDBOX/$name" RETND_GATE_SHARD_RUNNER="$STUB_RUNNER" STUB_DIR="$SANDBOX/stub-$name" "$@"
}
calls_of() { grep -c "^$2 " "$SANDBOX/stub-$1/calls" 2>/dev/null || true; }

# 1. the positive control
repo="$(new_shard_repo sh-green)"
run_shards sh-green "--shards --jobs 1"
expect "a sharded run with every shard green writes the record" 0 "local-gate: recorded"
record="$repo/provenance/local-gate.json"
if [ -f "$record" ]; then
  [ "$(json_field "$record" 'd["schema"]')" = "retnd.local-gate/2" ] \
    && pass "the aggregate's schema is retnd.local-gate/2" || fail "the aggregate's schema is retnd.local-gate/2" "$(head -c 600 "$record")"
  [ "$(json_field "$record" '[s["name"] for s in d["shards"]]')" = "['static', 'core-a', 'e2e']" ] \
    && pass "the shards are the manifest's lines, in order, comments and blanks dropped" \
    || fail "the shards are the manifest's lines, in order" "$(json_field "$record" '[s["name"] for s in d["shards"]]')"
  [ "$(json_field "$record" 'd["manifest_sha256"]')" = "$(sha256_of "$repo/scripts/release/gate-shards.txt")" ] \
    && pass "manifest_sha256 is the hash of the manifest" || fail "manifest_sha256 is the hash of the manifest"
  [ "$(json_field "$record" 'd["tools"]["go"]')" = "go1.27.0" ] \
    && pass "the tools come from the shard logs" || fail "the tools come from the shard logs"
  [ "$(json_field "$record" 'd["web_ui_lane"]["listed_failures"]')" = "33" ] \
    && pass "the browser lane is lifted from the e2e shard's log" || fail "the browser lane is lifted from the e2e shard's log"
  [ "$(json_field "$record" 'd["result"]') $(json_field "$record" 'd["ledger"]')" = "ok []" ] \
    && pass "result ok, ledger empty" || fail "result ok, ledger empty"
  [ "$(json_field "$record" 'd["log_sha256"]')" = "$(sha256_of "$repo/provenance/local-gate.log")" ] \
    && pass "log_sha256 is the hash of the concatenated log" || fail "log_sha256 is the hash of the concatenated log"
  [ "$(json_field "$record" 'all(__import__("hashlib").sha256(open(sys.argv[1].replace("local-gate.json","local-gate.log"),"rb").read()[s["log_offset"]:s["log_offset"]+s["log_length"]]).hexdigest()==s["log_sha256"] for s in d["shards"])')" = "True" ] \
    && pass "every shard's log slice hashes to its log_sha256" || fail "every shard's log slice hashes to its log_sha256"
  if ssh-keygen -Y verify -f "$repo/provenance/allowed_signers" -I retnd-release -n retnd-local-gate -s "$record.sig" <"$record" >/dev/null 2>&1; then
    pass "the aggregate is signed and verifies against allowed_signers"
  else
    fail "the aggregate is signed and verifies against allowed_signers"
  fi
  [ "$(json_field "$record" 'all(s["signature"].startswith("-----BEGIN SSH SIGNATURE-----") and s["record"] for s in d["shards"])')" = "True" ] \
    && pass "each shard's signed record and signature travel in the aggregate" || fail "each shard's signed record and signature travel in the aggregate"
else
  fail "the aggregate record exists" "$OUT"
fi
sd="$(shards_dir_of "$repo")"
for s in $SHARD_NAMES; do
  if [ -f "$sd/$s.json" ] && ssh-keygen -Y verify -f "$repo/provenance/allowed_signers" -I retnd-release -n retnd-local-gate -s "$sd/$s.json.sig" <"$sd/$s.json" >/dev/null 2>&1; then
    pass "shard $s has a signed record under the git dir"
  else
    fail "shard $s has a signed record under the git dir" "$(ls "$sd" 2>&1)"
  fi
done
case "$(cat "$repo/provenance/local-gate.log" 2>/dev/null)" in
  *'==> shard core-a on '*'CI=[1]'*) pass "the log has a header per shard and the shards ran with CI=1" ;;
  *) fail "the log has a header per shard and the shards ran with CI=1" "$(head -20 "$repo/provenance/local-gate.log" 2>/dev/null)" ;;
esac
[ "$(git_in "$repo" worktree list | wc -l | tr -d ' ')" = 1 ] && pass "the worktree is removed afterwards" || fail "the worktree is removed afterwards"

# 2. a failed shard writes no aggregate, keeps its log, and resume skips what is signed
repo="$(new_shard_repo sh-resume)"
printf 'fail\n' >"$SANDBOX/stub-sh-resume/mode-core-a"
run_shards sh-resume "--shards --jobs 1"
expect "one failing shard fails the run" 1 "core-a"
no_record "and no aggregate is written" "$repo"
sd="$(shards_dir_of "$repo")"
[ -f "$sd/static.json" ] && [ ! -f "$sd/core-a.json" ] && pass "the green shards are signed and the red one is not" || fail "the green shards are signed and the red one is not" "$(ls "$sd" 2>&1)"
[ -f "$sd/core-a.attempt-1.log" ] && pass "the failed attempt's log is kept" || fail "the failed attempt's log is kept" "$(ls "$sd" 2>&1)"
printf 'ok\n' >"$SANDBOX/stub-sh-resume/mode-core-a"
run_shards sh-resume "--shards --jobs 1"
expect "rerunning the same command finishes the run" 0 "local-gate: recorded"
[ "$(calls_of sh-resume static)" = 1 ] && [ "$(calls_of sh-resume e2e)" = 1 ] && [ "$(calls_of sh-resume core-a)" = 2 ] \
  && pass "resume ran only the shard that had not passed" \
  || fail "resume ran only the shard that had not passed" "$(cat "$SANDBOX/stub-sh-resume/calls")"
record="$repo/provenance/local-gate.json"
[ "$(json_field "$record" '[a["exit"] for s in d["shards"] if s["name"]=="core-a" for a in s["attempts"]]')" = "[1, 0]" ] \
  && pass "the record keeps both attempts of core-a, the failure first" \
  || fail "the record keeps both attempts of core-a, the failure first" "$(json_field "$record" '[s["attempts"] for s in d["shards"]]')"
[ "$(json_field "$record" '[s["attempts"][0]["failed_tests"] for s in d["shards"] if s["name"]=="core-a"][0]')" = "['TestLoginUnder502', 'TestTheSourceCapsConnections']" ] \
  && pass "and the failed attempt names the tests that failed" || fail "and the failed attempt names the tests that failed"
case "$(head -30 "$repo/provenance/local-gate.log")" in
  *'core-a'*'TestTheSourceCapsConnections'*) pass "the log opens with the attempts table" ;;
  *) fail "the log opens with the attempts table" "$(head -12 "$repo/provenance/local-gate.log")" ;;
esac

# 3. --only reruns one shard whatever its state; --force reruns all
repo="$(new_shard_repo sh-only)"
run_shards sh-only "--shards --jobs 1"
rm -f "$repo/provenance/local-gate.json" "$repo/provenance/local-gate.log" "$repo/provenance/local-gate.json.sig"
run_shards sh-only "--shards --only e2e"
expect "--only reruns the one shard and records" 0 "local-gate: recorded"
[ "$(calls_of sh-only e2e)" = 2 ] && [ "$(calls_of sh-only static)" = 1 ] && [ "$(calls_of sh-only core-a)" = 1 ] \
  && pass "--only ran e2e again and nothing else" || fail "--only ran e2e again and nothing else" "$(cat "$SANDBOX/stub-sh-only/calls")"
rm -f "$repo/provenance/local-gate.json" "$repo/provenance/local-gate.log" "$repo/provenance/local-gate.json.sig"
run_shards sh-only "--shards --force --jobs 1"
[ "$(calls_of sh-only static)" = 2 ] && [ "$(calls_of sh-only core-a)" = 2 ] && [ "$(calls_of sh-only e2e)" = 3 ] \
  && pass "--force reruns every shard" || fail "--force reruns every shard" "$(cat "$SANDBOX/stub-sh-only/calls")"
rm -f "$repo/provenance/local-gate.json" "$repo/provenance/local-gate.log" "$repo/provenance/local-gate.json.sig"
run_shards sh-only "--shards --only nosuchshard"
expect "--only with a name the manifest does not have is refused" 2 "nosuchshard"

repo="$(new_shard_repo sh-only-red)"
printf 'fail\n' >"$SANDBOX/stub-sh-only-red/mode-core-a"
run_shards sh-only-red "--shards --only static"
expect "--only static on a run that is not complete says what is still unsigned and writes nothing" 0 "core-a"
no_record "and no aggregate is written while a shard is unsigned" "$repo"

# 4. --retry-once
repo="$(new_shard_repo sh-retry)"
printf 'fail-once\n' >"$SANDBOX/stub-sh-retry/mode-core-a"
run_shards sh-retry "--shards --jobs 1"
expect "a flaky shard fails the run without --retry-once" 1 "core-a"
rm -rf "$SANDBOX/stub-sh-retry/seen-core-a" "$repo/.git/local-gate"
: >"$SANDBOX/stub-sh-retry/calls"
run_shards sh-retry "--shards --retry-once --jobs 1"
expect "--retry-once reruns the failed shard once and records" 0 "local-gate: recorded"
[ "$(calls_of sh-retry core-a)" = 2 ] && pass "core-a ran twice" || fail "core-a ran twice" "$(cat "$SANDBOX/stub-sh-retry/calls")"
[ "$(json_field "$repo/provenance/local-gate.json" '[len(s["attempts"]) for s in d["shards"]]')" = "[1, 2, 1]" ] \
  && pass "the first failure stays in the record" || fail "the first failure stays in the record"

repo="$(new_shard_repo sh-retry-twice)"
printf 'fail\n' >"$SANDBOX/stub-sh-retry-twice/mode-core-a"
run_shards sh-retry-twice "--shards --retry-once --jobs 1"
expect "a shard that fails twice stops the run" 1 "core-a"
[ "$(calls_of sh-retry-twice core-a)" = 2 ] && pass "and it was tried exactly twice" || fail "and it was tried exactly twice"

repo="$(new_shard_repo sh-retry-incomplete)"
printf 'incomplete\n' >"$SANDBOX/stub-sh-retry-incomplete/mode-core-a"
run_shards sh-retry-incomplete "--shards --retry-once --jobs 1"
expect "an INCOMPLETE shard keeps exit 3" 3 "INCOMPLETE"
[ "$(calls_of sh-retry-incomplete core-a)" = 1 ] && pass "and is never retried" || fail "and is never retried"

repo="$(new_shard_repo sh-retry-build)"
printf 'build-error\n' >"$SANDBOX/stub-sh-retry-build/mode-core-a"
run_shards sh-retry-build "--shards --retry-once --jobs 1"
[ "$(calls_of sh-retry-build core-a)" = 1 ] && pass "a build error (no failed tests) is not retried" || fail "a build error (no failed tests) is not retried"

# 5. a shard whose verdict line is not its own, or whose log has a secret
repo="$(new_shard_repo sh-wrong-verdict)"
printf 'wrong-verdict\n' >"$SANDBOX/stub-sh-wrong-verdict/mode-core-a"
run_shards sh-wrong-verdict "--shards --jobs 1"
[ "$STATUS" -ne 0 ] && pass "a shard whose log says a full run passed is not a shard that passed" || fail "a shard whose log says a full run passed is not a shard that passed" "$OUT"
no_record "and no aggregate is written for it" "$repo"
repo="$(new_shard_repo sh-secret)"
printf 'secret\n' >"$SANDBOX/stub-sh-secret/mode-core-a"
run_shards sh-secret "--shards --jobs 1"
[ "$STATUS" -ne 0 ] && pass "a shard log with a secret shape is not recorded" || fail "a shard log with a secret shape is not recorded" "$OUT"
no_record "and no aggregate is written for it" "$repo"

# 6. a new tree is a new key: every shard runs again
repo="$(new_shard_repo sh-stale)"
run_shards sh-stale "--shards --jobs 1"
rm -f "$repo/provenance/local-gate.json" "$repo/provenance/local-gate.log" "$repo/provenance/local-gate.json.sig"
printf '// product change\n' >>"$repo/core/main.go"
git_in "$repo" commit -qam "product change"
run_shards sh-stale "--shards --jobs 1"
[ "$(calls_of sh-stale static)" = 2 ] && [ "$(calls_of sh-stale core-a)" = 2 ] && [ "$(calls_of sh-stale e2e)" = 2 ] \
  && pass "a changed tree reruns every shard" || fail "a changed tree reruns every shard" "$(cat "$SANDBOX/stub-sh-stale/calls")"

# 7. a signed shard that was touched is not trusted
tamper_case() { # <name> <description> <function run inside the shard dir>
  local name="$1" what="$2" action="$3"
  repo="$(new_shard_repo "$name")"
  run_shards "$name" "--shards --jobs 1"
  rm -f "$repo/provenance/local-gate.json" "$repo/provenance/local-gate.log" "$repo/provenance/local-gate.json.sig"
  sd="$(shards_dir_of "$repo")"
  (cd "$sd" && "$action")
  run_shards "$name" "--shards --jobs 1"
  [ "$(calls_of "$name" core-a)" = 2 ] && [ "$(calls_of "$name" static)" = 1 ] \
    && pass "$what: that shard reruns and the others are reused" \
    || fail "$what: that shard reruns and the others are reused" "$(cat "$SANDBOX/stub-$name/calls")"
}
tamper_forge() {
  cp core-a.json forged.json
  ssh-keygen -q -Y sign -n retnd-local-gate -f "$SANDBOX/impostor" forged.json </dev/null >/dev/null 2>&1
  mv forged.json.sig core-a.json.sig && rm -f forged.json
}
tamper_record() { sed 's/"result": "ok"/"result": "ok "/' core-a.json >core-a.json.new && mv core-a.json.new core-a.json; }
tamper_log() { printf 'extra\n' >>core-a.log; }
tamper_nosig() { rm -f core-a.json.sig; }
tamper_case sh-forged-sig "a shard signed with another key" tamper_forge
tamper_case sh-edited-record "a shard record edited after signing" tamper_record
tamper_case sh-edited-log "a shard log edited after signing" tamper_log
tamper_case sh-no-sig "a shard with no signature" tamper_nosig

# 8. refusals before anything runs
repo="$(new_shard_repo sh-no-manifest)"
git_in "$repo" rm -q scripts/release/gate-shards.txt
git_in "$repo" commit -qm "no manifest"
run_shards sh-no-manifest "--shards"
expect "a tree with no manifest is refused" 2 "gate-shards.txt"
repo="$(new_shard_repo sh-dup)"
printf 'static\nstatic\n' >"$repo/scripts/release/gate-shards.txt"
git_in "$repo" commit -qam "dup"
run_shards sh-dup "--shards"
expect "a manifest that names a shard twice is refused" 2 "twice"
repo="$(new_shard_repo sh-no-runner)"
run_shards sh-no-runner "--shards" RETND_GATE_SHARD_RUNNER="$SANDBOX/no-such-runner"
expect "a runner that does not exist is refused" 2 "RETND_GATE_SHARD_RUNNER"
repo="$(new_shard_repo sh-dirty)"
printf '// edited\n' >>"$repo/core/main.go"
run_shards sh-dirty "--shards"
expect "--shards refuses a dirty tree like the serial path" 2 "working tree is dirty"
repo="$(new_shard_repo sh-skipvar)"
run_shards sh-skipvar "--shards" CI_LOCAL_SKIP_E2E=1
expect "--shards refuses CI_LOCAL_* like the serial path" 2 "CI_LOCAL_SKIP_E2E"
repo="$(new_shard_repo sh-badflag)"
run_shards sh-badflag "--shards --nonsense"
expect "an unknown option is refused" 2 "--nonsense"
repo="$(new_shard_repo sh-only-serial)"
run_shards sh-only-serial "--only e2e"
expect "--only without --shards is refused" 2 "--shards"

# 9. the serial path is still the default and still schema 1
repo="$(new_shard_repo sh-serial)"
run_shards sh-serial "--serial"
expect "--serial is the serial path" 0 "local-gate: recorded"
[ "$(json_field "$repo/provenance/local-gate.json" 'd["schema"]')" = "retnd.local-gate/1" ] \
  && pass "and it writes a schema 1 record" || fail "and it writes a schema 1 record"

# 10. a sharded record is committed and the release check reads it
repo="$(new_shard_repo sh-roundtrip)"
run_shards sh-roundtrip "--shards --jobs 2"
if [ "$STATUS" -eq 0 ]; then
  git_in "$repo" add provenance/local-gate.json provenance/local-gate.log provenance/local-gate.json.sig
  git_in "$repo" commit -qm "Record the local gate"
  cp "$REPO_ROOT/core/go.mod" "$repo/core/go.mod"
  OUT="$(cd "$repo" && env -u GIT_INDEX_FILE -u GIT_DIR -u GIT_WORK_TREE PUBLISH=true GITHUB_STEP_SUMMARY=/dev/null \
    bash "$SCRIPTS_DIR/release/verify-local-gate.sh" "$(git_in "$repo" rev-parse HEAD)" 2>&1)"
  STATUS=$?
  expect "require-release-gate accepts the sharded record, shards run two at a time" 0 "release gate: PASSED"
else
  fail "the sharded round trip could not start" "$OUT"
fi
unset RECORDER_ARGS

# 9. what a rerun may not hide, and what a resume may not reuse (#1458 review)
repo="$(new_shard_repo sh-launder)"
printf 'fail\n' >"$SANDBOX/stub-sh-launder/mode-core-a"
run_shards sh-launder "--shards --jobs 1"
printf 'ok\n' >"$SANDBOX/stub-sh-launder/mode-core-a"
run_shards sh-launder "--shards --jobs 1"
cp "$repo/.git/local-gate/shards/"*/core-a.attempt-1.log "$SANDBOX/first-failing.log"
rm -f "$repo/provenance/local-gate.json" "$repo/provenance/local-gate.log" "$repo/provenance/local-gate.json.sig"
run_shards sh-launder "--shards --only core-a"
sd="$(shards_dir_of "$repo")"
[ "$(json_field "$sd/core-a.json" '[a["exit"] for a in d["attempts"]]')" = "[1, 0, 0]" ] \
  && pass "--only keeps the earlier failure in the signed record" \
  || fail "--only keeps the earlier failure in the signed record" "$(json_field "$sd/core-a.json" '[a["exit"] for a in d["attempts"]]')"
cmp -s "$sd/core-a.attempt-1.log" "$SANDBOX/first-failing.log" \
  && pass "and the failed attempt's log is not overwritten" || fail "and the failed attempt's log is not overwritten"

repo="$(new_shard_repo sh-runner-swap)"
cp "$STUB_RUNNER" "$SANDBOX/runner-a.sh"
run_shards sh-runner-swap "--shards --jobs 1" RETND_GATE_SHARD_RUNNER="$SANDBOX/runner-a.sh"
rm -f "$repo/provenance/local-gate.json" "$repo/provenance/local-gate.log" "$repo/provenance/local-gate.json.sig"
printf '# a different runner\n' >>"$SANDBOX/runner-a.sh"
run_shards sh-runner-swap "--shards --jobs 1" RETND_GATE_SHARD_RUNNER="$SANDBOX/runner-a.sh"
[ "$(calls_of sh-runner-swap static)" = 2 ] \
  && pass "a different runner reruns the shards signed under the old one" \
  || fail "a different runner reruns the shards signed under the old one" "$(cat "$SANDBOX/stub-sh-runner-swap/calls")"

repo="$(new_shard_repo sh-nogo)"
: >"$SANDBOX/stub-sh-nogo/nogo-static"
run_shards sh-nogo "--shards --jobs 1"
expect "a shard whose log names no Go toolchain is refused" 1 "Go toolchain"
no_record "and no aggregate is written for it" "$repo"

# --- the front door (#1672 P0.1 to P0.4) --------------------------------------

dir_sum() { # <dir> -> one line that changes when any file in it does
  if [ ! -d "$1" ]; then echo "absent"; return; fi
  (cd "$1" && find . -type f | LC_ALL=C sort | while IFS= read -r f; do printf '%s %s\n' "$f" "$(sha256_of "$f")"; done) | sha256_of /dev/stdin
}

# P0.1 the preflight. The positive control first: everything ready, --preflight
# says so, exits 0 and starts nothing (no worktree, no lock, no log dir).
repo="$(new_repo pf-green)"
RECORDER_ARGS="--preflight" run_recorder "$repo"
expect "--preflight on a ready clone passes" 0 "preflight: ok"
if [ ! -e "$repo/.local-gate-worktree" ] && [ ! -e "$repo/.git/local-gate" ] && [ ! -e "$repo/provenance/local-gate.json" ]; then
  pass "and it starts nothing: no worktree, no lock, no log, no record"
else
  fail "and it starts nothing: no worktree, no lock, no log, no record" "$(ls -a "$repo" "$repo/.git")"
fi
case "$OUT" in
  *"stub gate"*) fail "--preflight never runs the gate" "$OUT" ;;
  *) pass "--preflight never runs the gate" ;;
esac

pf_case() { # <name> <description> <want substring> <setup function or :> [VAR=VALUE ...]
  local name="$1" what="$2" want="$3" setup="$4"; shift 4
  repo="$(new_repo "$name")"
  "$setup" "$repo"
  RECORDER_ARGS="--preflight" run_recorder "$repo" "$@"
  expect "--preflight refuses $what" 2 "$want"
  run_recorder "$repo" "$@"
  expect "and a record run refuses it before the gate runs" 2 "$want"
  case "$OUT" in
    *"stub gate"*) fail "$what: the gate ran anyway" "$OUT" ;;
    *) no_record "$what: nothing is written" "$repo" ;;
  esac
}
no_release_ref() { git_in "$1" update-ref -d refs/remotes/origin/release; }
no_tag() { git_in "$1" tag -d v0.0.0 >/dev/null; }
signers_moved() {
  printf 'retnd-release namespaces="retnd-local-gate,retnd-e2e-attest" %s\n' "$(cut -d' ' -f1,2 "$SANDBOX/impostor.pub")" >"$1/provenance/allowed_signers"
  git_in "$1" commit -qam "a new key in the same commit"
}
broken_key() { cp "$SANDBOX/owner.pub" "$SANDBOX/broken.pub"; printf 'not a key\n' >"$SANDBOX/broken"; }

pf_case pf-no-release "a clone with no origin/release" "origin/release" no_release_ref
pf_case pf-no-tag "a clone with no v* tag" "v* tag" no_tag
pf_case pf-agent-empty "a release key that is not in ssh-agent" "ssh-agent" : STUB_AGENT=none
pf_case pf-agent-other "an agent that holds some other key" "ssh-agent" : STUB_AGENT=impostor
pf_case pf-key-not-trusted "RETND_GATE_KEY that is not the trusted key" "not the key" : RETND_GATE_KEY="$SANDBOX/impostor" STUB_AGENT=impostor
pf_case pf-sign-fails "a key that cannot make a test signature" "test signature" broken_key RETND_GATE_KEY="$SANDBOX/broken"
pf_case pf-signers-moved "an allowed_signers that differs from origin/main's" "differs from" signers_moved
pf_case pf-node "a Node major other than the one scripts/ci/pins.env pins" "Node" : STUB_NODE_VERSION=v26.13.1
pf_case pf-gh "a gh that is not logged in" "gh auth" : STUB_GH=out
pf_case pf-docker-down "a docker daemon that does not answer" "docker" : STUB_DOCKER=down
pf_case pf-docker-hang "a docker info that hangs past GATE_DOCKER_INFO_TIMEOUT" "GATE_DOCKER_INFO_TIMEOUT" : STUB_DOCKER=hang GATE_DOCKER_INFO_TIMEOUT=2
pf_case pf-buildx "a docker build that fails (the buildx cache fault)" "buildx prune" : STUB_DOCKER=build-broken
pf_case pf-pw-lock "a browser run on the Mac with no Playwright lock" "Playwright lock" : RETND_UI_BROWSER_ALLOW_LOCAL=1 RETND_PW_LOCK="$SANDBOX/no-such-lock"

# Every refusal at once, not one per run: a dirty tree and a missing tag are
# both named by one preflight.
repo="$(new_repo pf-two)"
no_tag "$repo"
printf '// edited\n' >>"$repo/core/main.go"
RECORDER_ARGS="--preflight" run_recorder "$repo"
case "$STATUS $OUT" in
  2*"working tree is dirty"*"v* tag"*|2*"v* tag"*"working tree is dirty"*) pass "one preflight names every refusal it found" ;;
  *) fail "one preflight names every refusal it found" "$OUT" ;;
esac

# Shards that all go to MARS need no local docker, Node or gh.
repo="$(new_shard_repo pf-remote)"
RECORDER_ARGS="--preflight --shards --host mars" run_recorder "$repo" STUB_DOCKER=down STUB_GH=out STUB_NODE_VERSION=v18.0.0
expect "--preflight for shards placed on mars does not ask the local docker, node or gh" 0 "preflight: ok"
case "$OUT" in
  *"mars"*) pass "and it says what it did about the remote host" ;;
  *) fail "and it says what it did about the remote host" "$OUT" ;;
esac

repo="$(new_shard_repo pf-slice)"
printf 'static\nui-browser-1\nui-browser-2\nui-browser-selftest\n' >"$repo/scripts/release/gate-shards.txt"
git_in "$repo" add -A
git_in "$repo" commit -qm "browser slices"
git_in "$repo" update-ref refs/remotes/origin/main HEAD
RECORDER_ARGS="--preflight --shards --only ui-browser-2" run_recorder "$repo" STUB_DOCKER=down STUB_GH=out STUB_NODE_VERSION=v18.0.0
expect "--preflight for one browser slice, which runs on mars on its own, does not ask the local docker, node or gh" 0 "preflight: ok"
RECORDER_ARGS="--preflight --shards --only ui-browser-selftest" run_recorder "$repo" STUB_DOCKER=down STUB_GH=out STUB_NODE_VERSION=v18.0.0
expect "and neither does the browser self-test shard" 0 "preflight: ok"

# P0.2 the recorder lock. A second recorder while the first is mid-gate exits
# 2, names the holder, and leaves the first one's worktree where it is.
repo="$(new_repo lock-race)"
printf 'hold\n' >"$repo.verdict"
(recorder_cmd "$repo" >"$SANDBOX/lock-race.first" 2>&1) &
first=$!
for _ in $(seq 1 600); do [ -e "$repo.verdict.held" ] && break; sleep 0.1; done
if [ -e "$repo.verdict.held" ]; then
  run_recorder "$repo"
  expect "a second recorder while one is running is refused" 2 "another recorder"
  [ -d "$repo/.local-gate-worktree" ] && pass "and the first recorder's worktree is still there" \
    || fail "and the first recorder's worktree is still there" "$OUT"
  RECORDER_ARGS="--preflight" run_recorder "$repo"
  expect "--preflight says a recorder holds the lock" 2 "another recorder"
fi
: >"$repo.verdict.release"
wait "$first"
first_status=$?
[ "$first_status" -eq 0 ] && grep -q "local-gate: recorded" "$SANDBOX/lock-race.first" \
  && pass "and the first recorder finishes and records" \
  || fail "and the first recorder finishes and records" "$(cat "$SANDBOX/lock-race.first")"
[ ! -e "$repo/.git/local-gate/recorder.lock" ] && pass "and gives the lock back" \
  || fail "and gives the lock back" "$(ls -la "$repo/.git/local-gate")"

# A recorder killed with SIGKILL runs no trap. The next one finds the lock's
# holder dead on this host and boot, reclaims it, and records.
repo="$(new_repo lock-reclaim)"
# The real checkout ignores the worktree (.gitignore); this one has to be told.
printf '/.local-gate-worktree/\n' >>"$repo/.git/info/exclude"
printf 'hold\n' >"$repo.verdict"
(recorder_cmd "$repo" >"$SANDBOX/lock-reclaim.first" 2>&1) &
first=$!
for _ in $(seq 1 600); do [ -e "$repo.verdict.held" ] && break; sleep 0.1; done
# The pid the lock names is the recorder itself, whatever wrapped it.
kill -9 "$(cat "$repo/.git/local-gate/recorder.lock/pid" 2>/dev/null)" 2>/dev/null
kill -9 "$first" 2>/dev/null
wait "$first" 2>/dev/null
kill "$(cat "$repo.verdict.held" 2>/dev/null)" 2>/dev/null
sleep 0.3
printf 'ok\n' >"$repo.verdict"
run_recorder "$repo"
expect "a lock left by a recorder that was killed -9 is reclaimed" 0 "reclaiming"
case "$OUT" in
  *"local-gate: recorded"*) pass "and the run that reclaimed it records" ;;
  *) fail "and the run that reclaimed it records" "$OUT" ;;
esac

# P0.3 --status: read-only, every reason, and the header of a sharded run.
repo="$(new_shard_repo st-none)"
run_shards st-none "--status"
expect "--status before any run says the shards were not run" 0 "not run"
case "$OUT" in
  *"$(cd "$repo" && bash "$GATE_TREE" HEAD)"*) pass "and names the gate tree gate-tree.sh computes for HEAD" ;;
  *) fail "and names the gate tree gate-tree.sh computes for HEAD" "$OUT" ;;
esac
[ ! -e "$repo/.git/local-gate" ] && pass "and creates nothing under the git dir" || fail "and creates nothing under the git dir" "$(ls -R "$repo/.git/local-gate")"

repo="$(new_shard_repo st-mixed)"
run_shards st-mixed "--shards --jobs 1"
sd="$(shards_dir_of "$repo")"
rm -f "$repo/provenance/local-gate.json" "$repo/provenance/local-gate.log" "$repo/provenance/local-gate.json.sig"
printf 'edited\n' >>"$sd/static.log"
rm -f "$sd/core-a.json.sig"
before="$(dir_sum "$sd")"
run_shards st-mixed "--status"
expect "--status answers on a tree with shards" 0 "signed, reusable"
case "$OUT" in *"static"*"its log was edited after it was signed"*) pass "--status: an edited log is stale, with the reason" ;;
  *) fail "--status: an edited log is stale, with the reason" "$OUT" ;; esac
case "$OUT" in *"core-a"*"its signature does not verify"*) pass "--status: a missing signature is stale, with the reason" ;;
  *) fail "--status: a missing signature is stale, with the reason" "$OUT" ;; esac
case "$OUT" in *"e2e"*"signed, reusable"*) pass "--status: an untouched shard is reusable" ;;
  *) fail "--status: an untouched shard is reusable" "$OUT" ;; esac
[ "$(dir_sum "$sd")" = "$before" ] && pass "--status changes nothing in the shards dir" || fail "--status changes nothing in the shards dir"
[ ! -e "$repo/.local-gate-worktree" ] && [ ! -e "$repo/.git/local-gate/recorder.lock" ] \
  && pass "--status makes no worktree and takes no lock" || fail "--status makes no worktree and takes no lock"

repo="$(new_shard_repo st-other)"
run_shards st-other "--shards --jobs 1"
rm -f "$repo/provenance/local-gate.json" "$repo/provenance/local-gate.log" "$repo/provenance/local-gate.json.sig"
old_head="$(git_in "$repo" rev-parse HEAD)"
printf '// product change\n' >>"$repo/core/main.go"
git_in "$repo" commit -qam "product change"
run_shards st-other "--status"
expect "--status on a tree with nothing signed points at the tree that has" 0 "nothing is signed for this tree"
case "$OUT" in *"${old_head:0:12}"*"core/main.go"*) pass "and shows that tree's head and what changed since" ;;
  *) fail "and shows that tree's head and what changed since" "$OUT" ;; esac

repo="$(new_shard_repo st-header)"
run_shards st-header "--shards --jobs 1 --only static"
run_shards st-header "--shards --jobs 1"
case "$OUT" in *"gate tree"*"static"*"signed, reusable"*"core-a"*) pass "a sharded run opens with the gate tree and the shard table" ;;
  *) fail "a sharded run opens with the gate tree and the shard table" "$OUT" ;; esac

repo="$(new_shard_repo st-live)"
printf 'hold\n' >"$SANDBOX/stub-st-live/mode-core-a"
sd="$(shards_dir_of "$repo")"
(RECORDER_ARGS="--shards --jobs 3" recorder_cmd "$repo" RETND_GATE_SHARD_RUNNER="$STUB_RUNNER" STUB_DIR="$SANDBOX/stub-st-live" >"$SANDBOX/st-live.out" 2>&1) &
live=$!
for _ in $(seq 1 600); do grep -q "sleeping until it is released" "$sd/core-a.running.log" 2>/dev/null && break; sleep 0.1; done
grep -q "sleeping until it is released" "$sd/core-a.running.log" 2>/dev/null \
  && pass "a running shard writes its output to <shard>.running.log as it goes" \
  || fail "a running shard writes its output to <shard>.running.log as it goes" "$(ls "$sd" 2>&1)"
run_shards st-live "--status"
case "$OUT" in *"core-a"*"running"*"sleeping until it is released"*) pass "--status shows the last line of a sleeping shard" ;;
  *) fail "--status shows the last line of a sleeping shard" "$OUT" ;; esac
case "$OUT" in *"core-a"*"s ago"*) pass "and how long ago it printed it" ;;
  *) fail "and how long ago it printed it" "$OUT" ;; esac
: >"$SANDBOX/stub-st-live/release-core-a"
wait "$live" 2>/dev/null
[ ! -e "$sd/core-a.running.log" ] && pass "the running log is gone when the shard ends" \
  || fail "the running log is gone when the shard ends" "$(ls "$sd")"
[ -f "$repo/provenance/local-gate.json" ] && pass "and the record is written as before" \
  || fail "and the record is written as before" "$(cat "$SANDBOX/st-live.out")"

repo="$(new_shard_repo st-live-secret)"
printf 'hold-secret\n' >"$SANDBOX/stub-st-live-secret/mode-core-a"
sd="$(shards_dir_of "$repo")"
(RECORDER_ARGS="--shards --jobs 3" recorder_cmd "$repo" RETND_GATE_SHARD_RUNNER="$STUB_RUNNER" STUB_DIR="$SANDBOX/stub-st-live-secret" >"$SANDBOX/st-live-secret.out" 2>&1) &
live=$!
for _ in $(seq 1 600); do grep -q "the token is" "$sd/core-a.running.log" 2>/dev/null && break; sleep 0.1; done
run_shards st-live-secret "--status"
case "$OUT" in
  *ghp_*) fail "--status never prints a running line that looks like a secret" "$OUT" ;;
  *"core-a"*"running"*"withheld"*) pass "--status never prints a running line that looks like a secret" ;;
  *) fail "--status never prints a running line that looks like a secret" "$OUT" ;;
esac
: >"$SANDBOX/stub-st-live-secret/release-core-a"
wait "$live" 2>/dev/null

repo="$(new_shard_repo st-live-stale)"
sd="$(shards_dir_of "$repo")"
mkdir -p "$sd"
printf 'a line from a run that was killed\n' >"$sd/core-a.running.log"
run_shards st-live-stale "--status"
case "$OUT" in
  *"running, last output"*) fail "--status does not call the running log of a recorder that is gone running" "$OUT" ;;
  *"core-a"*"interrupted"*"a line from a run that was killed"*) pass "--status does not call the running log of a recorder that is gone running" ;;
  *) fail "--status does not call the running log of a recorder that is gone running" "$OUT" ;;
esac

new_pr_repo() {
  local repo
  repo="$(new_shard_repo "$1")"
  git init -q --bare "$SANDBOX/$1-remote.git"
  git_in "$repo" remote add origin "$SANDBOX/$1-remote.git"
  printf '%s\n' "$repo"
}
remote_branches() { git -C "$SANDBOX/$1-remote.git" for-each-ref --format='%(refname:short)'; }

repo="$(new_pr_repo pr-green)"
printf 'fail-once\n' >"$SANDBOX/stub-pr-green/mode-core-a"
rm -f "$SANDBOX/gh-calls" "$SANDBOX/gh-body"
head12="$(git_in "$repo" rev-parse HEAD | cut -c1-12)"
run_shards pr-green "--shards --jobs 1 --retry-once --open-pr --issue 1672"
expect "--open-pr after a green sharded run records and opens the PR" 0 "pull/9999"
[ "$(remote_branches pr-green)" = "gate-record/$head12" ] \
  && pass "and pushes exactly one branch, gate-record/<head12>" \
  || fail "and pushes exactly one branch, gate-record/<head12>" "$(remote_branches pr-green)"
[ "$(git -C "$SANDBOX/pr-green-remote.git" diff --name-only "$(git_in "$repo" rev-parse HEAD)" "gate-record/$head12" | sort | tr '\n' ' ')" = "provenance/local-gate.json provenance/local-gate.json.sig provenance/local-gate.log " ] \
  && pass "carrying exactly the three provenance files on top of HEAD" \
  || fail "carrying exactly the three provenance files on top of HEAD" "$(git -C "$SANDBOX/pr-green-remote.git" diff --name-only "$(git_in "$repo" rev-parse HEAD)" "gate-record/$head12")"
[ "$(grep -c '^gh pr create' "$SANDBOX/gh-calls" 2>/dev/null)" = 1 ] \
  && pass "and makes one gh pr create call" || fail "and makes one gh pr create call" "$(cat "$SANDBOX/gh-calls" 2>/dev/null)"
if grep -q -i 'merge' "$SANDBOX/gh-calls" 2>/dev/null; then fail "and never calls a merge" "$(cat "$SANDBOX/gh-calls")"; else pass "and never calls a merge"; fi
body="$(cat "$SANDBOX/gh-body" 2>/dev/null)"
case "$body" in
  *"$(cd "$repo" && bash "$GATE_TREE" HEAD)"*"static"*"core-a"*"e2e"*) pass "the body carries the gate tree and the shard table" ;;
  *) fail "the body carries the gate tree and the shard table" "$body" ;;
esac
case "$body" in
  *"TestTheSourceCapsConnections"*) pass "and every retried test by name" ;;
  *) fail "and every retried test by name" "$body" ;;
esac
case "$body" in *"Closes #1672"*) pass "and Closes #1672 because --issue was given" ;; *) fail "and Closes #1672 because --issue was given" "$body" ;; esac
case "$body" in
  *"$SANDBOX"*|*/Users/*|*/home/*|*/private/*|*/var/folders/*) fail "and names no path outside the repository" "$body" ;;
  *) pass "and names no path outside the repository" ;;
esac
[ "$(git_in "$repo" rev-parse --abbrev-ref HEAD)" = main ] && [ "$(git_in "$repo" worktree list | wc -l | tr -d ' ')" = 1 ] \
  && pass "and leaves the checkout on its own branch with no extra worktree" \
  || fail "and leaves the checkout on its own branch with no extra worktree" "$(git_in "$repo" worktree list)"

repo="$(new_pr_repo pr-plain)"
rm -f "$SANDBOX/gh-body"
run_shards pr-plain "--shards --jobs 1 --open-pr"
case "$(cat "$SANDBOX/gh-body" 2>/dev/null)" in
  *[Cc]loses*|*[Ff]ixes*|*[Rr]esolves*) fail "without --issue the body closes nothing" "$(cat "$SANDBOX/gh-body")" ;;
  *"static"*) pass "without --issue the body closes nothing" ;;
  *) fail "without --issue the body closes nothing" "no body: $(cat "$SANDBOX/gh-calls" 2>/dev/null)" ;;
esac

repo="$(new_pr_repo pr-red)"
printf 'fail\n' >"$SANDBOX/stub-pr-red/mode-core-a"
rm -f "$SANDBOX/gh-calls"
run_shards pr-red "--shards --jobs 1 --open-pr"
[ -z "$(remote_branches pr-red)" ] && ! grep -q '^gh pr' "$SANDBOX/gh-calls" 2>/dev/null \
  && pass "a red shard pushes nothing and opens no PR" || fail "a red shard pushes nothing and opens no PR" "$(remote_branches pr-red) $(cat "$SANDBOX/gh-calls" 2>/dev/null)"

repo="$(new_pr_repo pr-fail)"
run_shards pr-fail "--shards --jobs 1 --open-pr" STUB_GH_CREATE=fail
expect "a failing gh pr create is exit 1 and names the pushed branch" 1 "gate-record/"

repo="$(new_pr_repo pr-taken)"
git -C "$SANDBOX/pr-taken-remote.git" fetch -q "$repo" "HEAD:refs/heads/gate-record/$(git_in "$repo" rev-parse HEAD | cut -c1-12)"
run_shards pr-taken "--shards --jobs 1 --open-pr"
expect "a branch that already exists on origin is refused before any shard runs" 2 "gate-record/"
[ ! -e "$SANDBOX/stub-pr-taken/calls" ] && pass "and no shard ran" || fail "and no shard ran" "$(cat "$SANDBOX/stub-pr-taken/calls")"

repo="$(new_pr_repo pr-race)"
head12="$(git_in "$repo" rev-parse HEAD | cut -c1-12)"
other="$(git -C "$SANDBOX/pr-race-remote.git" -c user.name=t -c user.email=t@example.invalid commit-tree \
  "$(git -C "$SANDBOX/pr-race-remote.git" mktree </dev/null)" -m "somebody else's branch")"
printf 'git -C %q update-ref refs/heads/gate-record/%s %s\n' "$SANDBOX/pr-race-remote.git" "$head12" "$other" >"$SANDBOX/stub-pr-race/on-run"
rm -f "$SANDBOX/gh-calls"
run_shards pr-race "--shards --jobs 1 --open-pr"
expect "a branch that shows up on origin during the run is not overwritten: the push fails, exit 1" 1 "the push failed"
[ "$(git -C "$SANDBOX/pr-race-remote.git" rev-parse "refs/heads/gate-record/$head12")" = "$other" ] && ! grep -q '^gh pr' "$SANDBOX/gh-calls" 2>/dev/null \
  && pass "and origin keeps that branch as it was, and no PR is opened" \
  || fail "and origin keeps that branch as it was, and no PR is opened" "$(git -C "$SANDBOX/pr-race-remote.git" log --oneline "gate-record/$head12") $(cat "$SANDBOX/gh-calls" 2>/dev/null)"

repo="$(new_pr_repo pr-rehearse)"
rm -f "$SANDBOX/gh-calls"
run_shards pr-rehearse "--shards --rehearse --open-pr"
[ "$STATUS" = 2 ] && [ -z "$(remote_branches pr-rehearse)" ] && ! grep -q '^gh pr' "$SANDBOX/gh-calls" 2>/dev/null \
  && pass "a rehearsal never opens a record PR" || fail "a rehearsal never opens a record PR" "$STATUS $OUT"

repo="$(new_pr_repo pr-opts)"
run_shards pr-opts "--shards --issue 12"
expect "--issue without --open-pr is refused" 2 "--issue only means something with --open-pr"
run_shards pr-opts "--shards --open-pr --issue abc"
expect "--issue takes a number" 2 "--issue takes an issue number"
run_shards pr-opts "--serial --open-pr"
expect "--open-pr is for a sharded run" 2 "--open-pr only means something with --shards"
STUB_CI_DOCKER="$SANDBOX/stub-ci-docker.sh"
cat >"$STUB_CI_DOCKER" <<'STUB'
#!/usr/bin/env bash
echo "ci-docker $* scope=${CI_DOCKER_CACHE_SCOPE:-unset}" >>"$STUB_DIR/events"
case "${3:-}" in
  --cache-snapshot)
    [ "${STUB_CACHE_SNAPSHOT:-ok}" = ok ] || { echo "ssh: connect to host failed" >&2; exit 1; }
    printf 'image retnd-ci:stub-u1\n' >"$4" ;;
  --cache-remove-new)
    for p in "$STUB_DIR"/pid-*; do
      [ -f "$p" ] && kill -0 "$(cat "$p")" 2>/dev/null && echo "cleanup while ${p##*/pid-} still runs" >>"$STUB_DIR/events"
    done
    [ "${STUB_CACHE_REMOVE:-ok}" = ok ] || { echo "ci-docker: could not remove retnd-ci:stub-u1" >&2; exit 1; } ;;
esac
exit 0
STUB
chmod +x "$STUB_CI_DOCKER"
new_cache_repo() {
  local repo
  repo="$(new_shard_repo "$1")"
  printf 'host mars t-mars slots=2\nhost mac - slots=1\nshard static light mars est_min=1\nshard core-a light mars est_min=1\nshard e2e light mars est_min=1\n' \
    >"$repo/scripts/release/gate-hosts.txt"
  git_in "$repo" add -A
  git_in "$repo" commit -qm "host table"
  git_in "$repo" update-ref refs/remotes/origin/main HEAD
  printf '%s\n' "$repo"
}
events_of() { cat "$SANDBOX/stub-$1/events" 2>/dev/null; }
event_line() { grep -n -e "$2" "$SANDBOX/stub-$1/events" 2>/dev/null | cut -d: -f1 | sed -n "${3:-1}p"; }

repo="$(new_cache_repo kc-green)"
run_shards kc-green "--shards --jobs 3" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "a sharded run over a remote host records" 0 "local-gate: recorded"
[ "$(events_of kc-green | grep -c -e '--cache-snapshot')" = 1 ] && grep -q 'ci-docker --host t-mars --cache-snapshot' <<<"$(events_of kc-green)" \
  && pass "the recorder snapshots each remote host once, before the first shard" \
  || fail "the recorder snapshots each remote host once, before the first shard" "$(events_of kc-green)"
[ "$(events_of kc-green | grep -c 'run .* keep=1')" = 3 ] \
  && pass "every shard runs with CI_DOCKER_KEEP_CACHE=1" || fail "every shard runs with CI_DOCKER_KEEP_CACHE=1" "$(events_of kc-green)"
[ "$(events_of kc-green | grep -c -e '--cache-remove-new')" = 1 ] \
  && [ "$(event_line kc-green '--cache-remove-new')" -gt "$(event_line kc-green 'run ' 3)" ] \
  && [ "$(event_line kc-green '--cache-snapshot')" -lt "$(event_line kc-green 'run ' 1)" ] \
  && pass "and one cleanup per host runs after the last of them" \
  || fail "and one cleanup per host runs after the last of them" "$(events_of kc-green)"
scopes="$(events_of kc-green | sed -n 's/.* scope=\([^ ]*\)$/\1/p' | sort -u)"
[ "$(printf '%s\n' "$scopes" | wc -l | tr -d ' ')" = 1 ] && [ "$(events_of kc-green | grep -c ' scope=')" = 5 ] \
  && case "$scopes" in rec-*) true ;; *) false ;; esac \
  && pass "the snapshot, every shard and the cleanup share one scope named for this run" \
  || fail "the snapshot, every shard and the cleanup share one scope named for this run" "$(events_of kc-green)"

repo="$(new_cache_repo kc-red)"
printf 'fail\n' >"$SANDBOX/stub-kc-red/mode-core-a"
run_shards kc-red "--shards --jobs 1" CI_DOCKER_SH="$STUB_CI_DOCKER"
[ "$STATUS" != 0 ] && [ "$(events_of kc-red | grep -c -e '--cache-remove-new')" = 1 ] \
  && pass "a run with a failed shard still cleans up the host" || fail "a run with a failed shard still cleans up the host" "$STATUS $(events_of kc-red)"

repo="$(new_cache_repo kc-term)"
printf 'hold\n' >"$SANDBOX/stub-kc-term/mode-core-a"
(RECORDER_ARGS="--shards --jobs 3" recorder_cmd "$repo" RETND_GATE_SHARD_RUNNER="$STUB_RUNNER" STUB_DIR="$SANDBOX/stub-kc-term" CI_DOCKER_SH="$STUB_CI_DOCKER" >"$SANDBOX/kc-term.out" 2>&1) &
term=$!
for _ in $(seq 1 600); do grep -q 'run core-a' <<<"$(events_of kc-term)" && break; sleep 0.1; done
kill -TERM "$term" 2>/dev/null
for _ in $(seq 1 150); do kill -0 "$term" 2>/dev/null || break; sleep 0.1; done
: >"$SANDBOX/stub-kc-term/release-core-a"
wait "$term" 2>/dev/null
term_status=$?
[ "$(events_of kc-term | grep -c -e '--cache-remove-new')" = 1 ] && [ "$term_status" = 143 ] \
  && pass "a recorder stopped with TERM mid-shard still cleans up the host, and exits 143" \
  || fail "a recorder stopped with TERM mid-shard still cleans up the host, and exits 143" "status $term_status $(events_of kc-term) $(cat "$SANDBOX/kc-term.out")"
if grep -q 'still runs' <<<"$(events_of kc-term)"; then
  fail "and the shard's process tree is stopped before the host is cleaned up" "$(events_of kc-term)"
else
  pass "and the shard's process tree is stopped before the host is cleaned up"
fi
[ ! -e "$repo/.local-gate-worktree" ] && [ ! -e "$repo/.git/local-gate/recorder.lock" ] \
  && pass "and leaves no worktree and no lock" || fail "and leaves no worktree and no lock" "$(ls -a "$repo")"

repo="$(new_cache_repo kc-clean-fails)"
run_shards kc-clean-fails "--shards --jobs 3" CI_DOCKER_SH="$STUB_CI_DOCKER" STUB_CACHE_REMOVE=fail
case "$OUT" in *"CLEANUP FAILED on t-mars"*) pass "a cleanup that fails is said loudly, naming the host" ;;
  *) fail "a cleanup that fails is said loudly, naming the host" "$OUT" ;; esac
case "$OUT" in *"CI_DOCKER_CACHE_SCOPE=rec-"*"--cache-remove-new"*) pass "and the command it prints carries the run's scope" ;;
  *) fail "and the command it prints carries the run's scope" "$OUT" ;; esac

repo="$(new_cache_repo kc-snap-fails)"
run_shards kc-snap-fails "--shards --jobs 3" CI_DOCKER_SH="$STUB_CI_DOCKER" STUB_CACHE_SNAPSHOT=fail
[ "$STATUS" = 0 ] && [ "$(events_of kc-snap-fails | grep -c 'run .* keep=unset')" = 3 ] && [ "$(events_of kc-snap-fails | grep -c -e '--cache-remove-new')" = 0 ] \
  && pass "a host that cannot be snapshotted keeps nothing: the shards clean up after themselves as before" \
  || fail "a host that cannot be snapshotted keeps nothing" "$STATUS $(events_of kc-snap-fails)"

repo="$(new_shard_repo kc-none)"
run_shards kc-none "--shards --jobs 3" CI_DOCKER_SH="$STUB_CI_DOCKER"
[ "$(events_of kc-none | grep -c 'ci-docker')" = 0 ] && [ "$(events_of kc-none | grep -c 'keep=unset')" = 3 ] \
  && pass "a tree with no host table keeps nothing and calls no ci-docker" || fail "a tree with no host table keeps nothing" "$(events_of kc-none)"

# P0.4 the JS workspaces in a sharded run's worktree, for shards on the Mac.
repo="$(new_shard_repo sh-js)"
mkdir -p "$repo/ui/shared"
printf '{"name": "x"}\n' >"$repo/ui/shared/package.json"
printf '{"lockfileVersion": 3}\n' >"$repo/ui/shared/package-lock.json"
git_in "$repo" add -A && git_in "$repo" commit -qm "a JS workspace"
git_in "$repo" update-ref refs/remotes/origin/main HEAD
: >"$SANDBOX/stub-sh-js/needs-js"
rm -f "$SANDBOX/npm-calls"
run_shards sh-js "--shards --jobs 1"
expect "a sharded run on the Mac installs the JS workspaces in its worktree first" 0 "local-gate: recorded"
grep -q "npm ci" "$SANDBOX/npm-calls" 2>/dev/null && pass "with npm ci, from the committed lockfile" \
  || fail "with npm ci, from the committed lockfile" "$(cat "$SANDBOX/npm-calls" 2>/dev/null)"
repo="$(new_shard_repo sh-js-remote)"
mkdir -p "$repo/ui/shared"
printf '{"name": "x"}\n' >"$repo/ui/shared/package.json"
git_in "$repo" add -A && git_in "$repo" commit -qm "a JS workspace"
git_in "$repo" update-ref refs/remotes/origin/main HEAD
rm -f "$SANDBOX/npm-calls"
run_shards sh-js-remote "--shards --jobs 1 --host mars"
[ ! -e "$SANDBOX/npm-calls" ] && pass "a sharded run that ships every shard to mars installs nothing on the Mac" \
  || fail "a sharded run that ships every shard to mars installs nothing on the Mac" "$(cat "$SANDBOX/npm-calls")"
new_place_repo() {
  local repo
  repo="$(new_shard_repo "$1")"
  printf 'host mars t-mars slots=2\nhost nas t-nas slots=1\nhost mac - slots=1\nshard static light nas,mars est_min=1\nshard core-a light nas,mars est_min=1\nshard e2e light mars,nas est_min=1\n' \
    >"$repo/scripts/release/gate-hosts.txt"
  git_in "$repo" add -A
  git_in "$repo" commit -qm "host table"
  git_in "$repo" update-ref refs/remotes/origin/main HEAD
  printf '%s\n' "$repo"
}
placed_on() { sed -n "s/^$2 //p" "$SANDBOX/stub-$1/calls" 2>/dev/null | tr '\n' ' ' | sed 's/ $//'; }
snapshots_of() { events_of "$1" | sed -n 's/^ci-docker --host \([^ ]*\) --cache-snapshot.*/\1/p' | sort | tr '\n' ' ' | sed 's/ $//'; }

repo="$(new_place_repo pl-control)"
run_shards pl-control "--shards --jobs 1" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "a sharded run with no placement option follows the host table" 0 "local-gate: recorded"
[ "$(placed_on pl-control static)" = nas ] && [ "$(placed_on pl-control core-a)" = nas ] && [ "$(placed_on pl-control e2e)" = mars ] \
  && pass "and static and core-a go to the nas, e2e to mars" \
  || fail "and static and core-a go to the nas, e2e to mars" "$(cat "$SANDBOX/stub-pl-control/calls" 2>/dev/null)"

repo="$(new_place_repo pl-drain)"
run_shards pl-drain "--shards --jobs 1 --drain nas" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "--drain nas is passed through and the run records" 0 "local-gate: recorded"
[ "$(placed_on pl-drain static)" = mars ] && [ "$(placed_on pl-drain core-a)" = mars ] && [ "$(placed_on pl-drain e2e)" = mars ] \
  && pass "every shard ran on mars, none on the nas" \
  || fail "every shard ran on mars, none on the nas" "$(cat "$SANDBOX/stub-pl-drain/calls" 2>/dev/null)"
[ "$(snapshots_of pl-drain)" = t-mars ] \
  && pass "and only mars is snapshotted and cleaned: the drained host is never touched" \
  || fail "and only mars is snapshotted and cleaned: the drained host is never touched" "$(events_of pl-drain)"

repo="$(new_place_repo pl-place)"
run_shards pl-place "--shards --jobs 1 --place static=mars --place e2e=nas" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "--place is repeatable and is passed through" 0 "local-gate: recorded"
[ "$(placed_on pl-place static)" = mars ] && [ "$(placed_on pl-place core-a)" = nas ] && [ "$(placed_on pl-place e2e)" = nas ] \
  && pass "each placed shard runs where it was put, the rest follow the table" \
  || fail "each placed shard runs where it was put, the rest follow the table" "$(cat "$SANDBOX/stub-pl-place/calls" 2>/dev/null)"

repo="$(new_place_repo pl-hosts)"
run_shards pl-hosts "--shards --jobs 1 --hosts nas" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "--hosts is passed through" 0 "local-gate: recorded"
[ "$(placed_on pl-hosts static)" = nas ] && [ "$(placed_on pl-hosts core-a)" = nas ] && [ "$(placed_on pl-hosts e2e)" = nas ] \
  && pass "every shard ran on the one host named" \
  || fail "every shard ran on the one host named" "$(cat "$SANDBOX/stub-pl-hosts/calls" 2>/dev/null)"
[ "$(snapshots_of pl-hosts)" = t-nas ] \
  && pass "and only that host is snapshotted" \
  || fail "and only that host is snapshotted" "$(events_of pl-hosts)"

repo="$(new_place_repo pl-table)"
printf 'host mars t-mars slots=2\nhost nas t-nas slots=1\nshard static light mars est_min=1\nshard core-a light mars est_min=1\nshard e2e light mars est_min=1\n' \
  >"$SANDBOX/alt-hosts.txt"
run_shards pl-table "--shards --jobs 1 --hosts-table $SANDBOX/alt-hosts.txt" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "--hosts-table is passed through" 0 "local-gate: recorded"
[ "$(placed_on pl-table static)" = mars ] && [ "$(placed_on pl-table core-a)" = mars ] \
  && pass "and the shards follow that table instead of the committed one" \
  || fail "and the shards follow that table instead of the committed one" "$(cat "$SANDBOX/stub-pl-table/calls" 2>/dev/null)"

repo="$(new_place_repo pl-none)"
run_shards pl-none "--shards --jobs 1 --drain nas --drain mars" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "draining every host a shard may use is refused" 2 "no host is left"
[ ! -e "$SANDBOX/stub-pl-none/calls" ] && no_record "and no shard ran and nothing is written" "$repo" \
  || fail "and no shard ran and nothing is written" "$(cat "$SANDBOX/stub-pl-none/calls" 2>/dev/null)"
run_shards pl-none "--shards --jobs 1 --drain mercury" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "draining mercury is refused by the scheduler's own rule" 2 "mercury"
run_shards pl-none "--shards --jobs 1 --place nosuch=mars" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "--place for a shard the manifest does not have is refused" 2 "nosuch"
for opt in --drain --place --hosts --hosts-table; do
  run_shards pl-none "--shards $opt" CI_DOCKER_SH="$STUB_CI_DOCKER"
  expect "$opt without a value is refused" 2 "$opt needs a value"
done
for opt in "--drain nas" "--place static=mars" "--hosts mars" "--hosts-table x"; do
  run_shards pl-none "$opt" CI_DOCKER_SH="$STUB_CI_DOCKER"
  expect "${opt%% *} without --shards is refused" 2 "only mean something with --shards"
done
run_shards pl-none "--status --shards --drain nas" CI_DOCKER_SH="$STUB_CI_DOCKER"
expect "--status takes no placement option" 2 "--status takes no other option"

repo="$(new_shard_repo pl-pf)"
printf 'static\nui-browser-1\nui-browser-2\n' >"$repo/scripts/release/gate-shards.txt"
git_in "$repo" add -A
git_in "$repo" commit -qm "browser slices"
git_in "$repo" update-ref refs/remotes/origin/main HEAD
RECORDER_ARGS="--preflight --shards" run_recorder "$repo"
case "$OUT" in
  *"mars: "*) pass "--preflight on a sharded run probes mars" ;;
  *) fail "--preflight on a sharded run probes mars" "$OUT" ;;
esac
RECORDER_ARGS="--preflight --shards --drain mars" run_recorder "$repo"
expect "--preflight with a placement option and no host table is refused, as the run would be" 2 "gate-hosts.txt"

probed() { sort -u "$SANDBOX/ssh-probes" 2>/dev/null | tr '\n' ' ' | sed 's/ $//'; }
repo="$(new_place_repo pl-pf-hosts)"
rm -f "$SANDBOX/ssh-probes"
RECORDER_ARGS="--preflight --shards --hosts nas" run_recorder "$repo"
expect "--preflight --hosts nas passes" 0 "preflight: ok"
[ "$(probed)" = t-nas ] && pass "and it probes the nas, where every shard goes, and nothing else" \
  || fail "and it probes the nas, where every shard goes, and nothing else" "[$(probed)] $OUT"
rm -f "$SANDBOX/ssh-probes"
RECORDER_ARGS="--preflight --shards --drain nas" run_recorder "$repo"
expect "--preflight --drain nas passes" 0 "preflight: ok"
[ "$(probed)" = t-mars ] && pass "and it probes mars and not the drained nas" \
  || fail "and it probes mars and not the drained nas" "[$(probed)] $OUT"
RECORDER_ARGS="--preflight --shards --hosts nas" run_recorder "$repo" STUB_GH=out STUB_NODE_VERSION=v18.0.0
expect "shards that all go to the nas need no local node or gh, whatever flag put them there" 0 "preflight: ok"
RECORDER_ARGS="--preflight --shards --drain mercury" run_recorder "$repo"
expect "--preflight refuses a drain the run would refuse" 2 "mercury"
RECORDER_ARGS="--preflight --shards --drain nas --drain mars" run_recorder "$repo"
expect "--preflight refuses a placement that leaves a shard no host" 2 "no host is left"
RECORDER_ARGS="--preflight --shards --place nosuch=mars" run_recorder "$repo"
expect "--preflight refuses a --place for a shard that is not in the manifest" 2 "nosuch"
printf 'host mars t-mars-b slots=2\nhost nas t-nas-b slots=1\nshard static light nas est_min=1\nshard core-a light nas est_min=1\nshard e2e light nas est_min=1\n' \
  >"$SANDBOX/alt-probe-hosts.txt"
rm -f "$SANDBOX/ssh-probes"
RECORDER_ARGS="--preflight --shards --hosts-table $SANDBOX/alt-probe-hosts.txt" run_recorder "$repo"
expect "--preflight --hosts-table passes" 0 "preflight: ok"
[ "$(probed)" = t-nas-b ] && pass "and it probes the hosts of that table" \
  || fail "and it probes the hosts of that table" "[$(probed)] $OUT"

unset RECORDER_ARGS

echo
if [ "$failures" -gt 0 ]; then
  echo "==> local-gate recorder: FAILED (${failures} failing assertion(s) of ${checks})" >&2
  exit 1
fi
echo "==> local-gate recorder: ok (${checks} checks)"
