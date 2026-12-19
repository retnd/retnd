#!/usr/bin/env bash
set -uo pipefail

tools="$(cd "$(dirname "$0")/../.." && pwd)"
manifest="$tools/scripts/release/e2e-shards.txt"
table="$tools/scripts/release/e2e-hosts.txt"
usage() { echo "usage: run-e2e-shard.sh <shard> [--host <mars|nas>] [--out DIR]" >&2; exit 2; }

shard="${1:-}"; [ -n "$shard" ] || usage
shift
host=mars; out=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --host) [ "$#" -ge 2 ] || usage; host="$2"; shift 2 ;;
    --out) [ "$#" -ge 2 ] || usage; out="$2"; shift 2 ;;
    *) usage ;;
  esac
done
awk -v s="$shard" '/^[[:space:]]*(#|$)/ { next } $1 == s { found = 1 } END { exit !found }' "$manifest" \
  || { echo "run-e2e-shard: [$shard] is not a shard in scripts/release/e2e-shards.txt" >&2; usage; }
case "$host" in
  mars) target=devshell@192.168.0.100 ;;
  nas) target=rom@192.168.0.10 ;;
  mercury) echo "run-e2e-shard: mercury is refused: release e2e shards stay off it (benchmarks own it, through bench-queue.sh)" >&2; exit 2 ;;
  mac) echo "run-e2e-shard: the release e2e does not run on the Mac: the rig's image is amd64 and the stamp only accepts mars and nas" >&2; exit 2 ;;
  *) echo "run-e2e-shard: unknown host [$host] (mars, nas)" >&2; usage ;;
esac

case "$shard" in
  two-machine) cmd="bash scripts/ci-local.sh --shard two-machine"; inner="two-machine"; class_report=0 ;;
  core-machines)
    cmd="(cd core && GOWORK=off go test -race -count=1 -run '^\$' ./tests/crashmatrix/... ./tests/sftpintegration/... ./tests/sshexecintegration/... ./tests/miniointegration/... ./tests/conformance/... ./tests/machinegate/... ./tests/containerhooks/... ./tests/logpipeline/...) && bash scripts/ci-local.sh --shard core-docker"
    inner="core-docker"; class_report=0 ;;
  rig-workflow|rig-rest) cmd="bash scripts/e2e/run-tests-repo-gate.sh --shard $shard"; inner=""; class_report=1 ;;
  suite-w) cmd="bash scripts/e2e/run-tests-repo-gate.sh --suite-w"; inner=""; class_report=0 ;;
  suite-d) cmd="bash scripts/e2e/run-tests-repo-gate.sh --suite-d"; inner=""; class_report=0 ;;
  *) cmd="bash scripts/e2e/run-tests-repo-gate.sh --shard $shard"; inner=""; class_report=0 ;;
esac

