#!/usr/bin/env bash
# The fast tier of the gate (#1361).
#
#   scripts/ci-fast.sh                    # the staged paths (what pre-commit runs)
#   scripts/ci-fast.sh --base <rev>       # everything changed since <rev>...HEAD
#   scripts/ci-fast.sh --paths-from FILE  # a list of paths, one per line
#   scripts/ci-fast.sh --root DIR         # run in another checkout of the repository
#
# scripts/ci-local.sh is the full gate: the Docker crash matrix, the
# cross-compiles, the -race suites, the browser lane. It takes the better
# part of an hour, so on every commit it got bypassed, and all 28 PRs of
# EPIC N and EPIC T reached main carrying `Local-Gate: unverified` (#1361).
# This is the tier that is small enough to leave switched on. It runs what
# the change can have broken and nothing else:
#
#   always        the mutation-anchor check and the /api/v1 contract drift
#                 check (seconds each, and the two that would have caught
#                 both headline breaks on main)
#   gate files    a change to scripts/ci-local.sh, its serial golden or the
#                 list of steps the golden leaves out runs the static check
#                 that every step has its golden line and the reverse
#                 (scripts/tests/serial-steps-golden.test.sh, a second, #1642)
#   Go test files the former-name scan (scripts/rename/check-no-former-name.sh)
#                 on any commit that touches a *_test.go (#1618); it reads the
#                 staged blobs, not the working tree (#1622)
#   Go files      gofmt on the changed files, then go vet, golangci-lint
#                 and go test on the packages those files live in, per
#                 module. Nothing downstream of them is rebuilt. A
#                 go.mod/go.sum change vets the whole module and ledgers the
#                 rest, because a dependency bump can break any package
#   conformance   docs/conformance/ or an EPIC spec staged runs the compat
#                 package that reads them (core/tests/compat)
#   shell, python bash -n (and shellcheck, when it is installed) on changed
#                 shell, ruff on changed Python under scripts/, and mypy --strict
#                 on the changed files of the typed subset (#1647)
#   JS            only when a path under ui/shared or apps/common/tests is
#                 staged, and then only that workspace (typecheck, eslint,
#                 and for ui/shared its vitest suite). A fresh worktree with
#                 no node_modules therefore does not block a Go-only or
#                 docs-only commit; a JS commit in one is refused with the
#                 command that fixes it, as the full gate does (#160)
#
# It does NOT run, and the full gate on the release PR still does: the
# whole-module suites, -race, the cross-compiles, the production builds, the
# browser and two-machine lanes, the repository-structure proofs and the
# gate's own self-test. A fast run passing is therefore not merge evidence
# for a release, and the commit it gates is stamped `Local-Gate: fast`, never
# left unstamped (.husky/prepare-commit-msg).
#
# It exports CI_LOCAL_TIER=fast, which core/tests/compat reads to stand down
# the one test that asks GitHub for live issue state. That one belongs to the
# full run (docs/reference/local-gate.md, "Tiers").
#
# The verdicts are the full gate's, from the same library: exit 0 for
# "ci-local: ok", 3 for "ci-local: INCOMPLETE" (something that applied could
# not run: no golangci-lint, a Docker suite with no daemon, a skipped JS
# workspace), 1 for "ci-local: FAILED".
#
# CI_LOCAL_FAST_JS_INSTALL=1 installs an uninstalled JS workspace that a
# staged path needs, instead of refusing. scripts/merge-gate.sh sets it,
# because its worktree is always fresh.
#
# THE QUEUE (#1544). This clone has dozens of worktrees and every one runs
# this hook, so a few commits landing together used to be a few go vet,
# golangci-lint and go test builds on the same cores at once (the Mac sat at
# a 1-minute load of 40 to 137). The Go and JS sections now take turns: a
# run first waits while the 1-minute load is above the core count (at most
# CI_FAST_LOAD_WAIT seconds, default 600, then it goes ahead anyway), then
# takes ci-fast.lock in the git common dir, which every worktree shares, and
# runs those sections under nice 10 with GOMAXPROCS=4 (unless the caller set
# one) and go test -p 2. A second run says who it waits for. To see who
# holds it: readlink "$(git rev-parse --git-common-dir)/ci-fast.lock", and
# the pid and worktree are in the directory it points at. The lock is the
# gate library's gate_lock_acquire under the name ci-fast
# (scripts/lib/ci-local-gate.sh), so an hour-long full gate never blocks a
# commit. A wait past CI_FAST_LOCK_TIMEOUT (default 1800) goes ahead without
# the lock, out loud: a hook that can wait forever is a hook people
# --no-verify. CI_FAST_POLL (default 1) is the seconds between attempts. The
# always-steps above the Go section take seconds and stay outside it, and so
# does the wait for the full gate's Docker lock before a Docker-backed go
# test: the run gives the fast lock back, takes the Docker lock, then takes
# the fast lock again (the order is always Docker, then fast; #1560).
# CI_FAST_LOCK=0 turns off the lock and the load wait, for a place with one
# run by construction.
#
# Every step runs under the gate library's stall watchdog (#1540, #1561): no
# output for RETND_GATE_STALL_MIN minutes (default 10), or a step past
# RETND_GATE_STEP_CAP_MIN (default 30 here), stops it and everything under
# it and ends the run "ci-local: FAILED (STALLED: <step>, <why>)". 0 turns a
# limit off. GATE_STALL_GRACE (default 10) is the seconds between the TERM
# and the KILL. CI_FAST_STALL_MIN, CI_FAST_CAP_MIN and CI_FAST_KILL_GRACE are
# still read as aliases of those three for one more release; when both
# are set the library's name wins. The Go steps are quiet by nature (go vet
# and golangci-lint print nothing until they finish, go test nothing until a
# package does), so their quiet limit has a floor: 20 minutes for vet and
# lint, and for go test 2 minutes past its own -timeout (22, 47 for the
# Docker-backed packages, whose cap is at least 50, and 17 for tests/dockercli,
# which runs under 15 minutes because its image sweep needs a package timeout
# shorter than the 30 minute cutoff), so a real hang ends in
# Go's timeout panic with its goroutine dump instead of a kill.
set -e

