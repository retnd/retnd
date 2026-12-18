#!/usr/bin/env sh
# Helpers that keep scripts/ci-local.sh's last line honest (issue #160).
# Sourced by that script, never executed on its own.
#
# Four jobs, and the first three are the same job seen from three ends:
#
#   1. Tell "this capability is not part of this tree/machine" apart from
#      "it is part of this tree but nobody made it usable". A JS workspace
#      that is not here is nothing to check; one that is here with no
#      node_modules/ is a hole in the gate. A Docker daemon that is not
#      running is the same shape: the Docker-backed suites still get
#      invoked, they just t.Skip and report ok.
#   2. Keep a ledger of every check that did NOT run, so the run can end with
#      "ci-local: ok" only when that ledger is empty.
#   3. Say the same thing in the exit code that the last line says, because a
#      program reading this gate cannot read prose. ok is 0, INCOMPLETE is
#      GATE_INCOMPLETE (3), an actual failure is whatever failed.
#   4. Keep the Docker daemon true for the whole run rather than only at the
#      preflight (issue #457). A capability probed once at minute 0 says
#      nothing about minute 18, and on a Mac the two really do come apart:
#      Docker Desktop's Resource Saver stops the hypervisor after five idle
#      minutes, this gate has Docker-free stretches longer than that, and a
#      daemon that dies in the middle turns every Docker-backed suite into a
#      t.Skip that reports ok. So: a sentinel container keeps the daemon
#      from ever being idle, and gate_docker_step re-probes before each step
#      that needs it. That is job 1 again, in time rather than in space.
#
# Why this exists: the gate used to treat a missing node_modules/ as "print a
# note and carry on", then finish with "==> ci-local: ok" regardless.
# node_modules/ is gitignored and everyone here works in a fresh
# `git worktree`, so the DEFAULT state of a new checkout was "the frontend
# lint/typecheck/vitest suites and the cross-provider conformance suite never
# ran, and the gate reported success anyway". That last line is what this
# project reads as merge evidence, and a skip that is indistinguishable from a
# pass in both the exit code and the final line is the same class of bug as a
# test that asserts nothing: green because it could not look.
#
# Covered by scripts/tests/ci-local-gate.test.sh, which the gate itself runs.

# The exit status of a run that performed less than it was asked to. Distinct
# from 0 (performed everything) and from 1 (something actually failed), so a
# wrapper can tell all three apart. .husky/pre-commit tolerates this one on
# purpose and says so out loud; an automated merge must not.
GATE_INCOMPLETE=3

# Every check that was asked for and did not run, one per line.
gate_skipped=""

# Set to 1 the moment any "==> ci-local: ..." verdict line has been printed,
# so the exit trap does not print a second, contradictory one.
gate_marked=0

# The heading of the step currently running, so a failure can name it.
gate_last_step="(startup)"

# gate_note_skip <what did not run>
# Record a check the run could not perform. Anything in here makes the final
# line say INCOMPLETE instead of ok, and the exit status GATE_INCOMPLETE
# instead of 0.
gate_note_skip() {
  if [ -z "$gate_skipped" ]; then
    gate_skipped="$1"
  else
    gate_skipped="$gate_skipped
$1"
  fi
}

# gate_announce <heading>
# Remember a step and print its heading. Every step heading in ci-local.sh
# goes through here so that a run which dies under `set -e` can still print
# a verdict line naming the step that killed it, instead of ending on a bare
# command error with no marker at all.
gate_announce() {
  gate_clock
  if [ -n "$gate_clock_prev" ]; then
    gate_clock_note="previous step $((gate_clock_epoch - gate_clock_prev))s"
    gate_watchdog_record_done "$gate_last_step"
  else
    gate_clock_start="$gate_clock_epoch"
    gate_clock_note="run start"
  fi
  gate_clock_prev="$gate_clock_epoch"
  gate_last_step="$1"
  echo "==> $1 [$gate_clock_utc, $gate_clock_note]"
}

# The step clock (#1456). A heading says when its step began (UTC) and how
# long the step before it took, so a log read afterwards has per-step costs
# without anyone rebuilding them from timestamps that tests print. The
# heading text stays first on the line, and gate_last_step stays the bare
# heading, because merge-gate.sh reads it back out of the FAILED verdict.
gate_clock_prev=""
gate_clock_start=""

# gate_clock
# The one place this library reads the time, so a test can replace it.
gate_clock() {
  gate_clock_epoch="$(date -u +%s)"
  gate_clock_utc="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
}

# gate_clock_close
# One line ahead of the verdict: how long the step that was running took,
# and how long the run took. Silent when no step was ever announced.
gate_clock_close() {
  [ -n "$gate_clock_prev" ] || return 0
  gate_clock
  echo "==> step clock: $gate_last_step took $((gate_clock_epoch - gate_clock_prev))s, run took $((gate_clock_epoch - gate_clock_start))s"
}

# gate_step <heading> [--stall-min N] [--cap-min N]
# A step that needs no Docker daemon. It also gives the gate lock back
# (#1260): the lock is held across the Docker-backed steps only, so a run
# sitting in a Docker-free stretch is not holding thirty other lanes up.
# The options override the stall watchdog's limits for this one step
# (#1540, see gate_watchdog_step).
gate_step() {
  gate_lock_release
  gate_announce "$1"
  gate_watchdog_step "$@"
}

# gate_lint <module dir> [package...]
# Every golangci-lint invocation in ci-local.sh runs through here, because
# golangci-lint speaks the number 3 (#1260). It refuses to run beside
# another instance on the same machine ("parallel golangci-lint is
# running") and exits 3 for that, and under `set -e` that 3 became the
# gate's own exit status, which .husky/pre-commit reads as INCOMPLETE and
# commits on. Thirty worktrees share this machine, so that collision was
# routine, and every one of them was a commit allowed on a lint that never
# ran. Two answers: --allow-parallel-runners, so the collision does not
# happen, and the translation below, so a lint that failed for ANY reason
# leaves as 1, never as the one number the hook tolerates. The config is
# the one project-wide .golangci.yml, by absolute path from REPO_ROOT,
# which ci-local.sh captures before the first module step.
gate_lint() {
  gate_lint_status=0
  gate_lint_dir="$1"
  shift
  # The fast tier (scripts/ci-fast.sh, #1361) names the packages it touched;
  # the full gate names none and gets the whole module.
  [ "$#" -gt 0 ] || set -- ./...
  (cd "$gate_lint_dir" && GOWORK=off golangci-lint run --allow-parallel-runners --config "$REPO_ROOT/.golangci.yml" "$@") || gate_lint_status=$?
  case "$gate_lint_status" in
    0) return 0 ;;
    3)
      echo "==> golangci-lint exited 3 in $gate_lint_dir, which this gate reads as a failure and not as INCOMPLETE: the linter did not run to completion (see its output above)." >&2
      return 1
      ;;
    *) return "$gate_lint_status" ;;
  esac
}

# gate_workspace_state <dir>  ->  absent | uninstalled | installed
#
# package.json is the marker of "this workspace is part of this tree", not the
# directory: git cannot track an empty directory, so a workspace that is in the
# tree always arrives with its package.json, and a directory without one is not
# something anyone can install. That is the whole absent-versus-uninstalled
# distinction, and it is why an optional component that simply does not exist
# here (apps/ugos/frontend/upk-proof is not in this tree today) stays a
# non-event rather than becoming a hard failure.
gate_workspace_state() {
  if [ ! -f "$1/package.json" ]; then
    echo absent
  elif [ ! -d "$1/node_modules" ]; then
    echo uninstalled
  else
    echo installed
  fi
}

# gate_install_hint <dir>  ->  the exact command that fixes it
# npm ci only when there is a lockfile to be exact against; npm install
# otherwise, because npm ci fails outright without one.
gate_install_hint() {
  if [ -f "$1/package-lock.json" ]; then
    echo "cd $1 && npm ci"
  else
    echo "cd $1 && npm install"
  fi
}

# gate_require_js_deps <dir>...
# Report the state of every JS workspace the gate knows about, then refuse the
# run if any of them is present-but-uninstalled, unless skipping was chosen out
# loud (CI_LOCAL_SKIP_JS=1) or this is the documented fast-iteration loop
# (CI_LOCAL_FAST=1). Returns 1 to refuse, which under the caller's `set -e`
# ends the run.
#
# Deliberately runs before the Go suites: twenty minutes of Docker-backed tests
# followed by "by the way, you needed npm ci" is a worse gate than a refusal in
# the first second.
gate_require_js_deps() {
  gate_uninstalled=""
  for gate_ws in "$@"; do
    case "$(gate_workspace_state "$gate_ws")" in
      absent)
        echo "==> js deps: $gate_ws not present in this tree"
        ;;
      installed)
        echo "==> js deps: $gate_ws installed"
        ;;
      uninstalled)
        echo "==> js deps: $gate_ws present but NOT installed"
        gate_uninstalled="$gate_uninstalled $gate_ws"
        ;;
    esac
  done

  [ -n "$gate_uninstalled" ] || return 0

  if [ "${CI_LOCAL_FAST:-0}" = "1" ] || [ "${CI_LOCAL_SKIP_JS:-0}" = "1" ]; then
    return 0
  fi

  gate_marked=1
  echo "" >&2
  echo "==> ci-local: FAILED. These JS workspaces are present in this tree but have no installed dependencies:" >&2
  for gate_ws in $gate_uninstalled; do
    echo "        $gate_ws" >&2
    echo "            fix:  $(gate_install_hint "$gate_ws")" >&2
  done
  echo "" >&2
  echo "    Their checks (lint, typecheck, eslint, the vitest suites, the cross-provider" >&2
  echo "    conformance suite, the production build) cannot run, and this gate no longer" >&2
  echo "    reports success for a run it could not perform." >&2
  echo "" >&2
  echo "    Install them, or choose the skip out loud with CI_LOCAL_SKIP_JS=1. A run that" >&2
  echo "    skips them is not merge evidence and will say so." >&2
  return 1
}

# ---------------------------------------------------------------- Docker

# The Docker-backed suites, named once so the refusal, the ledger entry and
# the documentation cannot drift apart.
GATE_DOCKER_SUITES="core/tests/... (the crash matrix), the SFTP integration tests in core/internal/transport/rclone, distribution/tests/adapterstacks, and apps/generic/tests/dockercli"

