#!/usr/bin/env bash
# The full e2e for a release, in fenced docker on another host, and the stamp
# the pre-push hook on `release` asks for (#1375).
#
#   bash scripts/release-e2e.sh
#
# What it does, in order:
#   1. refuses a dirty tree (tracked or untracked), so the tree it stamps is
#      the tree that was tested;
#   2. picks an x86 docker host with /Users/rom/workspace/dh.sh (mars or the
#      NAS; never a Mac, so Playwright never meets this Mac's lock rules or
#      its memory), refuses it when the daemon cannot limit memory, swap or
#      CPU (a hard failure naming the missing capability), and works out the
#      fence: 60% of the host's RAM capped at 16g, no swap (memory-swap equal
#      to memory), 2/3 of its CPUs;
#   3. runs the e2e command (scripts/release-e2e/lib.sh, RELEASE_E2E_CMD_DEFAULT)
#      through scripts/ci-docker.sh --host, which ships the tree to a scratch
#      directory on that host, runs the fenced container, and removes the
#      scratch directory, image and cache volumes on every exit path
#      (its own EXIT/INT/TERM trap). On a red run --keep-on-failure .e2e-gate
#      first brings the lane's reports, traces and screenshots back into
#      $(git rev-parse --git-common-dir)/ci-docker-kept/ (#1451);
#   4. only on a green exit, writes $(git rev-parse --git-common-dir)/release-e2e/<tree>.stamp
#      (tree, command, host, time), atomically. Red or interrupted: no stamp.
#
# The fence limits the container the command runs in. The sibling containers
# the e2e itself starts on that host's daemon (the deployment under test)
# are not inside it; the host choice and the free-space check cover those.
#
# Test-only: RELEASE_E2E_TEST_CMD replaces the command and runs it locally
# (no docker). Its stamps go to release-e2e-TEST-ONLY/, a directory the
# hooks never read; only the self-test sets RELEASE_E2E_ALLOW_TEST_STAMPS=1
# to make them count. Success is the command's exit status and nothing else:
# no output is parsed, so a line that says "exit 0" proves nothing. DH_SH and CI_DOCKER_SH
# point at stand-ins for dh.sh and ci-docker.sh in the self-test.
set -euo pipefail
sharded=0
shard_args=()
if [ "${1:-}" = "--sharded" ]; then
  sharded=1
  shift
  while [ "$#" -gt 0 ]; do
    opt="${1%%=*}"
    case "$opt" in
      --drain|--place|--host|--hosts|--jobs|--only)
        if [ "$opt" != "$1" ]; then shard_args+=("$opt" "${1#*=}"); shift
        elif [ "$#" -ge 2 ]; then shard_args+=("$1" "$2"); shift 2
        else echo "release-e2e: $1 needs a value" >&2; exit 2; fi ;;
      --force) shard_args+=("$1"); shift ;;
      *) echo "release-e2e: --sharded takes --drain, --place, --host, --hosts, --jobs, --only and --force, not [$1]: the manifest, host table, runner, tree and record directory are the release's own" >&2; exit 2 ;;
    esac
  done
elif [ "$#" -gt 0 ]; then
  echo "release-e2e: usage: release-e2e.sh [--sharded [gate_shards.py run options]]" >&2
  exit 2
fi
unset DH_UNFENCED GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR   # the fence is not optional for a release run

root="$(git rev-parse --show-toplevel)"
cd "$root"
# The gate's own scripts come from where this file lives, which the
# pre-merge-commit hook points at a copy extracted from HEAD. The tree under
# test is always the one in $root.
tools="$(cd "$(dirname "$0")/.." && pwd)"
export RE_TOOLS="$tools"
# shellcheck disable=SC1091
. "$tools/scripts/release-e2e/lib.sh"

die() { echo "release-e2e: $*" >&2; exit 2; }

# Index vs working tree, not HEAD vs working tree: during a merge the index
# legitimately differs from HEAD and that merged tree is what gets stamped.
if ! git diff --quiet || [ -n "$(git ls-files --others --exclude-standard)" ]; then
  die "the working tree is dirty. Commit or stash first: the stamp has to describe the tree that was tested."
fi