mode=staged
base=""
paths_file=""
root_arg=""
while [ $# -gt 0 ]; do
  case "$1" in
    --staged) mode=staged ;;
    --base)
      [ $# -ge 2 ] || { echo "ci-fast: --base needs a revision" >&2; exit 2; }
      mode=base
      base="$2"
      shift
      ;;
    --paths-from)
      [ $# -ge 2 ] || { echo "ci-fast: --paths-from needs a file" >&2; exit 2; }
      mode=list
      paths_file="$2"
      shift
      ;;
    --root)
      [ $# -ge 2 ] || { echo "ci-fast: --root needs a directory" >&2; exit 2; }
      root_arg="$2"
      shift
      ;;
    -h | --help)
      sed -n '2,/^set -e$/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      echo "ci-fast: unknown argument [$1]. See --help." >&2
      exit 2
      ;;
  esac
  shift
done

here="$(cd "$(dirname "$0")" && pwd)"

# The index being committed (#1554). In a hook git points GIT_INDEX_FILE at
# it, and on a pathspec commit (git commit -- <paths>, which is what the
# shared commit helper runs) that is a temporary index holding exactly the
# commit, while the real index holds none of an unstaged path. Reading the
# real index scoped such a commit to 0 paths and checked nothing. So it is
# kept here, absolute, before any cd, and used for the staged list alone;
# the variable itself is still unset below, so no go test or npm run under
# this script can write into the commit's index.
commit_index=""
case "${GIT_INDEX_FILE:-}" in
  "") ;;
  /*) commit_index="$GIT_INDEX_FILE" ;;
  *) commit_index="$(pwd)/$GIT_INDEX_FILE" ;;
esac

if [ -n "$root_arg" ]; then
  cd "$root_arg"
fi

# A hook's git environment points at the commit in progress, and every git
# call below has to resolve the repository fresh (see scripts/ci-local.sh).
unset GIT_INDEX_FILE GIT_DIR GIT_WORK_TREE GIT_OBJECT_DIRECTORY GIT_COMMON_DIR GIT_PREFIX

# The same PATH rule as the full gate (#1442): Homebrew is appended when the
# caller's PATH doesn't have it, never moved ahead of what the caller set.
case ":$PATH:" in
  *:/opt/homebrew/bin:*) ;;
  *) PATH="$PATH:/opt/homebrew/bin" ;;
esac
export PATH
if [ -n "${GOLANGCI_LINT_DIR:-}" ]; then
  export PATH="$GOLANGCI_LINT_DIR:$PATH"
fi

export CI_LOCAL_TIER=fast
# shellcheck disable=SC2034  # read by gate_lint in the sourced lib below
REPO_ROOT="$(pwd)"

RETND_GATE_STALL_MIN="${RETND_GATE_STALL_MIN:-${CI_FAST_STALL_MIN:-10}}"
RETND_GATE_STEP_CAP_MIN="${RETND_GATE_STEP_CAP_MIN:-${CI_FAST_CAP_MIN:-30}}"
GATE_STALL_GRACE="${GATE_STALL_GRACE:-${CI_FAST_KILL_GRACE:-10}}"
# shellcheck disable=SC2034  # read by gate_watchdog_start in the sourced lib below
GATE_WD_EXPLICIT_LIMITS=1

# shellcheck source=scripts/lib/ci-local-gate.sh
. "$here/lib/ci-local-gate.sh"

CI_FAST_LOAD_WAIT="${CI_FAST_LOAD_WAIT:-600}"
CI_FAST_LOAD_POLL="${CI_FAST_LOAD_POLL:-10}"
CI_FAST_LOCK_TIMEOUT="${CI_FAST_LOCK_TIMEOUT:-1800}"
CI_FAST_POLL="${CI_FAST_POLL:-1}"

fast_queued=0

fast_min_at_least() {
  awk -v v="$1" -v f="$2" 'BEGIN { if (v + 0 == 0 || v + 0 >= f + 0) print v; else print f }'
}

fast_load1() {
  fl1="$(sysctl -n vm.loadavg 2>/dev/null | tr -d '{}' | awk '{ print $1 }' || true)"
  if [ -z "$fl1" ] && [ -r /proc/loadavg ]; then
    fl1="$(cut -d' ' -f1 /proc/loadavg)"
  fi
  echo "$fl1"
}

fast_ncpu() {
  sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4
}

fast_wait_for_load() {
  [ "$2" -gt 0 ] || return 0
  fwl_began="$(date +%s)"
  fwl_said=-60
  while :; do
    fwl_load="$(fast_load1)"
    [ -n "$fwl_load" ] || return 0
    if ! awk -v l="$fwl_load" -v m="$1" 'BEGIN { exit !(l > m) }'; then
      return 0
    fi
    fwl_waited=$(( $(date +%s) - fwl_began ))
    if [ "$fwl_waited" -ge "$2" ]; then
      echo "==> ci-fast: the 1-minute load is still $fwl_load (over $1) after ${fwl_waited}s; going ahead anyway. CI_FAST_LOAD_WAIT=<seconds> changes the wait."
      return 0
    fi
    if [ $(( fwl_waited - fwl_said )) -ge 60 ]; then
      fwl_said="$fwl_waited"
      echo "==> ci-fast: waiting for the load to come down: 1-minute load $fwl_load on $1 cores, waited ${fwl_waited}s of at most ${2}s (#1544)"
    fi
    sleep "$CI_FAST_LOAD_POLL"
  done
}

fast_take_lock() {
  gate_lock_acquire ci-fast --timeout "$CI_FAST_LOCK_TIMEOUT" --poll "$CI_FAST_POLL" --say-every 60 \
    --knob CI_FAST_LOCK_TIMEOUT --why "one worktree's fast tier runs at a time (#1544)" --proceed-unlocked
}

fast_enter_queue() {
  [ "$fast_queued" = 0 ] || return 0
  fast_queued=1
  GOMAXPROCS="${GOMAXPROCS:-4}"
  export GOMAXPROCS
  renice 10 -p "$$" >/dev/null 2>&1 || true
  if [ "${CI_FAST_LOCK:-1}" = 0 ]; then
    echo "==> ci-fast lock: off (CI_FAST_LOCK=0), so no queue and no load wait; still nice 10, GOMAXPROCS=$GOMAXPROCS and go test -p 2"
    return 0
  fi
  gate_watchdog_pause "ci-fast queue"
  fast_wait_for_load "$(fast_ncpu)" "$CI_FAST_LOAD_WAIT"
  fast_take_lock
}

fast_docker_step() {
  fds_gave_back=0
  if gate_lock_is_held ci-fast; then
    gate_lock_release ci-fast
    echo "==> ci-fast lock: given back while this run waits for the full gate's Docker lock (#1560)"
    fds_gave_back=1
  fi
  gate_announce "$1"
  gate_watchdog_pause "$1"
  gate_lock_acquire ci-local
  [ "$fds_gave_back" = 0 ] || fast_take_lock
  gate_watchdog_step "$@"
  gate_recheck_docker "$1"
}

gate_install_traps
gate_watchdog_arm || exit 2
fast_stall_min="$RETND_GATE_STALL_MIN"
fast_cap_min="$RETND_GATE_STEP_CAP_MIN"

# The changed paths, newline separated. A path with a newline in it splits
# here, which can only make the sweep look at a file that is not there.
case "$mode" in
  staged)
    if [ -n "$commit_index" ]; then
      changed="$(GIT_INDEX_FILE="$commit_index" git diff --cached --name-only -z --no-renames --diff-filter=ACMRTD | tr '\0' '\n')"
    else
      changed="$(git diff --cached --name-only -z --no-renames --diff-filter=ACMRTD | tr '\0' '\n')"
    fi
    ;;
  base) changed="$(git diff --name-only -z --no-renames "$base...HEAD" | tr '\0' '\n')" ;;
  list) changed="$(cat "$paths_file")" ;;
esac

has() { printf '%s\n' "$changed" | grep -Eq "$1"; }

count="$(printf '%s\n' "$changed" | grep -c . || true)"
echo "==> ci-fast: the fast tier, scoped to $count changed path(s) ($mode). The full gate is scripts/ci-local.sh."

# ---------------------------------------------------------------- always

gate_step "mutation anchors in the compat, conformance and race selftests still match the tree (#458)"
bash scripts/selftest/check-anchors.sh

gate_step "/api/v1 bindings match the contract, and no implementation type leaks (#166)"
bash scripts/api/check-contract-drift.sh

# The brand guard (#1618). core/tests/brandguard only ran when a commit
# touched its own package, and the red-tests route (.husky/pre-commit) skips
# the tier, so a test file with the former name in it reached main through a
# red commit that no later commit re-checked. Any commit that touches a Go
# test file now runs the tree-wide scan (scripts/rename/check-no-former-name.sh,
# git grep over tracked files, no Go toolchain, about a second). It is not
# scoped to the staged files: the name in a file nobody touched is the same
# failure, and the scan is cheaper than working out which files it owns. It
# reads the index (git grep --cached, #1622), so it judges what is staged, not
# whatever the working tree happens to hold.
if has '_test\.go$'; then
  gate_step "no test file spells the former name (#1618)"
  # GIT_INDEX_FILE was unset above, and in a hook `commit -a` and
  # `commit -- <paths>` commit from a temporary index: without it
  # `git grep --cached` reads the real index, which still has the old blob.
  if [ -n "$commit_index" ]; then
    GIT_INDEX_FILE="$commit_index" bash scripts/rename/check-no-former-name.sh
  else
    bash scripts/rename/check-no-former-name.sh
  fi
fi

# The serial golden (#1642). W4 of the gate self-test compares a full serial
# run's headings with scripts/tests/testdata/ci-local-serial-steps.txt, and
# only the full gate runs it, so a step added without its golden line (#1631)
# passed the hook and turned main red. The same comparison, static and about a
# second, on any change to the gate or the two files it is checked against.
if has '^scripts/ci-local\.sh$|^scripts/tests/testdata/ci-local-serial-steps\.txt$|^scripts/tests/testdata/ci-local-steps-not-in-golden\.txt$'; then
  gate_step "every step of ci-local.sh has its serial golden line, and the reverse (#1642)"
  bash scripts/tests/serial-steps-golden.test.sh
fi

# --------------------------------------------------------------- formatting

gofiles=""
while IFS= read -r f; do
  if [ -n "$f" ] && [ -f "$f" ]; then
    case "$f" in *.go) gofiles="$gofiles $f" ;; esac
  fi
done <<EOF
$changed
EOF
if [ -n "$gofiles" ]; then
  gate_step "changed Go files are gofmt-clean"
  # shellcheck disable=SC2086
  unformatted="$(gofmt -l $gofiles)"
  if [ -n "$unformatted" ]; then
    echo "==> gofmt would change:" >&2
    printf '%s\n' "$unformatted" >&2
    exit 1
  fi
fi

# ------------------------------------------------------------ shell, python

shfiles=""
pyfiles=""
typedfiles=""
while IFS= read -r f; do
  if [ -n "$f" ] && [ -f "$f" ]; then
    case "$f" in
      .husky/*) sh -n "$f" ;;
      *.sh) shfiles="$shfiles $f" ;;
      scripts/*.py) pyfiles="$pyfiles $f" ;;
    esac
    # The typed subset is the one scripts/ci-local.sh names for mypy.
    case "$f" in
      scripts/bdtools/*.py | scripts/deploy/*.py | scripts/install/embed_compose.py) typedfiles="$typedfiles $f" ;;
    esac
  fi
done <<EOF
$changed
EOF
if [ -n "$shfiles" ]; then
  gate_step "changed shell scripts parse (bash -n, and shellcheck where it is installed)"
  for f in $shfiles; do
    bash -n "$f"
  done
  if command -v shellcheck >/dev/null 2>&1; then
    # shellcheck disable=SC2086
    shellcheck -S warning $shfiles
  fi
fi
if [ -n "$pyfiles" ]; then
  gate_step "changed Python under scripts/ passes ruff (#672)"
  if command -v ruff >/dev/null 2>&1; then
    # shellcheck disable=SC2086
    ruff check --config scripts/bdtools/pyproject.toml $pyfiles
  else
    gate_note_skip "ruff over the changed Python (#672): ruff is not on PATH. Install it (pipx install ruff) and re-run."
  fi
fi

if [ -n "$typedfiles" ]; then
  gate_step "changed typed Python passes mypy --strict (#1647)"
  if command -v mypy >/dev/null 2>&1; then
    # Same paths and config as the full gate's mypy line, narrowed to what changed.
    # shellcheck disable=SC2086
    mypy --strict --config-file scripts/bdtools/pyproject.toml $typedfiles
  else
    gate_note_skip "mypy --strict over the changed typed Python (#1647): mypy is not on PATH. Install it (pipx install mypy) and re-run."
  fi
fi

# ---------------------------------------------------------------- Go modules

# Packages whose tests need the Docker daemon. With it down they t.Skip and
# go test still says ok, so they go through gate_docker_step, which ledgers
# that instead of passing it (#160).
docker_re='(^|/)tests/(crashmatrix|sftpintegration|sshexecintegration|miniointegration|conformance|machinegate|containerhooks|adapterstacks|dockercli)$|(^|/)internal/transport/rclone$'

lint_ready=0
if command -v golangci-lint >/dev/null 2>&1; then
  lint_ready=1
  # Run under the Go the linter was built with, as the full gate does:
  # a linter cannot read export data a newer Go wrote.
  if [ -z "${GOTOOLCHAIN:-}" ]; then
    _built=$(golangci-lint --version 2>/dev/null | sed -n 's/.*built with go\([0-9][0-9.]*\).*/\1/p' | head -n 1)
    if [ -n "$_built" ]; then
      GOTOOLCHAIN="go$_built"
      export GOTOOLCHAIN
    fi
  fi