# gate_docker_state  ->  available | unavailable
# `docker info` rather than `command -v docker`: the binary being installed
# says nothing about the daemon being up, and it is the daemon that decides
# whether those suites run or t.Skip.
#
# Bounded (#1540 review): a daemon that has wedged answers `docker info`
# never, and a probe that never returns is a gate that never moves. Past
# GATE_DOCKER_INFO_TIMEOUT seconds the daemon counts as unavailable.
GATE_DOCKER_INFO_TIMEOUT="${GATE_DOCKER_INFO_TIMEOUT:-120}"
gate_docker_state() {
  if command -v docker >/dev/null 2>&1 && gate_bounded "$GATE_DOCKER_INFO_TIMEOUT" docker info >/dev/null 2>&1; then
    echo available
  else
    echo unavailable
  fi
}

# Set to 1 the moment the daemon has answered a probe in this run. It is the
# difference between "this machine has no Docker" and "the daemon this run
# already used has gone away", and the two deserve opposite answers: the
# first is a documented, ledgered opt-out, the second is a failure at the
# step that needed it.
gate_docker_verified=0

# Set to 1 once the Docker suites are in the ledger, so re-probing before
# every Docker-dependent step cannot write the same entry eight times.
gate_docker_skip_noted=0

# gate_note_docker_skip <reason>
# gate_note_skip for the Docker suites, at most once per run.
gate_note_docker_skip() {
  [ "$gate_docker_skip_noted" = 1 ] && return 0
  gate_docker_skip_noted=1
  gate_note_skip "$GATE_DOCKER_SUITES: $1"
}

# gate_require_docker
# The same rule as gate_require_js_deps, for the other capability this gate
# silently reported on without having. With the daemon down, every Docker
# test in this repository calls t.Skip, `go test ./...` prints ok per package
# and exits 0, and nothing reaches the ledger. That is issue #160 again in a
# larger and more consequential surface, so refuse by default and make
# CI_LOCAL_SKIP_DOCKER=1 the out-loud opt-out that ledgers instead.
gate_require_docker() {
  if [ "$(gate_docker_state)" = available ]; then
    gate_docker_verified=1
    echo "==> docker: daemon reachable"
    return 0
  fi

  echo "==> docker: daemon NOT reachable"

  if [ "${CI_LOCAL_SKIP_DOCKER:-0}" = "1" ]; then
    gate_note_docker_skip "the Docker daemon is not reachable, so those tests t.Skip themselves and report ok (CI_LOCAL_SKIP_DOCKER=1)"
    return 0
  fi

  gate_marked=1
  echo "" >&2
  echo "==> ci-local: FAILED. The Docker daemon is not reachable, so these suites would t.Skip and still report ok:" >&2
  echo "        $GATE_DOCKER_SUITES" >&2
  echo "" >&2
  echo "    Those are the highest-consequence tests in this repository, and go test exits 0" >&2
  echo "    whether they ran or not, so a run without the daemon is not merge evidence." >&2
  echo "" >&2
  echo "    Start Docker, or choose the skip out loud with CI_LOCAL_SKIP_DOCKER=1. A run that" >&2
  echo "    skips them ends INCOMPLETE and says so." >&2
  return 1
}

# gate_recheck_docker <step heading>
# The preflight probe, run again immediately before a step that needs the
# daemon. It costs about 100ms and it exists because a single probe at the
# top of a 25-minute run cannot see a VM that dies at minute 18 (issue #457).
#
# Docker Desktop's Resource Saver stops the hypervisor after five idle
# minutes, and this gate has several Docker-free stretches longer than that
# (the compat, api, perf and architecture self-tests), so the VM gets
# cold-started somewhere in the middle of every run whether anyone asked for
# it or not. Two runs on 2026-09-04 were lost to that restart: one VM came up
# and died 86ms later racing the previous hypervisor over Docker.raw, and one
# `images/create` returned HTTP 500 for 2m31s. Both showed up as t.Skip, not
# as a failure, because a daemon that goes away mid-run is invisible to a
# probe that already ran.
#
# The answer depends on what the run already knows:
#
#   - the daemon answers now                 -> carry on, silently.
#   - it never answered (a FAST run, which
#     does not run the preflight probe, or
#     a ledgered CI_LOCAL_SKIP_DOCKER=1 run) -> ledger once and carry on,
#     because that run already said out loud that it is not merge evidence.
#   - it answered earlier and does not now   -> fail, naming this step.
#
# Returns 1 in that last case, which under the caller's `set -e` ends the run.
gate_recheck_docker() {
  if [ "$(gate_docker_state)" = available ]; then
    # Arm the guard from here too, not only from the preflight. A FAST run
    # never runs the preflight probe, and a daemon that answered the first
    # Docker step and not the fourth is the same event this function exists
    # for however the run first learned the daemon was there.
    gate_docker_verified=1
    return 0
  fi

  # From here on the step runs with no daemon, so its Docker suites t.Skip
  # and it ends early: the stall watchdog must not record that time (#1540).
  if [ "$gate_docker_verified" != 1 ]; then
    gate_wd_step_soft=1
    gate_note_docker_skip "the Docker daemon was never reachable in this run, so those tests t.Skip themselves and report ok"
    return 0
  fi

  if [ "${CI_LOCAL_SKIP_DOCKER:-0}" = "1" ]; then
    gate_wd_step_soft=1
    gate_note_docker_skip "the Docker daemon answered at the preflight and had gone away by \"$1\", so those tests t.Skip themselves and report ok (CI_LOCAL_SKIP_DOCKER=1)"
    return 0
  fi

  gate_marked=1
  echo "" >&2
  echo "==> ci-local: FAILED ($1). The Docker daemon is not reachable, and it was at the start of this run." >&2
  echo "" >&2
  echo "    It answered the preflight probe and has gone away since, so it died DURING this" >&2
  echo "    run. Without this check that would not have been a failure at all: these suites" >&2
  echo "        $GATE_DOCKER_SUITES" >&2
  echo "    call t.Skip when the daemon is down, go test exits 0, and the run would have" >&2
  echo "    carried on and reported on tests that never executed." >&2
  echo "" >&2
  echo "    On a Mac the usual cause is Docker Desktop's Resource Saver stopping the" >&2
  echo "    hypervisor during one of this gate's Docker-free stretches and failing to bring" >&2
  echo "    it back (issue #457): turn it off in Docker Desktop > Settings > Resources >" >&2
  echo "    Advanced > Resource Saver. Restart the daemon and re-run." >&2
  return 1
}

# gate_docker_step <heading> [--stall-min N] [--cap-min N]
# gate_step for a step that cannot honestly run without the daemon: announce
# it, then prove the daemon is still there before its command runs. One
# function rather than two lines per step, because the guard that gets
# forgotten at one call site is the one that matters.
#
# The watchdog is paused while the lock is waited for: that wait has its own
# limit (GATE_LOCK_TIMEOUT) and prints one line in two hours, so watching it
# for output would kill every lane that queues. The step's clock starts the
# moment the lock is held, before the daemon probe: a probe that hangs while
# this run holds the lock is exactly the stall everyone else queues behind.
gate_docker_step() {
  gate_announce "$1"
  gate_watchdog_pause "$1"
  gate_lock_acquire ci-local
  gate_watchdog_step "$@"
  gate_recheck_docker "$1"
}

# gate_bounded <seconds> <command...>
# The command, killed after <seconds>. timeout(1) where it exists; a stock
# macOS has none, so otherwise a background sleeper does the same job.
gate_bounded() {
  gate_bd_secs="$1"
  shift
  # The status is passed on by number: a bare `return` in a function called
  # from a trap hands back the status from before the trap (the gate's exit
  # status, in gate_on_exit), not the command's.
  if command -v timeout >/dev/null 2>&1; then
    gate_bd_rc=0
    timeout "$gate_bd_secs" "$@" || gate_bd_rc=$?
    return "$gate_bd_rc"
  fi
  # The command runs as an asynchronous list, so its stdin is /dev/null and
  # it ignores SIGINT: right for docker info, ps and rm, worth knowing before
  # this is used for anything that reads input. The sleeper waits on its own
  # sleep and takes it down when it is stopped, so a command that finishes in
  # time leaves no stray `sleep <seconds>` behind.
  "$@" &
  gate_bd_pid=$!
  (
    trap 'kill "$gate_bd_nap" 2>/dev/null; exit 0' TERM
    sleep "$gate_bd_secs" &
    gate_bd_nap=$!
    wait "$gate_bd_nap" && kill "$gate_bd_pid" 2>/dev/null
  ) >/dev/null 2>&1 &
  gate_bd_sleeper=$!
  gate_bd_rc=0
  wait "$gate_bd_pid" || gate_bd_rc=$?
  kill "$gate_bd_sleeper" 2>/dev/null || true
  wait "$gate_bd_sleeper" 2>/dev/null || true
  return "$gate_bd_rc"
}

# ------------------------------------------------------------ the gate lock
#
# About thirty worktrees on this machine share one Docker daemon, and the
# full gate runs the -race suites and the crash matrix in every one of
# them (#1260). Several at once is the load #256 and #533 exist for, and it
# produces red runs that mean nothing: a fixture that times out because
# four other lanes are pulling images is not a defect in any of them. So
# the Docker-backed steps run under one lock, a directory under the
# SHARED git dir (so every worktree of this repository sees the same one),
# and a second run waits, says who it is waiting for, and goes when the
# first lets go. A queue is honest; thrashing is not.
#
# A symlink made with `ln -s` is the primitive (see gate_lock_acquire for
# the shape and why): atomic on every filesystem this runs on, needs no
# flock binary, and carries its holder's identity from the first instant.
# The holder writes its pid and its worktree beside it, so a waiter can
# say who it waits for, and
# so a lock left by a run that was SIGKILLed (which runs no trap) is
# reclaimed on the way in by the same kill -0 rule the sentinel sweep
# uses. #150's lesson again: the cleanup that has to work is the one on
# the way IN.
#
# CI_LOCAL_LOCK_DIR overrides the path, which is how the self-test gives
# every synthetic run a lock of its own instead of the real one.
# CI_LOCAL_LOCK=0 turns it off. GATE_LOCK_POLL is the wait between
# probes, in seconds.

gate_lock_names=""

# How old a lock with no judgeable holder (no pid file, a pid that is not
# a number, a pid from another host or boot) has to be before it is
# reclaimed, in seconds. Ten minutes of a lock nobody here can vouch for
# is a lock nobody holds. And how long a
# waiter waits in all before it refuses: the full gate is about forty
# minutes, so two hours is a holder that will never let go.
GATE_LOCK_STALE_AFTER="${GATE_LOCK_STALE_AFTER:-600}"
GATE_LOCK_TIMEOUT="${GATE_LOCK_TIMEOUT:-7200}"

gate_lock_key() {
  printf '%s' "$1" | tr -c 'A-Za-z0-9' '_'
}