root="$(git rev-parse --show-toplevel)" || { echo "run-e2e-shard: not in a git tree" >&2; exit 2; }
cd "$root" || exit 2
[ -n "$out" ] || out="${RETND_E2E_OUT:-${TMPDIR:-/tmp}/retnd-e2e-shard-runs}"
mkdir -p "$out" || exit 2
out="$(cd "$out" && pwd -P)"
gitdir="$(cd "$(git rev-parse --git-common-dir)" && pwd -P)"
case "$out/" in
  "$gitdir"/*) ;;
  "$(cd "$root" && pwd -P)"/*) echo "run-e2e-shard: --out $out is inside the tree, which it would make dirty" >&2; exit 2 ;;
esac
resultf="$out/$shard.result"; reportf="$out/$shard.shard.json"; blockf="$out/$shard.report-block"; progress="$out/$shard.progress"
rm -f "$resultf" "$resultf.tmp" "$reportf" "$blockf"
: > "$progress"
started_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"; t0="$(date +%s)"

write_result() {
  {
    echo "shard=$shard"; echo "host=$host"; echo "command=$cmd"
    echo "started_at=$started_at"; echo "duration_s=$(( $(date +%s) - t0 ))"
    echo "exit=$1"; echo "status=$2"; echo "reason=$3"
  } > "$resultf.tmp" && mv "$resultf.tmp" "$resultf"
}
child=""; marker="$out/$shard.stalled"; rm -f "$marker"
incomplete() {
  echo "==> ci-local: INCOMPLETE (shard $shard). run-e2e-shard: $1"
  write_result "${2:--}" incomplete "$1"; exit 3
}
remove_run() {
  [ -n "${run_id:-}" ] || return 0
  local id ids=() nets=() gone=0
  while IFS= read -r id; do [ -z "$id" ] || ids+=("$id"); done < <(bash "$dh" d "$host" ps -aq --filter "label=retnd.run=$run_id" 2>/dev/null)
  [ "${#ids[@]}" = 0 ] || bash "$dh" d "$host" rm -f "${ids[@]}" >/dev/null 2>&1
  while IFS= read -r id; do [ -z "$id" ] || nets+=("$id"); done < <(bash "$dh" d "$host" network ls -q --filter "label=retnd.run=$run_id" 2>/dev/null)
  for id in ${nets[@]+"${nets[@]}"}; do bash "$dh" d "$host" network rm "$id" >/dev/null 2>&1 && gone=$((gone + 1)); done
  [ "${#ids[@]}" = 0 ] && [ "$gone" = 0 ] || echo "==> run-e2e-shard: removed ${#ids[@]} container(s) and $gone network(s) left by run $run_id on $host"
}
on_signal() {
  if [ -n "$child" ]; then
    kill -TERM "$child" 2>/dev/null
    waited=0
    while kill -0 "$child" 2>/dev/null && [ "$waited" -lt "${grace_s:-60}" ]; do sleep 1; waited=$((waited + 1)); done
    kill -KILL "$child" 2>/dev/null
  fi
  remove_run
  incomplete "interrupted"
}
trap on_signal INT TERM HUP

[ -z "$(git status --porcelain)" ] \
  || incomplete "the working tree is dirty. Commit or stash first: the shard has to run the committed tree"
[ -z "${RCM_CI_PLATFORM:-}" ] || [ "$RCM_CI_PLATFORM" = linux/amd64 ] \
  || incomplete "RCM_CI_PLATFORM=$RCM_CI_PLATFORM would run emulated on $host, which is linux/amd64 native"

dh="${DH_SH:-/Users/rom/workspace/dh.sh}"
run_id="e2e-$shard-$$-$(date +%s)"
info="$(bash "$dh" d "$host" info --format '{{.MemTotal}} {{.NCPU}} {{.MemoryLimit}} {{.SwapLimit}} {{.CPUCfsQuota}}')" \
  || incomplete "docker on $host did not answer"
set -- $info
[ "$#" = 5 ] || incomplete "docker on $host answered [$info], not five fields"
for cap in "MemoryLimit=$3" "SwapLimit=$4" "CPUCfsQuota=$5"; do
  [ "${cap#*=}" = true ] || incomplete "docker on $host reports ${cap%%=*}=${cap#*=}, so the memory, swap and CPU fence would not hold"
done
est="$(python3 "$tools/scripts/bdtools/release/gate_shards.py" place --manifest "$manifest" --hosts-table "$table" | awk -v s="$shard" '$1==s {sub("est_min=","",$4); print $4}')"
klass="$(python3 "$tools/scripts/bdtools/release/gate_shards.py" place --manifest "$manifest" --hosts-table "$table" | awk -v s="$shard" '$1==s {print $2}')"
if [ "$klass" = exclusive ]; then
  mem_mb=$(( $1 * 4 / 10 / 1048576 )); [ "$mem_mb" -le 16384 ] || mem_mb=16384
  cpus=$(( $2 / 2 )); [ "$cpus" -ge 1 ] || cpus=1
else
  mem_mb=$(( $1 * 12 / 100 / 1048576 )); [ "$mem_mb" -ge 4096 ] || mem_mb=4096; [ "$mem_mb" -le 6144 ] || mem_mb=6144
  cpus=$(( $2 / 6 )); [ "$cpus" -ge 2 ] || cpus=2
fi
export CI_DOCKER_MEMORY="${CI_DOCKER_MEMORY:-${mem_mb}m}" CI_DOCKER_CPUS="${CI_DOCKER_CPUS:-$cpus}"
stall_s="${RETND_E2E_STALL_S:-1200}"
case "$shard" in
  suite-c) floor_s=3600 ;;
  suite-w) floor_s=2400 ;;
  suite-d) floor_s=3000 ;;
  *) floor_s=1200 ;;
esac
cap_s="${RETND_E2E_CAP_S:-$(( est * 120 > floor_s ? est * 120 : floor_s ))}"
poll_s="${RETND_E2E_POLL_S:-15}"
grace_s="${RETND_E2E_GRACE_S:-60}"
echo "==> run-e2e-shard: $shard on $host ($target), $klass, memory $CI_DOCKER_MEMORY, no swap, cpus $CI_DOCKER_CPUS, stall $stall_s s, cap $cap_s s"

mtime_of() { stat -c %Y "$1" 2>/dev/null || stat -f %m "$1" 2>/dev/null || echo 0; }
watchdog() {
  local began now idle
  began="$(date +%s)"
  while kill -0 "$child" 2>/dev/null; do
    sleep "$poll_s"
    now="$(date +%s)"; idle=$(( now - $(mtime_of "$progress") ))
    if [ "$idle" -gt "$stall_s" ]; then
      echo "no output for ${idle}s" > "$marker"
    elif [ $(( now - began )) -gt "$cap_s" ]; then
      echo "past ${cap_s}s" > "$marker"
    else
      continue
    fi
    kill -TERM "$child" 2>/dev/null
    waited=0
    while kill -0 "$child" 2>/dev/null && [ "$waited" -lt "$grace_s" ]; do sleep 1; waited=$((waited + 1)); done
    kill -KILL "$child" 2>/dev/null
    return
  done
}

export CI_DOCKER_REPO="$root"
ci_docker="${CI_DOCKER_SH:-$tools/scripts/ci-docker.sh}"
exec 3> >(awk -v b="==> e2e-shard-report: begin" -v e="==> e2e-shard-report: end" -v blk="$blockf" -v prog="$progress" '
  $0 == b { inblock = 1; next }
  $0 == e { inblock = 0; next }
  inblock { print > blk; fflush(blk); next }
  { print; print > prog; fflush(prog); fflush() }')
awkpid=$!
RCM_CI_PLATFORM=linux/amd64 RETND_RUN_ID="$run_id" bash "$ci_docker" --host "$target" --keep-on-failure .e2e-gate --deps bash -c "echo \"==> toolchain: go \$(go env GOVERSION)\" && $cmd" >&3 2>&1 &
child=$!
watchdog &
dog=$!
wait "$child"
rc=$?
kill "$dog" 2>/dev/null
wait "$dog" 2>/dev/null
child=""
exec 3>&-
wait "$awkpid" 2>/dev/null
wait
remove_run

if [ -s "$marker" ]; then
  why="$(cat "$marker")"
  echo "==> stall watchdog: STALLED: $shard ($why)"
  incomplete "the stall watchdog stopped the shard ($why)" "$rc"
fi

if [ "$rc" = 0 ] && [ "$class_report" = 1 ]; then
  python3 "$tools/scripts/bdtools/e2e/merge_reports.py" unpack "$blockf" "$reportf" --host "$host" ${RETND_E2E_TREE:+--tree "$RETND_E2E_TREE"} \
    || incomplete "the shard exited 0 but left no usable report for the merge" "$rc"
fi
if [ "$rc" = 0 ] && [ -n "$inner" ]; then
  [ "$(grep '^==> ci-local: ' "$progress" | tail -n 1)" = "==> ci-local: ok (shard $inner)" ] \
    || incomplete "exit 0 without ==> ci-local: ok (shard $inner)" "$rc"
fi
if [ "$rc" = 0 ]; then
  echo "==> ci-local: ok (shard $shard)"
  write_result "$rc" ok "shard ok"; exit 0
fi
if [ "$rc" != 3 ] && [ "$rc" -lt 128 ]; then
  if grep -q '^ci-docker: ' "$progress"; then
    incomplete "ci-docker.sh itself stopped before the shard could run: $(grep '^ci-docker: ' "$progress" | tail -n 1)" "$rc"
  fi
  echo "==> ci-local: FAILED (shard $shard)"
  write_result "$rc" failed "exit $rc"; exit 1
fi
incomplete "exit $rc without a verdict (INCOMPLETE, killed or dropped)" "$rc"