tree="$(re_tree_id "$(git write-tree)")"
dir="$(re_stamp_dir)"
[ -z "${RELEASE_E2E_TEST_CMD:-}" ] || dir="$(re_test_stamp_dir)"
mkdir -p "$dir"
[ "$sharded" = 0 ] || [ -z "${RELEASE_E2E_TEST_CMD:-}" ] || die "--sharded runs the real shards, and RELEASE_E2E_TEST_CMD replaces the command: pick one."
cmd="${RELEASE_E2E_TEST_CMD:-$RELEASE_E2E_CMD_DEFAULT}"
log="$dir/last-run.log"
tmp=""
trap '[ -z "$tmp" ] || rm -f "$tmp"' EXIT

if [ "$sharded" = 1 ]; then
  runs="$dir/shards/$tree"
  mkdir -p "$runs"
  export RETND_E2E_OUT="$runs" RETND_E2E_TREE="$tree"
  manifest="$tools/scripts/release/e2e-shards.txt"
  pin="$(sed -n 's/^TESTS_REPO_SHA=//p' "$root/scripts/e2e/tests-repo.pin")"
  manifest_sha="$( (sha256sum "$manifest" 2>/dev/null || shasum -a 256 "$manifest") | cut -d' ' -f1)"
  echo "==> release-e2e: sharded over scripts/release/e2e-hosts.txt, tree $tree, results in $runs" >&2
  placement=()
  prev=""
  for arg in "${shard_args[@]+"${shard_args[@]}"}"; do
    case "$prev" in
      --host|--place|--hosts|--drain) placement+=("$prev" "$arg") ;;
    esac
    prev="$arg"
  done
  ci_docker="${CI_DOCKER_SH:-$tools/scripts/ci-docker.sh}"
  export CI_DOCKER_REPO="$root"
  for target in $(python3 "$tools/scripts/bdtools/release/gate_shards.py" targets --manifest "$manifest" "${placement[@]+"${placement[@]}"}"); do
    echo "==> release-e2e: sweeping $target for labelled leftovers of killed runs older than ${RELEASE_E2E_SWEEP_HOURS:-6}h" >&2
    DOCKER_HOST="ssh://$target" python3 "$tools/scripts/bdtools/release/sweep_leftovers.py" --older-than-hours "${RELEASE_E2E_SWEEP_HOURS:-6}" 2>&1 | tee -a "$log" >&2
    echo "==> release-e2e: warming the dependency volumes on $target before any shard starts" >&2
    set +e
    bash "$ci_docker" --host "$target" --deps 2>&1 | tee -a "$log" >&2
    warmed=${PIPESTATUS[0]}
    set -e
    [ "$warmed" = 0 ] || die "could not warm the dependency volumes on $target, so the shards would install them side by side."
  done
  set +e
  python3 "$tools/scripts/bdtools/release/gate_shards.py" run --unsigned --manifest "$manifest" --manifest-sha "$manifest_sha" \
    --dir "$runs" --gate-tree "$tree" --head "$(git rev-parse HEAD)" --worktree "$root" \
    --runner "$tools/scripts/release/run-e2e-shard.sh" "${shard_args[@]+"${shard_args[@]}"}" 2>&1 | tee "$log"
  status=${PIPESTATUS[0]}
  if [ "$status" -eq 0 ]; then
    python3 "$tools/scripts/bdtools/e2e/merge_reports.py" --out "$runs/merged-report.json" --tree "$tree" --pin "$pin" \
      rig-workflow="$runs/rig-workflow.shard.json" rig-rest="$runs/rig-rest.shard.json" 2>&1 | tee -a "$log"
    status=${PIPESTATUS[0]}
  fi
  if [ "$status" -eq 0 ]; then
    python3 "$tools/scripts/bdtools/e2e/run_tests_repo_gate.py" --judge-merged "$runs/merged-report.json" 2>&1 | tee -a "$log"
    status=${PIPESTATUS[0]}
  fi
  set -e
  host=""
  for h in $RE_HOSTS_ALLOWED; do
    if grep -qx "host=$h" "$runs"/*.result 2>/dev/null; then host="${host:+$host+}$h"; fi
  done
  [ -n "$host" ] || host=unknown
elif [ -n "${RELEASE_E2E_TEST_CMD:-}" ]; then
  host=test-override
  echo "==> release-e2e: *** TEST-ONLY *** running [$cmd] locally. The stamp goes to $dir, which pre-push never reads. This is not release evidence." >&2
  set +e
  sh -c "$cmd" 2>&1 | tee "$log"
  status=${PIPESTATUS[0]}
  set -e
else
  dh="${DH_SH:-/Users/rom/workspace/dh.sh}"
  ci_docker="${CI_DOCKER_SH:-$tools/scripts/ci-docker.sh}"
  export CI_DOCKER_REPO="$root"
  host="${RELEASE_E2E_HOST:-$(bash "$dh" pick x86)}"
  case "$host" in
    mars) target=devshell@192.168.0.100 ;;
    nas) target=rom@192.168.0.10 ;;
    *) die "host [$host] is not an x86 docker host the runner knows (mars, nas). Is docker down on all of them? Try: bash $dh hosts" ;;
  esac
  info="$(bash "$dh" d "$host" info --format '{{.MemTotal}} {{.NCPU}} {{.MemoryLimit}} {{.SwapLimit}} {{.CPUCfsQuota}}')" \
    || die "docker on $host did not answer. Host down? Pick another with RELEASE_E2E_HOST=mars|nas."
  # shellcheck disable=SC2086
  set -- $info
  [ "$#" = 5 ] || die "docker on $host answered [$info], not five fields (memory, cpus, MemoryLimit, SwapLimit, CPUCfsQuota)."
  # A release run without a working limit can swap the host into the ground, and
  # docker only warns and carries on. Refuse, name it, and let the other host be picked.
  for cap in "MemoryLimit=$3" "SwapLimit=$4" "CPUCfsQuota=$5"; do
    [ "${cap#*=}" = true ] || die "docker on $host reports ${cap%%=*}=${cap#*=}, so the memory, swap and CPU fence would not hold. Pick another host with RELEASE_E2E_HOST=mars|nas."
  done
  mem_mb=$(( $1 * 6 / 10 / 1048576 )); [ "$mem_mb" -le 16384 ] || mem_mb=16384
  ncpu="$2"; cpus=$(( ncpu * 2 / 3 > 0 ? ncpu * 2 / 3 : 1 ))
  export CI_DOCKER_MEMORY="${RELEASE_E2E_MEMORY:-${mem_mb}m}"
  export CI_DOCKER_CPUS="${RELEASE_E2E_CPUS:-$cpus}"
  echo "==> release-e2e: $host ($target), memory $CI_DOCKER_MEMORY, no swap, cpus $CI_DOCKER_CPUS, tree $tree" >&2
  set +e
  bash "$ci_docker" --host "$target" --keep-on-failure .e2e-gate --deps bash -c "$cmd" 2>&1 | tee "$log"
  status=${PIPESTATUS[0]}
  set -e
fi

if [ "$status" -ne 0 ]; then
  echo "release-e2e: RED (exit $status). No stamp written. Log: $log" >&2
  kept="$(sed -n "s/^==> ci-docker: kept the failed run's artifacts in //p" "$log" | tail -n 1)"
  [ -z "$kept" ] || echo "release-e2e: the failed run's Playwright artifacts (reports, traces, screenshots) are in $kept" >&2
  # Real OOM and kill signals only: exit 137 (SIGKILL), docker's OOMKilled, the
  # kernel's "Out of memory: Killed process" and oom-kill lines, Go's "signal:
  # killed" and bash's "Killed" job line. A bare "oom" matched Antonboom in a
  # module download, and "memory" is in the fence's own lines.
  if [ "$status" = 137 ] || grep -qE 'OOMKilled|(^|[^A-Za-z])OOM([^A-Za-z]|$)|[Oo]ut of memory|oom-kill|signal: killed|(^|[^A-Za-z])Killed( |$)' "$log"; then
    echo "release-e2e: the log mentions OOM or a kill. The fence did its job; report it, do not retry in a loop." >&2
  fi
  exit "$status"
fi

tmp="$(mktemp "$dir/.stamp.XXXXXX")"
{
  echo "schema=1"
  echo "status=green"
  echo "tree=$tree"
  echo "commit=$(git rev-parse HEAD)"
  echo "command=$cmd"
  echo "host=$host"
  echo "time=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "gate_sha256=$(re_gate_hash)"
} >"$tmp"
mv "$tmp" "$dir/$tree.stamp"; tmp=""
echo "release-e2e: green. Stamped tree $tree ($dir/$tree.stamp)." >&2