gate_lock_get() {
  eval "printf '%s' \"\${gate_lock_$(gate_lock_key "$1")_$2:-}\""
}

gate_lock_set() {
  eval "gate_lock_$(gate_lock_key "$1")_$2=\$3"
}

gate_lock_is_held() {
  [ "$(gate_lock_get "${1:-ci-local}" held)" = 1 ]
}

gate_lock_path() {
  glp_name="${1:-ci-local}"
  if [ "$glp_name" = ci-local ] && [ -n "${CI_LOCAL_LOCK_DIR:-}" ]; then
    echo "$CI_LOCAL_LOCK_DIR"
    return 0
  fi
  gate_lock_common="$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || return 0
  [ -n "$gate_lock_common" ] || return 0
  echo "$gate_lock_common/$glp_name.lock"
}

# gate_boot_id -> something that changes when this machine reboots, so a
# pid recorded before a reboot is never mistaken for a live process after
# one (pids are reused). The kernel's boot id on Linux, the boot time on
# a Mac, and the hostname alone where neither answers.
gate_boot_id() {
  if [ -r /proc/sys/kernel/random/boot_id ]; then
    cat /proc/sys/kernel/random/boot_id
  elif command -v sysctl >/dev/null 2>&1 && sysctl -n kern.boottime >/dev/null 2>&1; then
    sysctl -n kern.boottime | tr -d ' ' | cut -c1-40
  else
    hostname
  fi
}

# gate_lock_age <dir> -> seconds since the lock directory was created, or
# 0 when that cannot be read.
gate_lock_age() {
  # GNU first (#1331). GNU stat reads `-f %m` as "filesystem status of the
  # files %m and <lock>": it prints a block about the lock's filesystem on
  # stdout and only then fails on %m, so the BSD-first order captured that
  # block plus the GNU answer, the arithmetic below broke, and on every
  # Linux host a lock that could only be reclaimed by age was never
  # reclaimed at all (the waiter sat out GATE_LOCK_TIMEOUT). BSD stat
  # refuses -c without printing anything, so this order is safe on macOS.
  gate_lock_mtime="$(stat -c %Y "$1" 2>/dev/null || stat -f %m "$1" 2>/dev/null || echo 0)"
  echo $(( $(date +%s) - gate_lock_mtime ))
}

# gate_lock_dead <dir> -> 0 when the lock's holder is known to be gone, 1
# when it is alive or cannot be judged. A pid is judged with kill -0 only
# when the lock was taken on THIS host and THIS boot: a pid from another
# host (scripts/ci-docker.sh shares the lock dir into a container, whose
# pid namespace is not the host's) or from before a reboot means nothing
# here, and an unjudgeable lock is only ever reclaimed by age.
gate_lock_dead() {
  gate_ld_pid="$(cat "$1/pid" 2>/dev/null || true)"
  gate_ld_host="$(cat "$1/host" 2>/dev/null || true)"
  gate_ld_boot="$(cat "$1/boot" 2>/dev/null || true)"
  case "$gate_ld_pid" in
    ''|*[!0-9]*) ;;
    *)
      if [ "$gate_ld_host" = "$(hostname)" ] && [ "$gate_ld_boot" = "$(gate_boot_id)" ]; then
        if kill -0 "$gate_ld_pid" 2>/dev/null; then
          return 1
        fi
        return 0
      fi
      ;;
  esac
  # No judgeable pid: dead once old enough, alive until then.
  if [ "$(gate_lock_age "$1")" -ge "$GATE_LOCK_STALE_AFTER" ]; then
    return 0
  fi
  return 1
}

# gate_lock_acquire
# Take the lock, waiting for as long as GATE_LOCK_TIMEOUT allows.
# Idempotent: a run that already holds it returns at once.
#
# THE SHAPE (#1261 review, item 3). The lock is a symlink at the lock
# path, pointing at a directory beside it that is this holder's alone:
# <lock>.<pid>.<checksum of host and boot>. The holder writes pid, host,
# boot and where into its own directory FIRST, then creates the symlink
# with `ln -s`, which is atomic and fails if anything is already there.
# So the lock is never visible without its holder's identity, and there
# is no pid-less window for a SIGKILL to land in.
#
# RECLAIM. A waiter that judges the holder dead (gate_lock_dead, below)
# renames the holder's own directory to a name only the waiter knows;
# that directory's name carries the dead pid, so exactly one waiter wins
# the rename and nobody can mistake a fresh holder's directory for it.
# Only the winner then removes the dead symlink, and everybody races for
# the next `ln -s` as equals. The two earlier shapes both overlapped under
# load: mkdir-then-write left a window with a lock and no pid, and
# check-then-rename of a plain directory let a late waiter rename a FRESH
# holder's directory away, because a plain directory at one path has no
# identity of its own. Q7 reproduces both with twelve waiters.
#
# A plain directory at the lock path is a lock an older gate left (or one
# the self-test plants). It is judged by the files inside it and reclaimed
# by first winning `mkdir <lock>/reclaiming` (atomic, exactly one winner),
# then checking the path is still that directory and not a symlink, then
# renaming it away. The symlink shape never recreates a plain directory,
# so a winner that finds a symlink there has lost to a fresh holder and
# backs off.
# gate_lock_identity -> what makes this process's lock directory unique.
gate_lock_identity() {
  echo "$$.$(printf '%s %s' "$(hostname)" "$(gate_boot_id)" | cksum | cut -d' ' -f1)"
}

gate_lock_sweep_orphans() {
  gate_lso_target="$(readlink "$1" 2>/dev/null || true)"
  for gate_lso_dir in "$1".*; do
    [ -d "$gate_lso_dir" ] || continue
    [ "$(basename "$gate_lso_dir")" != "$gate_lso_target" ] || continue
    [ "$gate_lso_dir" != "${2:-}" ] || continue
    case "$gate_lso_dir" in *.reclaimed.*|*.stale.*|*.deadlink.*) rm -rf "$gate_lso_dir"; continue ;; esac
    if gate_lock_dead "$gate_lso_dir"; then
      rm -rf "$gate_lso_dir"
    fi
  done
}

# gate_lock_try <lock path> <my directory's basename>
# One attempt at the symlink. `ln -s` into a path that is a plain
# directory creates the link INSIDE it and reports success, so the result
# is read back: the lock is ours only when the path itself now points at
# our directory. A link that landed inside a plain directory is removed.
gate_lock_try() {
  [ ! -e "$1" ] && [ ! -L "$1" ] || return 1
  ln -s "$2" "$1" 2>/dev/null || return 1
  if [ "$(readlink "$1" 2>/dev/null)" = "$2" ]; then
    return 0
  fi
  rm -f "$1/$2" 2>/dev/null
  return 1
}