fi

deployment_files_re='^container/compose\.yaml$|^apps/[^/]+/compose/retnd\.ya?ml$|^apps/unraid/template/retnd(-ui)?\.xml$|^apps/truenas/catalog/|^distribution/packaging/[^/]+\.json$'
distribution_inputs_re='^(LICENSE|NOTICE)$|^container/|^apps/[^/]+/(compose|catalog|template)/|^apps/[^/]+/(icon|logo)\.svg$|^apps/portainer/templates\.json$|^provenance/(checksums\.txt|release-provenance\.json|sbom\.spdx\.json|third-party-licenses\.json)$|^ui/shared/package-lock\.json$'

for module in core apps/common distribution apps/generic apps/synology apps/ugos/backend; do
  [ -f "$module/go.mod" ] || continue

  # What in this module the change touches. apps/common/tests is a JS
  # workspace and Markdown inside a module is not code. The conformance
  # matrices and EPIC specs live under docs/ and are read by one core
  # package, so touching them touches that package.
  mod_files="$(printf '%s\n' "$changed" | grep -E "^$module/" | grep -vE '\.md$' || true)"
  if [ "$module" = "apps/common" ]; then
    mod_files="$(printf '%s\n' "$mod_files" | grep -vE '^apps/common/tests/' || true)"
  fi
  if [ "$module" = "core" ] && has '^(docs/conformance/|docs/EPIC-[A-Z]-)'; then
    mod_files="$mod_files