gate_lock_acquire() {
  gla_name=ci-local
  case "${1:-}" in
    "" | --*) ;;
    *)
      gla_name="$1"
      shift
      ;;
  esac
  gla_timeout="$GATE_LOCK_TIMEOUT"
  gla_poll="${GATE_LOCK_POLL:-5}"
  gla_unlocked=0
  gla_say=0
  gla_knob=GATE_LOCK_TIMEOUT
  gla_why=""
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --timeout | --poll | --say-every | --knob | --why)
        if [ "$#" -lt 2 ]; then
          echo "==> gate lock: $1 needs a value" >&2
          return 2
        fi
        case "$1" in
          --timeout) gla_timeout="$2" ;;
          --poll) gla_poll="$2" ;;
          --say-every) gla_say="$2" ;;
          --knob) gla_knob="$2" ;;
          --why) gla_why="$2" ;;
        esac
        shift 2
        ;;
      --proceed-unlocked)
        gla_unlocked=1
        shift
        ;;
      *)
        echo "==> gate lock: unknown option [$1]" >&2
        return 2
        ;;
    esac
  done
  if [ "$gla_name" = ci-local ]; then
    [ "${CI_LOCAL_LOCK:-1}" != 0 ] || return 0
    gla_label="gate lock"
    [ -n "$gla_why" ] || gla_why="the Docker-backed steps run one lane at a time (#1260)"
  else
    gla_label="$gla_name lock"
    [ -n "$gla_why" ] || gla_why="one run holds it at a time"
  fi
  ! gate_lock_is_held "$gla_name" || return 0
  gla_dir="$(gate_lock_path "$gla_name")"
  if [ -z "$gla_dir" ]; then
    if [ "$gla_name" = ci-local ]; then
      echo "==> gate lock: not a git checkout, so the Docker-backed steps run unlocked"
    else
      echo "==> $gla_label: not a git checkout, so this run is not queued"
    fi
    return 0
  fi
  case " $gate_lock_names " in
    *" $gla_name "*) ;;
    *) gate_lock_names="$gate_lock_names $gla_name" ;;
  esac
  gla_began="$(date +%s)"
  gla_mine="$gla_dir.$(gate_lock_identity)"
  gate_lock_set "$gla_name" path "$gla_dir"
  gate_lock_set "$gla_name" mine "$gla_mine"
  rm -rf "$gla_mine"
  mkdir -p "$gla_mine"
  echo "$$" >"$gla_mine/pid"
  hostname >"$gla_mine/host"
  gate_boot_id >"$gla_mine/boot"
  pwd >"$gla_mine/where"
  gate_lock_sweep_orphans "$gla_dir" "$gla_mine"
  gla_said=-1
  gla_waited=0
  gla_dangling=""
  gla_dangling_polls=0
  while ! gate_lock_try "$gla_dir" "$(basename "$gla_mine")"; do
    gla_holder_dir=""
    gla_target=""
    if [ -L "$gla_dir" ]; then
      gla_target="$(readlink "$gla_dir" 2>/dev/null || true)"
      case "$gla_target" in
        /*) gla_holder_dir="$gla_target" ;;
        ?*) gla_holder_dir="$(dirname "$gla_dir")/$gla_target" ;;
      esac
      if [ -n "$gla_holder_dir" ] && [ ! -d "$gla_holder_dir" ]; then
        if [ "$gla_target" = "$gla_dangling" ]; then
          gla_dangling_polls=$((gla_dangling_polls + 1))
        else
          gla_dangling="$gla_target"
          gla_dangling_polls=1
        fi
        if [ "$gla_dangling_polls" -ge 3 ] && mv "$gla_dir" "$gla_dir.deadlink.$$" 2>/dev/null; then
          if [ "$(readlink "$gla_dir.deadlink.$$" 2>/dev/null)" = "$gla_target" ]; then
            rm -f "$gla_dir.deadlink.$$"
            echo "==> $gla_label: reclaiming $gla_dir, a link to $gla_target, which no longer exists (a run was killed while releasing or reclaiming it)"
          else
            mv -n "$gla_dir.deadlink.$$" "$gla_dir" 2>/dev/null || rm -f "$gla_dir.deadlink.$$"
          fi
          gla_dangling=""
          gla_dangling_polls=0
          continue
        fi
      else
        gla_dangling=""
        gla_dangling_polls=0
      fi
      if [ -n "$gla_holder_dir" ] && [ -d "$gla_holder_dir" ] && gate_lock_dead "$gla_holder_dir"; then
        gla_stale="$gla_holder_dir.reclaimed.$$"
        if mv "$gla_holder_dir" "$gla_stale" 2>/dev/null; then
          echo "==> $gla_label: reclaiming $gla_dir, left behind by pid $(cat "$gla_stale/pid" 2>/dev/null || echo '?') on $(cat "$gla_stale/host" 2>/dev/null || echo '?') ($(cat "$gla_stale/where" 2>/dev/null || echo 'unknown worktree')), which no longer exists"
          rm -rf "$gla_stale"
          gla_deadlink="$gla_dir.deadlink.$$"
          mv "$gla_dir" "$gla_deadlink" 2>/dev/null && rm -f "$gla_deadlink"
        fi
        continue
      fi
    elif [ -d "$gla_dir" ]; then
      gla_holder_dir="$gla_dir"
      if gate_lock_dead "$gla_dir" && mkdir "$gla_dir/reclaiming" 2>/dev/null; then
        if [ ! -L "$gla_dir" ]; then
          gla_stale="$gla_dir.stale.$$"
          if mv "$gla_dir" "$gla_stale" 2>/dev/null; then
            echo "==> $gla_label: reclaiming $gla_dir, left behind by pid $(cat "$gla_stale/pid" 2>/dev/null || echo '?') on $(cat "$gla_stale/host" 2>/dev/null || echo '?') ($(cat "$gla_stale/where" 2>/dev/null || echo 'unknown worktree')), which no longer exists"
            rm -rf "$gla_stale"
          fi
        else
          rmdir "$gla_dir/reclaiming" 2>/dev/null || true
        fi
        continue
      fi
    else
      sleep "$gla_poll"
      continue
    fi
    gla_pid="$(cat "$gla_holder_dir/pid" 2>/dev/null || echo '?')"
    if [ -d "$gla_holder_dir" ]; then
      gla_where="$(cat "$gla_holder_dir/where" 2>/dev/null || echo 'unknown worktree')"
    else
      gla_where="no holder directory at ${gla_target:-?}"
    fi
    gla_waited=$(( $(date +%s) - gla_began ))
    if [ "$gla_waited" -ge "$gla_timeout" ]; then
      if [ "$gla_unlocked" = 1 ]; then
        echo "==> $gla_label: still held by pid $gla_pid ($gla_where) after ${gla_waited}s; going ahead without the lock, because a hook that waits forever gets bypassed. $gla_knob=<seconds> changes the wait."
        rm -rf "$gla_mine"
        gate_lock_set "$gla_name" mine ""
        return 0
      fi
      rm -rf "$gla_mine"
      gate_lock_set "$gla_name" mine ""
      echo "" >&2
      echo "==> ci-local: FAILED (gate lock). Waited ${gla_timeout}s for $gla_dir, still held by pid $gla_pid on $(cat "$gla_holder_dir/host" 2>/dev/null || echo '?') ($gla_where)." >&2
      echo "    A holder that long is a run that will never let go. If that process is really gone, break the lock" >&2
      echo "    with: rm -r '$gla_dir' '$gla_dir'.*   and re-run. $gla_knob=<seconds> changes the wait." >&2
      gate_marked=1
      return 1
    fi
    if [ "$gla_said" -lt 0 ] || { [ "$gla_say" -gt 0 ] && [ $(( gla_waited - gla_said )) -ge "$gla_say" ]; }; then
      gla_said="$gla_waited"
      if [ "$gla_say" -gt 0 ]; then
        echo "==> $gla_label: waiting for $gla_dir, held by pid $gla_pid ($gla_where); $gla_why. Waited ${gla_waited}s of at most ${gla_timeout}s."
      else
        echo "==> $gla_label: waiting for $gla_dir, held by pid $gla_pid ($gla_where); $gla_why"
      fi
    fi
    sleep "$gla_poll"
  done
  gate_lock_set "$gla_name" held 1
  if [ "$gla_said" -ge 0 ]; then
    echo "==> $gla_label: acquired after waiting ${gla_waited}s"
  elif [ "$gla_name" = ci-local ]; then
    echo "==> gate lock: held for the Docker-backed steps ($gla_dir)"
  else
    echo "==> $gla_label: held ($gla_dir)"
  fi
}

gate_lock_release() {
  glr_name="${1:-ci-local}"
  glr_mine="$(gate_lock_get "$glr_name" mine)"
  [ -n "$glr_mine" ] || return 0
  glr_dir="$(gate_lock_get "$glr_name" path)"
  gate_lock_set "$glr_name" held 0
  gate_lock_set "$glr_name" mine ""
  if [ -n "$glr_dir" ] && [ "$(readlink "$glr_dir" 2>/dev/null)" = "$(basename "$glr_mine")" ]; then
    rm -f "$glr_dir"
  fi
  rm -rf "$glr_mine"
}

gate_lock_release_all() {
  for glr_each in $gate_lock_names; do
    gate_lock_release "$glr_each"
  done
}

# ------------------------------------------------------------- the hook
#
# gate_warn_hook_missing
# The pre-commit hook cannot report its own absence, so the gate says so
# when somebody runs it by hand (#1260). A warning, never a refusal: a run
# by hand in a clone without the hook is still a run, and refusing it
# would stop the one person who is about to find out. The recorder is the
# other place this is checked, and it refuses.
#
# core.hooksPath is read from the shared config and resolves against each
# worktree's own root, so one install covers every lane; that is also why
# the check is for the relative `.husky` and nothing else.
gate_warn_hook_missing() {
  gate_hooks_path="$(git config --get core.hooksPath 2>/dev/null || true)"
  [ "$gate_hooks_path" != ".husky" ] || return 0
  echo "==> ci-local: the pre-commit hook is not installed in this clone."
  echo "        core.hooksPath is ${gate_hooks_path:-unset} (expected: .husky), so commits here are not gated."
  echo "        Fix (once per clone; covers every worktree): bash scripts/install-hooks.sh"
}

# ------------------------------------------------- Resource Saver, sentinel

# Where Docker Desktop keeps its settings on a Mac. Overridable so this
# gate's own self-test can drive both answers without touching the real one,
# and so a machine that keeps it elsewhere can point at it.
GATE_DOCKER_SETTINGS_FILE="${GATE_DOCKER_SETTINGS_FILE:-$HOME/Library/Group Containers/group.com.docker/settings-store.json}"

# gate_resource_saver_state  ->  on | off | unknown
# Read, never written, and never fatal. unknown covers every machine that is
# not a Mac running Docker Desktop, a Docker Desktop too old to have the
# setting, and a settings file this gate cannot parse. Whitespace is stripped
# first so `"UseResourceSaver" : true` reads the same as `"UseResourceSaver":true`.
gate_resource_saver_state() {
  if [ ! -f "$GATE_DOCKER_SETTINGS_FILE" ]; then
    echo unknown
    return 0
  fi
  gate_rs_json="$(tr -d ' \t\r\n' <"$GATE_DOCKER_SETTINGS_FILE" 2>/dev/null || true)"
  case "$gate_rs_json" in
    *'"UseResourceSaver":true'*) echo on ;;
    *'"UseResourceSaver":false'*) echo off ;;
    *) echo unknown ;;
  esac
}

# gate_warn_resource_saver
# A warning, never a refusal. Resource Saver being on is not a reason to
# refuse a run: the sentinel container below makes it harmless, and the
# per-step probes turn what it still breaks into a named failure. But it IS
# the first thing to check when the daemon dies at minute 18, so a run that
# was shaped by it should say so at the top rather than leave the reader to
# find it in a Docker Desktop settings pane.
gate_warn_resource_saver() {
  [ "$(gate_resource_saver_state)" = on ] || return 0
  echo "==> docker: Resource Saver is ON in Docker Desktop."
  echo "        It stops the hypervisor after five idle minutes and cold-starts it on the"
  echo "        next API call, which is how two gate runs died mid-flight (issue #457)."
  echo "        This run keeps a sentinel container up so the daemon is never idle, but the"
  echo "        setting is still worth turning off:"
  echo "        Docker Desktop > Settings > Resources > Advanced > Resource Saver."
}

# The sentinel container ---------------------------------------------------
#
# Resource Saver measures IDLE, so the fix that does not depend on anyone's
# GUI settings is to never be idle: one `alpine sleep infinity` container,
# started after the preflight and removed on the way out, for the whole life
# of the run. It costs a few MB of RAM and no CPU.
#
# Its label is deliberately NOT dockerlease's `retnd-test`: that
# sweep removes labelled containers older than fifteen minutes, and a full
# gate run is twenty-five, so the sentinel would be swept out from under the
# run it exists to protect, at almost exactly the halfway point.
GATE_SENTINEL_LABEL_KEY=retnd-ci-local-sentinel
GATE_SENTINEL_LABEL="$GATE_SENTINEL_LABEL_KEY=1"

# alpine:3.20 rather than alpine:latest: it is the base
# core/internal/transport/rclone's SFTP fixture already builds from, so any
# machine that can run this gate at all has it cached and the sentinel costs
# no pull. CI_LOCAL_SENTINEL_IMAGE overrides it; CI_LOCAL_SENTINEL=0 turns
# the whole thing off.
GATE_SENTINEL_IMAGE="${CI_LOCAL_SENTINEL_IMAGE:-alpine:3.20}"

# The name of the sentinel this run started, empty when there is none. Also
# the flag gate_stop_docker_sentinel keys on, so it is safe to call the stop
# twice (an interrupt handler and then the EXIT trap both do).
gate_sentinel_name=""

# gate_sweep_docker_sentinels
# #150's rule, applied to the sentinel: a run that is SIGKILLed cannot run
# its own trap, so the cleanup that has to work is the one on the way IN.
# A sentinel whose owning gate process is still alive is left alone, because
# several worktrees on this machine share one daemon and run their gates at
# the same time.
gate_sweep_docker_sentinels() {
  gate_sweep_list="$(docker ps -a --filter "label=$GATE_SENTINEL_LABEL" --format '{{.ID}} {{.Names}}' 2>/dev/null || true)"
  [ -n "$gate_sweep_list" ] || return 0
  printf '%s\n' "$gate_sweep_list" | while read -r gate_sweep_id gate_sweep_container; do
    [ -n "$gate_sweep_id" ] || continue
    gate_sweep_pid="${gate_sweep_container##*-}"
    case "$gate_sweep_pid" in
      ''|*[!0-9]*) ;;
      *) if kill -0 "$gate_sweep_pid" 2>/dev/null; then continue; fi ;;
    esac
    echo "==> docker sentinel: removing $gate_sweep_container, left behind by a run that no longer exists"
    docker rm -f "$gate_sweep_id" >/dev/null 2>&1 || true
  done
}

# gate_start_docker_sentinel
# Best-effort by design, exactly like dockerlease.Sweep: it reports what it
# did and never fails the run. A gate that refuses to start because a
# housekeeping container would not come up is worse than the idle daemon it
# was guarding against, and the per-step probes are the check that has teeth.
gate_start_docker_sentinel() {
  if [ "${CI_LOCAL_SENTINEL:-1}" = "0" ]; then
    echo "==> docker sentinel: not started (CI_LOCAL_SENTINEL=0)"
    return 0
  fi
  if [ "$(gate_docker_state)" != available ]; then
    echo "==> docker sentinel: not started, the daemon is not reachable"
    return 0
  fi

  gate_sweep_docker_sentinels

  gate_sentinel_candidate="ci-local-sentinel-$$"
  if docker run -d --rm --name "$gate_sentinel_candidate" \
      --label "$GATE_SENTINEL_LABEL" "$GATE_SENTINEL_IMAGE" \
      sleep infinity >/dev/null 2>&1; then
    gate_sentinel_name="$gate_sentinel_candidate"
    echo "==> docker sentinel: $gate_sentinel_name up, so the daemon is never idle for this run (#457)"
    return 0
  fi

  echo "==> docker sentinel: $GATE_SENTINEL_IMAGE is not here, pulling it once"
  if docker pull "$GATE_SENTINEL_IMAGE" >/dev/null 2>&1 &&
     docker run -d --rm --name "$gate_sentinel_candidate" \
       --label "$GATE_SENTINEL_LABEL" "$GATE_SENTINEL_IMAGE" \
       sleep infinity >/dev/null 2>&1; then
    gate_sentinel_name="$gate_sentinel_candidate"
    echo "==> docker sentinel: $gate_sentinel_name up, so the daemon is never idle for this run (#457)"
    return 0
  fi

  echo "==> docker sentinel: could not start one. The run continues without it, and every" >&2
  echo "    Docker-dependent step still probes the daemon before it runs." >&2
  return 0
}

# gate_stop_docker_sentinel
# Idempotent, silent about failure, and called from every exit path there is.
# A sentinel that outlives the gate is its own bug: it is the leak #150 was
# about, wearing a different label.
gate_stop_docker_sentinel() {
  [ -n "$gate_sentinel_name" ] || return 0
  gate_sentinel_going="$gate_sentinel_name"
  gate_sentinel_name=""
  docker rm -f "$gate_sentinel_going" >/dev/null 2>&1 || true
}

# ------------------------------------------------------ the stall watchdog
#
# A step that hangs (a container waiting on a lock, a browser that never
# exits, a self-test stuck on a network call) used to hold its shard and its
# host until somebody noticed by hand (#1540). Every step is watched now, from
# a small background process that the first step starts:
#
#   - no progress: when nothing the gate prints grows for RETND_GATE_STALL_MIN
#     minutes (default 10), the step is stalled;
#   - hard cap: a step that keeps printing and never ends is stopped once it
#     has run 1.5 times the longest of its last three recorded durations
#     (never less than RETND_GATE_STEP_CAP_FLOOR_MIN, default 20, or two of
#     the step's own stall windows, whichever is more), or
#     RETND_GATE_STEP_CAP_MIN (default 180) when this host has no record of
#     it yet. A step that completes without adding to the skip ledger records
#     how long it took in <git common dir>/ci-local-step-durations.<host id>,
#     where the host id is RETND_GATE_HOST_ID, else the hostname. A hostname
#     of twelve hex digits is a container's own id, new every run, so under
#     it nothing is recorded (scripts/ci-docker.sh names its containers).
#
# Waits on a lock are not counted against the step: its clocks start once
# the lock is held. The gate lock (gate_docker_step) has its own limit,
# GATE_LOCK_TIMEOUT; the Playwright lock (gate_watchdog_hold) has none, so
# that wait is bounded by RETND_GATE_STEP_CAP_MIN.
#
# A stalled step gets its diagnostics captured first (the last 40 lines it
# printed, its processes, the containers labelled with this worktree's
# dockerlease owner), then its processes get TERM and, GATE_STALL_GRACE
# seconds later, KILL, its containers are removed, and the run ends
#
#   ==> ci-local: FAILED (STALLED: <step>, <why>)
#
# STALLED is its own word inside the FAILED verdict rather than a fourth
# verdict, because everything that reads this gate (the recorder, the shard
# runner, merge-gate.sh) already reads FAILED, and a stalled step is a failure.
#
# Progress is measured on the gate's own output: once the first step starts,
# the gate's stdout and stderr go through tee into a log the watchdog
# measures, so a step's commands see a pipe where they might have seen a
# terminal. Both limits at 0 turn all of it off.

RETND_GATE_STALL_MIN="${RETND_GATE_STALL_MIN:-10}"
RETND_GATE_STEP_CAP_MIN="${RETND_GATE_STEP_CAP_MIN:-180}"
RETND_GATE_STEP_CAP_FLOOR_MIN="${RETND_GATE_STEP_CAP_FLOOR_MIN:-20}"
GATE_STALL_POLL="${GATE_STALL_POLL:-15}"
GATE_STALL_GRACE="${GATE_STALL_GRACE:-10}"

gate_wd_armed=0
gate_wd_dir=""
gate_wd_pid=""
gate_wd_tees=""
gate_wd_serial=0
gate_wd_segment=""
gate_wd_durations=""
gate_wd_owner=""
gate_wd_step_began=""
gate_wd_step_skips=""
gate_wd_resume=""
gate_wd_step_soft=""

# gate_minutes_to_seconds <minutes> -> whole seconds, or nothing at all for a
# value that is not a plain number of minutes (fractions are fine).
gate_minutes_to_seconds() {
  awk -v m="$1" 'BEGIN { if (m ~ /^[0-9]+(\.[0-9]+)?$/ || m ~ /^\.[0-9]+$/) printf "%d\n", m * 60 }'
}

# gate_watchdog_arm
# Called once by ci-local.sh after the traps. It only checks the knobs; the
# watchdog itself starts with the first step, so --list-shards and the
# preflight refusals start nothing.
gate_watchdog_arm() {
  gate_wd_stall_s="$(gate_minutes_to_seconds "$RETND_GATE_STALL_MIN")"
  gate_wd_cap_s="$(gate_minutes_to_seconds "$RETND_GATE_STEP_CAP_MIN")"
  gate_wd_floor_s="$(gate_minutes_to_seconds "$RETND_GATE_STEP_CAP_FLOOR_MIN")"
  if [ -z "$gate_wd_stall_s" ] || [ -z "$gate_wd_cap_s" ] || [ -z "$gate_wd_floor_s" ]; then
    gate_marked=1
    echo "==> ci-local: FAILED (stall watchdog). RETND_GATE_STALL_MIN=[$RETND_GATE_STALL_MIN], RETND_GATE_STEP_CAP_MIN=[$RETND_GATE_STEP_CAP_MIN] and RETND_GATE_STEP_CAP_FLOOR_MIN=[$RETND_GATE_STEP_CAP_FLOOR_MIN] have to be a number of minutes; 0 turns the first two off." >&2
    return 1
  fi
  if [ "$gate_wd_stall_s" = 0 ] && [ "$gate_wd_cap_s" = 0 ]; then
    echo "==> stall watchdog: off (RETND_GATE_STALL_MIN=0 and RETND_GATE_STEP_CAP_MIN=0)"
    return 0
  fi
  gate_wd_armed=1
}

# gate_watchdog_owner -> the dockerlease owner of this worktree's test
# containers, computed exactly as core/tests/dockerlease does: the first 12
# hex digits of sha256(RETND_TEST_OWNER, else the git toplevel, else
# "host:<hostname>").
gate_watchdog_owner() {
  gwo_in="${RETND_TEST_OWNER:-}"
  [ -n "$gwo_in" ] || gwo_in="$(git rev-parse --show-toplevel 2>/dev/null || true)"
  [ -n "$gwo_in" ] || gwo_in="host:$(hostname)"
  if command -v sha256sum >/dev/null 2>&1; then
    printf '%s' "$gwo_in" | sha256sum | cut -c1-12
  elif command -v shasum >/dev/null 2>&1; then
    printf '%s' "$gwo_in" | shasum -a 256 | cut -c1-12
  else
    printf '%s' "$gwo_in" | openssl dgst -sha256 -r 2>/dev/null | cut -c1-12
  fi
}

# gate_watchdog_docker <docker args...>
# docker for the watchdog's own calls, always bounded, because the daemon not
# answering is one of the ways a step stalls.
gate_watchdog_docker() {
  gate_bounded 30 docker "$@"
}

# gate_watchdog_host_id -> the name this host's duration records go under,
# or nothing when there is no stable one. RETND_GATE_HOST_ID wins; otherwise
# the hostname, unless it is twelve hex digits: that is a container's own id,
# a new one every run, and records under it would never be read back.
gate_watchdog_host_id() {
  gwh="${RETND_GATE_HOST_ID:-}"
  if [ -z "$gwh" ]; then
    gwh="$(hostname 2>/dev/null || true)"
    if printf '%s' "$gwh" | grep -qE '^[0-9a-f]{12}$'; then
      return 0
    fi
  fi
  [ -n "$gwh" ] || return 0
  printf '%s' "$gwh" | tr -c 'A-Za-z0-9._-' '_'
}

# gate_watchdog_start
# Runs in the gate's own shell, at the first step. Puts the gate's output
# through tee into the log the watchdog measures, then starts the watchdog.
# One tee when stdout and stderr are the same file (a terminal, or 2>&1), so
# their order survives; two when a caller keeps them apart. The tees ignore
# INT, TERM and HUP so a signal sent to the whole process group (timeout(1)
# does that) cannot take them down before the gate prints its verdict; they
# end when the gate closes its side.
gate_watchdog_start() {
  gate_wd_armed=0
  gate_wd_dir="$(mktemp -d "${TMPDIR:-/tmp}/ci-local-watch.XXXXXX" 2>/dev/null || true)"
  if [ -z "$gate_wd_dir" ] || ! mkfifo "$gate_wd_dir/out" 2>/dev/null ||
     { ! [ /dev/fd/1 -ef /dev/fd/2 ] && ! mkfifo "$gate_wd_dir/err" 2>/dev/null; }; then
    echo "==> stall watchdog: could not set up here (mktemp or mkfifo failed), so this run's steps are not watched for stalls" >&2
    [ -z "$gate_wd_dir" ] || rm -rf "$gate_wd_dir"
    gate_wd_dir=""
    return 0
  fi
  gate_wd_log="$gate_wd_dir/log"
  : >"$gate_wd_log"
  gate_wd_owner="$(gate_watchdog_owner)"
  gate_wd_common="$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null || true)"
  gate_wd_host="$(gate_watchdog_host_id)"
  if [ "${GATE_WD_EXPLICIT_LIMITS:-0}" != 1 ] && [ -n "$gate_wd_common" ] && [ -n "$gate_wd_host" ]; then
    gate_wd_durations="$gate_wd_common/ci-local-step-durations.$gate_wd_host"
  fi
  gate_wd_gate=$$
  (trap '' INT TERM HUP; exec tee -a "$gate_wd_log") <"$gate_wd_dir/out" &
  gate_wd_tees="$!"
  if [ -p "$gate_wd_dir/err" ]; then
    (trap '' INT TERM HUP; exec tee -a "$gate_wd_log" >&2) <"$gate_wd_dir/err" &
    gate_wd_tees="$gate_wd_tees $!"
    exec >"$gate_wd_dir/out" 2>"$gate_wd_dir/err"
  else
    exec >"$gate_wd_dir/out" 2>&1
  fi
  gate_watchdog_loop </dev/null >/dev/null 2>&1 &
  gate_wd_pid="$!"
  echo "$gate_wd_pid $gate_wd_tees" >"$gate_wd_dir/spared"
  if [ "$gate_wd_stall_s" = 0 ]; then
    gws_what="the no-progress check is off (RETND_GATE_STALL_MIN=0)"
  else
    gws_what="after ${gate_wd_stall_s}s with no output (RETND_GATE_STALL_MIN)"
  fi
  if [ "$gate_wd_cap_s" = 0 ]; then
    gws_what="$gws_what; the hard cap is off (RETND_GATE_STEP_CAP_MIN=0)"
  else
    if [ "${GATE_WD_EXPLICIT_LIMITS:-0}" = 1 ]; then
      gws_what="$gws_what, or past ${gate_wd_cap_s}s (RETND_GATE_STEP_CAP_MIN); a step that prints nothing until it ends is given longer"
    else
      gws_what="$gws_what, or past its hard cap (1.5 times its longest recent duration, at least ${gate_wd_floor_s}s, else ${gate_wd_cap_s}s)"
    fi
  fi
  echo "==> stall watchdog: a step is stopped and ledgered STALLED $gws_what (#1540)"
  if [ -z "$gate_wd_durations" ] && [ "${GATE_WD_EXPLICIT_LIMITS:-0}" != 1 ]; then
    echo "==> stall watchdog: no stable host id here (no git dir, or the hostname is a container's id), so step durations are not recorded; RETND_GATE_HOST_ID names one"
  fi
}

# gate_watchdog_step <heading> [--stall-min N] [--cap-min N]
# Hands the step that starts now to the watchdog: its limits, and a serial
# number so the watchdog can tell it from the step before it.
gate_watchdog_step() {
  gws_heading="$1"
  shift
  gws_stall=""
  gws_cap=""
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --stall-min|--cap-min)
        gws_s=""
        [ "$#" -lt 2 ] || gws_s="$(gate_minutes_to_seconds "$2")"
        if [ -z "$gws_s" ]; then
          gate_marked=1
          echo "==> ci-local: FAILED ($gws_heading). gate_step $1 needs a number of minutes." >&2
          return 1
        fi
        if [ "$1" = --stall-min ]; then gws_stall="$gws_s"; else gws_cap="$gws_s"; fi
        shift 2
        ;;
      *)
        gate_marked=1
        echo "==> ci-local: FAILED ($gws_heading). gate_step does not know the option [$1]." >&2
        return 1
        ;;
    esac
  done
  [ "$gate_wd_armed" != 1 ] || gate_watchdog_start
  [ -n "$gate_wd_dir" ] || return 0
  [ -n "$gws_stall" ] || gws_stall="$gate_wd_stall_s"
  if [ -z "$gws_cap" ]; then
    gws_cap="$gate_wd_cap_s"
    if [ "$gate_wd_cap_s" != 0 ]; then
      gws_rec="$(gate_watchdog_recorded "$gws_heading")"
      if [ -n "$gws_rec" ]; then
        # The floor is RETND_GATE_STEP_CAP_FLOOR_MIN or two of this step's own
        # stall windows, whichever is more: a step given a long window (the
        # core go test steps, --stall-min 50) is one whose healthy cold run
        # is long, while its cached runs are what fill the record.
        gws_floor="$gate_wd_floor_s"
        [ "$gws_floor" -ge $((gws_stall * 2)) ] || gws_floor=$((gws_stall * 2))
        gws_cap=$((gws_rec * 3 / 2))
        [ "$gws_cap" -ge "$gws_floor" ] || gws_cap="$gws_floor"
        [ "$gws_cap" -gt 0 ] || gws_cap="$gate_wd_cap_s"
      fi
    fi
  fi
  gate_wd_cur_heading="$gws_heading"
  gate_wd_cur_stall="$gws_stall"
  gate_wd_cur_cap="$gws_cap"
  gate_wd_step_began="$(date +%s)"
  gate_wd_step_skips="$gate_skipped"
  gate_wd_step_soft=""
  gate_wd_resume=""
  gate_wd_serial=$((gate_wd_serial + 1))
  gate_watchdog_write "$gate_wd_serial" "$gws_stall" "$gws_cap" "$gws_heading" ""
}

# gate_watchdog_pause <heading>
# A step with no limits, for the wait on the gate lock.
gate_watchdog_pause() {
  [ -n "$gate_wd_dir" ] || return 0
  gate_wd_serial=$((gate_wd_serial + 1))
  gate_watchdog_write "$gate_wd_serial" 0 0 "$1 (waiting for the gate lock)" ""
}

# gate_watchdog_hold
# For a wait inside the step's own command on a lock that is not the step's
# (the Playwright lock, which has no limit of its own, so the wait is
# bounded by RETND_GATE_STEP_CAP_MIN): the step's clocks stop until the command writes the time
# into $gate_wd_resume, which this sets (empty when no watchdog runs), and
# start again from that moment with the step's own limits. The command runs as
#   <lock> sh -c '[ -z "$1" ] || date +%s >"$1"; shift; exec "$@"' sh "$gate_wd_resume" <command...>
gate_watchdog_hold() {
  gate_wd_resume=""
  [ -n "$gate_wd_dir" ] || return 0
  gate_wd_serial=$((gate_wd_serial + 1))
  gate_wd_resume="$gate_wd_dir/resume.$gate_wd_serial"
  gate_watchdog_write "$gate_wd_serial" "$gate_wd_cur_stall" "$gate_wd_cur_cap" "$gate_wd_cur_heading" "$gate_wd_resume"
}

# gate_watchdog_write <serial> <stall seconds> <cap seconds> <heading> <resume file>
# Written whole and renamed into place, so the watchdog never reads half.
gate_watchdog_write() {
  printf '%s\n%s\n%s\n%s\n%s\n%s\n%s\n' "$1" "$(date +%s)" "$2" "$3" "$4" "$gate_wd_segment" "$5" >"$gate_wd_dir/step.tmp"
  mv -f "$gate_wd_dir/step.tmp" "$gate_wd_dir/step"
}

# gate_watchdog_recorded <heading> -> the longest of the (up to three) runs
# of that step this host has on record, in seconds, or nothing.
gate_watchdog_recorded() {
  [ -n "$gate_wd_durations" ] && [ -f "$gate_wd_durations" ] || return 0
  GATE_WD_HEADING="$1" awk -F '\t' '$2 == ENVIRON["GATE_WD_HEADING"] && $1 ~ /^[0-9]+$/ && $1 + 0 > m + 0 { m = $1 } END { if (m != "") print m }' "$gate_wd_durations" 2>/dev/null || true
}

# gate_watchdog_record_done <heading>
# The step that just ended, on record: from the moment its clocks started
# (after the gate lock, after the Playwright lock) to now, keeping its last
# three runs. Not a step that added to the skip ledger: one that ended early
# and let the run carry on (the e2e lane exiting 3, a self-test left out for
# memory) took less time than the step does, and would cap the next healthy
# run short. Best effort, and only while the watchdog runs (so the library's
# own self-test, which drives these functions in the real checkout, writes
# nothing into the real git directory).
gate_watchdog_record_done() {
  [ -n "$gate_wd_dir" ] && [ -n "$gate_wd_durations" ] && [ -n "$gate_wd_step_began" ] || return 0
  [ "$gate_skipped" = "$gate_wd_step_skips" ] || return 0
  # A Docker step that ran without a daemon: its suites t.Skip, and the
  # ledger only takes that once per run, so the string test above misses
  # every Docker step after the first (gate_recheck_docker sets this).
  [ -z "${gate_wd_step_soft:-}" ] || return 0
  grd_began="$gate_wd_step_began"
  if [ -n "$gate_wd_resume" ] && [ -s "$gate_wd_resume" ]; then
    grd_began="$(head -n 1 "$gate_wd_resume")"
    case "$grd_began" in ''|*[!0-9]*) grd_began="$gate_wd_step_began" ;; esac
  fi
  grd_secs=$(( $(date +%s) - grd_began ))
  gate_wd_step_began=""
  {
    [ ! -f "$gate_wd_durations" ] || GATE_WD_HEADING="$1" awk -F '\t' '
      { line[NR] = $0; if ($2 == ENVIRON["GATE_WD_HEADING"]) mine[++n] = NR }
      END {
        for (j = 1; j <= n - 2; j++) drop[mine[j]] = 1
        for (i = 1; i <= NR; i++) if (!(i in drop)) print line[i]
      }' "$gate_wd_durations"
    printf '%s\t%s\n' "$grd_secs" "$1"
  } >"$gate_wd_durations.$$" 2>/dev/null && mv -f "$gate_wd_durations.$$" "$gate_wd_durations" 2>/dev/null || rm -f "$gate_wd_durations.$$" 2>/dev/null || true
}

# gate_watchdog_tree <root pids> <spared pids> -> every descendant of the roots
# (one pid, or several separated by spaces), leaving out the roots, the spared
# processes and everything under them.
gate_watchdog_tree() {
  ps -A -o pid= -o ppid= 2>/dev/null | awk -v roots="$1" -v spared="$2" '
    { parent[$1] = $2; order[NR] = $1 }
    END {
      n = split(spared, s, " ")
      for (i = 1; i <= n; i++) skip[s[i]] = 1
      n = split(roots, r, " ")
      for (i = 1; i <= n; i++) { mine[r[i]] = 1; root[r[i]] = 1 }
      do {
        grew = 0
        for (i = 1; i <= NR; i++) {
          p = order[i]
          if (!(p in mine) && !(p in skip) && (parent[p] in mine)) { mine[p] = 1; grew = 1 }
        }
      } while (grew)
      for (p in mine) if (!(p in root)) print p
    }'
}

# gate_watchdog_loop
# The watchdog. A background child of the gate, holding none of its output.
# It ends with the gate: when the gate goes (even by SIGKILL, which runs no
# trap) it removes the state directory itself.
gate_watchdog_loop() {
  gwl_serial=""
  gwl_size=""
  gwl_quiet=0
  gwl_start=0
  gwl_held=""
  while gate_watchdog_alive; do
    sleep "$GATE_STALL_POLL"
    [ -f "$gate_wd_dir/step" ] || continue
    {
      read -r gwl_s_serial
      read -r gwl_s_epoch
      read -r gwl_s_stall
      read -r gwl_s_cap
      read -r gwl_s_heading
      read -r gwl_s_segment
      read -r gwl_s_hold
    } <"$gate_wd_dir/step" || continue
    gwl_now="$(date +%s)"
    gwl_cur="$(wc -c <"$gate_wd_log" | tr -d ' ')"
    if [ "$gwl_s_serial" != "$gwl_serial" ]; then
      gwl_serial="$gwl_s_serial"
      gwl_size="$gwl_cur"
      gwl_quiet="$gwl_now"
      gwl_start="$gwl_s_epoch"
      gwl_held="$gwl_s_hold"
      continue
    fi
    # Held for a lock inside the step: nothing counts until the step's
    # command says it has the lock, and then both clocks start from there.
    # That lock (xdg-pw-lock.sh) has no limit of its own and waits on a live
    # holder for ever, so the wait is bounded by RETND_GATE_STEP_CAP_MIN: a
    # Playwright run hung in another repository must not hold this gate, and
    # the gate lock it holds, for good.
    if [ -n "$gwl_held" ]; then
      if [ -e "$gwl_held" ]; then
        gwl_held=""
        gwl_size="$gwl_cur"
        gwl_quiet="$gwl_now"
        gwl_start="$gwl_now"
        continue
      fi
      if [ "$gate_wd_cap_s" -gt 0 ] && [ $((gwl_now - gwl_start)) -ge "$gate_wd_cap_s" ]; then
        gwl_why="waited $((gwl_now - gwl_start))s for the lock its command runs under, past the ${gate_wd_cap_s}s RETND_GATE_STEP_CAP_MIN"
        [ "$(head -n 1 "$gate_wd_dir/step" 2>/dev/null)" = "$gwl_serial" ] || continue
        gate_watchdog_fire "$gwl_s_heading" "$gwl_why" "$gwl_s_segment" "$gwl_serial" || continue
        return 0
      fi
      continue
    fi
    if [ "$gwl_cur" != "$gwl_size" ]; then
      gwl_size="$gwl_cur"
      gwl_quiet="$gwl_now"
    fi
    gwl_why=""
    if [ "$gwl_s_stall" -gt 0 ] && [ $((gwl_now - gwl_quiet)) -ge "$gwl_s_stall" ]; then
      gwl_why="no output for $((gwl_now - gwl_quiet))s, past the ${gwl_s_stall}s no-progress limit"
    elif [ "$gwl_s_cap" -gt 0 ] && [ $((gwl_now - gwl_start)) -ge "$gwl_s_cap" ]; then
      gwl_why="still running after $((gwl_now - gwl_start))s, past its ${gwl_s_cap}s hard cap"
    fi
    [ -n "$gwl_why" ] || continue
    # The gate may have moved on to the next step since the read above.
    [ "$(head -n 1 "$gate_wd_dir/step" 2>/dev/null)" = "$gwl_serial" ] || continue
    gate_watchdog_fire "$gwl_s_heading" "$gwl_why" "$gwl_s_segment" "$gwl_serial" || continue
    return 0
  done
  rm -rf "$gate_wd_dir"
}

# gate_watchdog_alive -> 0 while the gate is running. A zombie (killed, not
# yet reaped) is not running, and nothing should be fired at it.
gate_watchdog_alive() {
  kill -0 "$gate_wd_gate" 2>/dev/null || return 1
  case "$(ps -o stat= -p "$gate_wd_gate" 2>/dev/null || true)" in *Z*) return 1 ;; esac
  return 0
}

# gate_watchdog_started <pid...> -> "<pid> <start time>" per live process, so
# a pid can be told apart from a new process that reused it.
gate_watchdog_started() {
  for gws_p in "$@"; do
    gws_t="$(ps -o lstart= -p "$gws_p" 2>/dev/null | sed 's/^ *//; s/ *$//' || true)"
    [ -z "$gws_t" ] || printf '%s %s\n' "$gws_p" "$gws_t"
  done
}

# gate_watchdog_fire <heading> <why> <segment> <serial>
# Diagnostics first, while there is still something to look at. They can take
# a while (docker ps is bounded at 30s), so the step is checked again after
# them: if the gate moved on, this was not a stall and the next step is left
# alone (returns 1). Then the signal that tells the gate, then the step's
# processes, taken afresh: TERM, and KILL after GATE_STALL_GRACE seconds for
# whatever from that list is still the same process (including a child whose
# parent died and left it to init) and everything under it, never a pid some
# other process has since been given.
gate_watchdog_fire() {
  gwf_spared="$(cat "$gate_wd_dir/spared" 2>/dev/null || true)"
  gwf_shown="$(gate_watchdog_tree "$gate_wd_gate" "$gwf_spared" | tr '\n' ' ')"
  {
    echo "step: $1"
    echo "why: $2"
    [ -z "$3" ] || echo "segment: $3"
    echo "--- the last 40 lines it printed ---"
    tail -n 40 "$gate_wd_log"
    echo "--- its processes (pid, ppid, elapsed, command) ---"
    # shellcheck disable=SC2086  # one pid per word
    gwf_list="$(printf '%s,' $gwf_shown)"
    if [ -n "${gwf_list%,}" ]; then
      ps -o pid= -o ppid= -o etime= -o args= -p "${gwf_list%,}" 2>&1 || true
    else
      echo "(none)"
    fi
    echo "--- its containers (label retnd-test=$gate_wd_owner) ---"
    gate_watchdog_docker ps -a --filter "label=retnd-test=$gate_wd_owner" --format '{{.ID}} {{.Names}} {{.Status}} {{.Image}}' 2>&1 || echo "(docker did not answer)"
  } >"$gate_wd_dir/stall.tmp" 2>&1
  if [ "$(head -n 1 "$gate_wd_dir/step" 2>/dev/null)" != "$4" ] || ! gate_watchdog_alive; then
    rm -f "$gate_wd_dir/stall.tmp"
    return 1
  fi
  gwf_pids="$(gate_watchdog_tree "$gate_wd_gate" "$gwf_spared" | tr '\n' ' ')"
  # shellcheck disable=SC2086  # one pid per word
  gwf_seen="$(gate_watchdog_started $gwf_pids)"
  mv -f "$gate_wd_dir/stall.tmp" "$gate_wd_dir/stall"
  kill -USR1 "$gate_wd_gate" 2>/dev/null || true
  # shellcheck disable=SC2086  # one pid per word
  [ -z "${gwf_pids%% }" ] || kill -TERM $gwf_pids 2>/dev/null || true
  gwf_waited=0
  while [ "$gwf_waited" -lt "$GATE_STALL_GRACE" ]; do
    gwf_alive=""
    for gwf_p in $gwf_pids; do
      if kill -0 "$gwf_p" 2>/dev/null; then gwf_alive=1; break; fi
    done
    [ -n "$gwf_alive" ] || break
    sleep 1
    gwf_waited=$((gwf_waited + 1))
  done
  # The survivors, and what they started since: never the gate's own children
  # by now, because the gate is already in its exit path, printing the report
  # and removing the containers, and a KILL there ends it with no verdict.
  gwf_same="$(printf '%s\n' "$gwf_seen" | while read -r gwf_p gwf_t; do
    [ -n "$gwf_p" ] || continue
    [ "$(ps -o lstart= -p "$gwf_p" 2>/dev/null | sed 's/^ *//; s/ *$//' || true)" = "$gwf_t" ] && echo "$gwf_p"
  done | tr '\n' ' ')"
  gwf_under=""
  [ -z "${gwf_same%% }" ] || gwf_under="$(gate_watchdog_tree "$gwf_same" "$gwf_spared" | tr '\n' ' ')"
  # shellcheck disable=SC2086
  set -- $gwf_same $gwf_under
  [ "$#" -eq 0 ] || kill -KILL "$@" 2>/dev/null || true
}