core/tests/compat/matrix_test.go"
  fi
  if [ "$module" = "core" ] && has "$deployment_files_re"; then
    mod_files="$mod_files
core/tests/deploymentdiff/deploymentdiff_test.go"
  fi
  if [ "$module" = "distribution" ] && has "$distribution_inputs_re"; then
    mod_files="$mod_files
distribution/packaging/provenance_test.go
distribution/compose/release_test.go"
  fi

  whole=0
  pkgs=""
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    case "$f" in
      "$module/go.mod" | "$module/go.sum")
        whole=1
        continue
        ;;
    esac
    d="$(dirname "$f")"
    while [ "$d" != "$module" ] && ! compgen -G "$d/*.go" >/dev/null; do
      d="$(dirname "$d")"
    done
    if [ "$d" = "$module" ]; then
      compgen -G "$module/*.go" >/dev/null || continue
      rel="."
    else
      rel="./${d#"$module"/}"
    fi
    case " $pkgs " in
      *" $rel "*) ;;
      *) pkgs="$pkgs $rel" ;;
    esac
  done <<EOF
$mod_files
EOF

  if [ "$whole" = 1 ] || [ -n "$pkgs" ]; then
    fast_enter_queue
  fi

  if [ "$whole" = 1 ]; then
    gate_step "$module go vet ./... (go.mod or go.sum changed)" --stall-min "$(fast_min_at_least "$fast_stall_min" 20)"
    (cd "$module" && GOWORK=off go vet ./...)
    gate_note_skip "$module golangci-lint and go test after a go.mod/go.sum change: a dependency bump can break any package, and only the full gate runs the whole module (docs/rclone-upgrade.md for core)"
    continue
  fi
  [ -n "$pkgs" ] || continue

  gate_step "$module go vet, touched packages:$pkgs" --stall-min "$(fast_min_at_least "$fast_stall_min" 20)"
  # shellcheck disable=SC2086
  (cd "$module" && GOWORK=off go vet $pkgs)

  if [ "$lint_ready" = 1 ]; then
    gate_step "$module golangci-lint, touched packages:$pkgs" --stall-min "$(fast_min_at_least "$fast_stall_min" 20)"
    # shellcheck disable=SC2086
    gate_lint "$module" $pkgs
  else
    gate_note_skip "$module golangci-lint on the touched packages:$pkgs. golangci-lint is not on PATH; build the pinned one (scripts/ci/pins.env)."
  fi

  plain=""
  dock=""
  dock_sweep=""
  for rel in $pkgs; do
    case "$rel" in
      ./cmd/gotestwatch)
        gate_note_skip "$module cmd/gotestwatch: it is compiled and run under its own exit-status contract by the full gate (#533), not by go test"
        ;;
      *)
        if [ "$rel" = ./tests/dockercli ]; then
          dock_sweep="$rel"
        elif printf '%s\n' "$rel" | grep -Eq "$docker_re"; then
          dock="$dock $rel"
        else
          plain="$plain $rel"
        fi
        ;;
    esac
  done
  if [ -n "$plain" ]; then
    gate_step "$module go test, touched packages:$plain" --stall-min "$(fast_min_at_least "$fast_stall_min" 22)"
    # shellcheck disable=SC2086
    (cd "$module" && GOWORK=off go test -p 2 -timeout 20m $plain)
  fi
  if [ -n "$dock" ]; then
    fast_docker_step "$module go test, Docker-backed touched packages:$dock" \
      --stall-min "$(fast_min_at_least "$fast_stall_min" 47)" --cap-min "$(fast_min_at_least "$fast_cap_min" 50)"
    # shellcheck disable=SC2086
    (cd "$module" && GOWORK=off go test -p 2 -timeout 45m $dock)
  fi
  if [ -n "$dock_sweep" ]; then
    fast_docker_step "$module go test, Docker-backed touched packages: $dock_sweep" \
      --stall-min "$(fast_min_at_least "$fast_stall_min" 17)" --cap-min "$(fast_min_at_least "$fast_cap_min" 20)"
    (cd "$module" && GOWORK=off go test -p 2 -timeout 15m "$dock_sweep")
  fi