# gate_watchdog_stalled -> 0 when the watchdog has stopped a step in this run.
gate_watchdog_stalled() {
  [ -n "$gate_wd_dir" ] && [ -f "$gate_wd_dir/stall" ]
}

# gate_watchdog_halt
# Stop the watchdog without letting it judge anything else (the way out).
gate_watchdog_halt() {
  [ -n "$gate_wd_pid" ] || return 0
  kill "$gate_wd_pid" 2>/dev/null || true
  wait "$gate_wd_pid" 2>/dev/null || true
  gate_wd_pid=""
}

# gate_watchdog_report
# The stalled step, said out loud: what the watchdog captured, and the step's
# containers removed. Waits for the watchdog first, so the KILL of whatever
# ignored TERM has happened before anything here claims the step is stopped.
gate_watchdog_report() {
  # Polled rather than `wait`ed: from inside the trap that got us here, wait
  # can return before the watchdog is done, and its last KILL sweep then takes
  # the docker calls below for the step's. A zombie counts as done. Bounded,
  # in case it never ends.
  if [ -n "$gate_wd_pid" ]; then
    gwr_waited=0
    while kill -0 "$gate_wd_pid" 2>/dev/null && [ "$gwr_waited" -lt $(( (GATE_STALL_GRACE + 60) * 5 )) ]; do
      case "$(ps -o stat= -p "$gate_wd_pid" 2>/dev/null || true)" in *Z*) break ;; esac
      sleep 0.2 || true
      gwr_waited=$((gwr_waited + 1))
    done
    wait "$gate_wd_pid" 2>/dev/null || true
  fi
  gate_wd_pid=""
  gate_marked=1
  gate_wd_why="$(sed -n 's/^why: //p' "$gate_wd_dir/stall" | head -n 1)"
  gate_wd_stalled_step="$(sed -n 's/^step: //p' "$gate_wd_dir/stall" | head -n 1)"
  [ -n "$gate_wd_stalled_step" ] || gate_wd_stalled_step="$gate_last_step"
  echo "" >&2
  echo "==> stall watchdog: STALLED: $gate_wd_stalled_step ($gate_wd_why). Its processes were stopped. What it looked like:" >&2
  sed 's/^/        /' "$gate_wd_dir/stall" >&2
  if command -v docker >/dev/null 2>&1; then
    gate_wd_ids="$(gate_watchdog_docker ps -aq --filter "label=retnd-test=$gate_wd_owner" 2>/dev/null || true)"
    if [ -z "$gate_wd_ids" ]; then
      echo "==> stall watchdog: no container labelled retnd-test=$gate_wd_owner to stop" >&2
    fi
    for gate_wd_id in $gate_wd_ids; do
      gate_wd_rm=0
      gate_watchdog_docker rm -f "$gate_wd_id" >/dev/null 2>&1 || gate_wd_rm=$?
      if [ "$gate_wd_rm" = 0 ]; then
        echo "==> stall watchdog: stopped and removed container $gate_wd_id" >&2
      else
        echo "==> stall watchdog: could not remove container $gate_wd_id (docker rm -f exited $gate_wd_rm)" >&2
      fi
    done
  fi
}

# gate_watchdog_close
# The last thing on the way out, after the verdict: let go of the pipe into
# the tees, let them drain (for a few seconds at most, in case a process the
# step leaked still holds the pipe), and remove the state directory. Nothing
# prints after this, so the gate's side goes to /dev/null rather than back to
# a saved copy of the original output that every step would have inherited.
gate_watchdog_close() {
  [ -n "$gate_wd_dir" ] || return 0
  gate_watchdog_halt
  exec >/dev/null 2>&1
  gwc_waited=0
  for gwc_tee in $gate_wd_tees; do
    while kill -0 "$gwc_tee" 2>/dev/null && [ "$gwc_waited" -lt 50 ]; do
      sleep 0.1 || true
      gwc_waited=$((gwc_waited + 1))
    done
  done
  rm -rf "$gate_wd_dir"
  gate_wd_dir=""
}

# Shards (#1457). GATE_SHARD is empty for a serial run, which runs every
# segment in the order ci-local.sh lists them, and otherwise names one entry
# of scripts/release/gate-shards.txt. A segment is a function holding steps
# that belong to one shard; the same list drives both modes, so a serial run
# is the shards' segments in today's order and nothing else.
GATE_SHARD="${GATE_SHARD:-}"

# gate_shard_wants <shard...>
# True for a serial run, and for a run of any of the named shards.
gate_shard_wants() {
  [ -z "$GATE_SHARD" ] && return 0
  for _wanted in "$@"; do
    [ "$_wanted" = "$GATE_SHARD" ] && return 0
  done
  return 1
}