done

# ----------------------------------------------------------------------- JS

# Only a workspace a staged path is in. gate_require_js_deps names the
# uninstalled ones and refuses, unless CI_LOCAL_SKIP_JS=1 chose the skip.
for ws in ui/shared apps/common/tests; do
  has "^$ws/" || continue
  if [ "$(gate_workspace_state "$ws")" = uninstalled ] && [ "${CI_LOCAL_FAST_JS_INSTALL:-0}" = "1" ]; then
    fast_enter_queue
    gate_step "$ws install (CI_LOCAL_FAST_JS_INSTALL=1)"
    (eval "$(gate_install_hint "$ws")")
  fi
  gate_require_js_deps "$ws"
  case "$(gate_workspace_state "$ws")" in
    installed)
      fast_enter_queue
      gate_step "$ws typecheck"
      (cd "$ws" && npm run --silent lint)
      gate_step "$ws eslint"
      (cd "$ws" && npm run --silent eslint)
      if [ "$ws" = "ui/shared" ]; then
        gate_step "ui/shared typecheck every provider"
        (cd ui/shared && npm run --silent typecheck:providers)
        gate_step "ui/shared tests"
        (cd ui/shared && npm test --silent)
      fi
      ;;
    uninstalled)
      gate_note_skip "$ws typecheck and eslint ($(gate_install_hint "$ws")); skipped out loud with CI_LOCAL_SKIP_JS=1"
      ;;
  esac
done

# The heavy part is over: the next worktree's run can go.
gate_lock_release ci-fast

# Never a bare echo: "ok" has to be earned by an empty skip ledger.
gate_summary