# gate_run_segment <shards> <function>
# Run a segment when a serial run or one of its shards (space separated) is
# the run. The list is split on purpose.
gate_run_segment() {
  # shellcheck disable=SC2086
  if gate_shard_wants $1; then
    # The stall watchdog names the segment a stalled step was in (#1540).
    gate_wd_segment="$2"
    "$2"
  fi
}

# gate_run_shard_only <shard> <function>
# A segment with no place in a serial run, because a serial run covers the
# same ground in another step (gh-rows is core/'s own compat test, alone).
gate_run_shard_only() {
  if [ "$GATE_SHARD" = "$1" ]; then
    "$2"
  fi
}

# gate_core_shard_filter
# Reads the core package list on stdin and keeps this run's share of it:
# kopia is the long pole of core/, so core-kopia takes it and core-rest takes
# the rest. A serial run, or any other shard, takes everything.
gate_core_shard_filter() {
  case "$GATE_SHARD" in
    core-kopia) grep '/internal/backupengine/kopia' ;;
    core-rest) grep -v '/internal/backupengine/kopia' ;;
    *) cat ;;
  esac
}

# gate_github_ledger_open, gate_github_ledger_close
# core/tests/compat asks GitHub, through gh, whether every BLOCKED row still
# cites an open issue. Without a usable gh the test writes the rows it could
# not resolve into a file instead, and each one lands in the skip ledger, so
# the run ends INCOMPLETE naming them (#1331). Two steps use it: core/'s own
# go test and the gh-rows shard.
gate_github_ledger=""
gate_github_ledger_open() {
  gate_github_ledger=""
  if ! command -v gh >/dev/null 2>&1 || ! gh auth status >/dev/null 2>&1; then
    gate_github_ledger="$(mktemp "${TMPDIR:-/tmp}/ci-local-github.XXXXXX")"
    export CI_LOCAL_GITHUB_LEDGER="$gate_github_ledger"
  fi
}
gate_github_ledger_close() {
  if [ -n "$gate_github_ledger" ]; then
    while IFS= read -r line; do
      [ -n "$line" ] && gate_note_skip "$line. Run the gate where gh is installed and logged in (gh auth status) to check them."
    done <"$gate_github_ledger"
    rm -f "$gate_github_ledger"
    unset CI_LOCAL_GITHUB_LEDGER
    gate_github_ledger=""
  fi
}

# gate_summary
# The last thing a run prints. "ci-local: ok" is reachable only from an empty
# ledger; anything else says what did not run, refuses the word ok, and
# returns GATE_INCOMPLETE so a caller that never reads the text still knows.
gate_summary() {
  gate_marked=1
  gate_clock_close
  [ -z "$gate_clock_prev" ] || gate_watchdog_record_done "$gate_last_step"
  if [ -z "$gate_skipped" ]; then
    echo "==> ci-local: ok${GATE_SHARD:+ (shard $GATE_SHARD)}"
    return 0
  fi

  echo "==> ci-local: INCOMPLETE${GATE_SHARD:+ (shard $GATE_SHARD)}. This run is not merge evidence. These checks did not run:"
  printf '%s\n' "$gate_skipped" | sed 's/^/        - /'
  echo "==> For a run that is merge evidence: install every JS workspace, start Docker, and re-run with CI_LOCAL_FAST, CI_LOCAL_SKIP_JS and CI_LOCAL_SKIP_DOCKER unset."
  return "$GATE_INCOMPLETE"
}

# gate_exit_marker <status>
# Installed as ci-local.sh's EXIT trap. Without it a run that dies under
# `set -e` produces no "==> ci-local: ..." line at all, so of the three
# outcomes only two were greppable and the missing one was the failure.
gate_exit_marker() {
  if [ "$1" -eq 0 ]; then
    return 0
  fi
  if [ "$gate_marked" = 1 ]; then
    return 0
  fi
  gate_clock_close >&2
  echo "==> ci-local: FAILED ($gate_last_step${GATE_SHARD:+, shard $GATE_SHARD})" >&2
  # A 3 that gate_summary did not produce is a command that happened to
  # exit 3 (golangci-lint's parallel-runner refusal did, before gate_lint),
  # and 3 is the one number .husky/pre-commit commits on. It leaves as 1
  # (#1261 review, item 8). `exit` inside an EXIT trap sets the status.
  if [ "$1" -eq "$GATE_INCOMPLETE" ]; then
    gate_watchdog_close
    exit 1
  fi
}

# gate_on_exit <status>
# The one EXIT handler, and the reason it exists rather than a second
# `trap ... EXIT` line: a trap is set, not appended. A second EXIT trap
# anywhere in ci-local.sh would silently REPLACE `gate_exit_marker`, and the
# thing it replaced is the only marker a failed run prints. So everything
# that has to happen on the way out composes here, in order: drop the
# sentinel container first (it is a real resource, and the marker is only
# text), then print the verdict.
#
# A step the stall watchdog stopped (#1540) ends here too, whichever way the
# shell got here (the USR1 trap, or `set -e` on the killed command's status):
# its diagnostics and containers first, then the same teardown, then the
# STALLED verdict, and the output is handed back last so the verdict still
# goes through the log.
gate_on_exit() {
  # A USR1 still pending when `set -e` got here first must not run
  # gate_on_stall's `exit` halfway through this handler.
  trap '' USR1
  gate_on_exit_stalled=0
  if gate_watchdog_stalled; then
    gate_on_exit_stalled=1
    gate_watchdog_report
  else
    gate_watchdog_halt
  fi
  gate_stop_docker_sentinel
  gate_lock_release_all
  if [ "$gate_on_exit_stalled" = 1 ]; then
    gate_clock_close >&2
    echo "==> ci-local: FAILED (STALLED: $gate_wd_stalled_step, $gate_wd_why${GATE_SHARD:+, shard $GATE_SHARD})" >&2
    gate_watchdog_close
    exit 1
  fi
  gate_exit_marker "$1"
  gate_watchdog_close
}

# gate_on_stall
# The USR1 trap. The watchdog sends it before it kills the step, and the
# shell runs it once the killed command returns; gate_on_exit says the rest.
gate_on_stall() {
  gate_watchdog_stalled || return 0
  exit 1
}

# gate_on_signal <signal name> <exit status>
# Ctrl-C is not a rare path on a gate that runs for twenty-five minutes from
# a pre-commit hook, and it is the path that used to leak containers (#150).
# The sentinel must not survive it, so INT/TERM/HUP get a handler that cleans
# up and then exits, which runs gate_on_exit too. The verdict line still says
# FAILED, with the step and the signal in the parentheses, because an
# interrupted run is not a run that performed anything and a fourth verdict
# word nobody greps for would be worse than the one they already do.
gate_on_signal() {
  gate_marked=1
  gate_stop_docker_sentinel
  gate_lock_release_all
  echo "" >&2
  gate_clock_close >&2
  echo "==> ci-local: FAILED ($gate_last_step, interrupted by SIG$1${GATE_SHARD:+, shard $GATE_SHARD})" >&2
  exit "$2"
}

# gate_install_traps
# Every trap ci-local.sh needs, installed from one place so that adding a
# handler later means editing this function rather than adding a `trap` line
# that quietly unsets the one before it.
gate_install_traps() {
  trap 'gate_on_exit $?' EXIT
  trap 'gate_on_signal INT 130' INT
  trap 'gate_on_signal TERM 143' TERM
  trap 'gate_on_signal HUP 129' HUP
  trap 'gate_on_stall' USR1
}
