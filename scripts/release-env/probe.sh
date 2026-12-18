#!/usr/bin/env bash
# Is a host fit for a remote run right now? Measured, never guessed (docs/reference/release-env.md).
#
#   bash scripts/release-env/probe.sh <host>...      host: a name from scripts/release/gate-hosts.txt (mars, nas, mac)
#
# Per host, one throw-away alpine:3.20 container (--rm, --pull never, 1 CPU, 256 MiB, an anonymous
# volume on the daemon's data root) makes 50 fsync'd 4 KiB writes and one 64 MiB direct write, and
# reads /proc/pressure/io, which is the host's whole-system figure even from inside a container.
# MARS's Docker root and /work are an iSCSI LUN on the NAS's disks, and the fsync probe alone can't
# see that LUN, so probing mars also reads the NAS's pressure (one more container there).
#
# A host passes when the 50 writes take under PROBE_FSYNC_MAX_S (15) seconds, the 64 MiB write under
# PROBE_WRITE_MAX_S (5), "full avg60" is under PROBE_IO_AVG60_MAX (15), and for mars the NAS's "full
# avg60" is under PROBE_NAS_AVG60_MAX (60). Take two readings five minutes apart before a long run.
# Nothing is pulled (the image must be on the host already, bootstrap.sh prepull), and nothing is
# left behind. Exit 0 when every host passes, 1 when one doesn't, 2 on a usage error.
set -uo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
HOSTS_TABLE="$ROOT/scripts/release/gate-hosts.txt"
IMG=alpine:3.20
[ "$#" -gt 0 ] || { sed -n 2,4p "$0" >&2; exit 2; }

# An exported DOCKER_DEFAULT_PLATFORM makes the client ask an amd64 daemon for an arm64 image (or the reverse).
unset DOCKER_DEFAULT_PLATFORM
BOUND=()
if command -v timeout >/dev/null 2>&1; then BOUND=(timeout 300); elif command -v gtimeout >/dev/null 2>&1; then BOUND=(gtimeout 300); fi

hdocker() { # <host> <docker args...>: the host's daemon, over ssh unless it is this machine, at most 300 s
  local addr
  addr="$(awk -v h="$1" '$1 == "host" && $2 == h { print $3; exit }' "$HOSTS_TABLE")"
  shift
  if [ -z "$addr" ] || [ "$addr" = - ]; then "${BOUND[@]}" docker "$@"
  else DOCKER_HOST="ssh://$addr" "${BOUND[@]}" docker --context default "$@"; fi
}

under() { awk -v v="$1" -v m="$2" 'BEGIN { exit !(v != "" && v + 0 < m + 0) }'; }

# shellcheck disable=SC2016 # expanded by the container's shell
measure='cd /probe || exit 9
t0=$(cut -d" " -f1 /proc/uptime); i=0
while [ $i -lt 50 ]; do dd if=/dev/zero of=p.$i bs=4k count=1 conv=fsync 2>/dev/null || exit 9; i=$((i+1)); done
t1=$(cut -d" " -f1 /proc/uptime)
dd if=/dev/zero of=big bs=1M count=64 oflag=direct 2>/dev/null || exit 9; sync
t2=$(cut -d" " -f1 /proc/uptime)
awk -v a="$t0" -v b="$t1" -v c="$t2" "BEGIN { printf \"fsync50_s=%.2f write64M_s=%.2f\n\", b - a, c - b }"
sed -n "s/^full avg10=\([^ ]*\) avg60=\([^ ]*\) avg300=\([^ ]*\).*/io_full_avg10=\1 io_full_avg60=\2 io_full_avg300=\3/p" /proc/pressure/io 2>/dev/null'

run_probe() { # <host> <script>
  hdocker "$1" image inspect "$IMG" >/dev/null 2>&1 || { echo "error=$IMG is not on $1 (bootstrap.sh prepull there; the probe never pulls)"; return 1; }
  hdocker "$1" run --rm --pull never --name "retnd-release-env-probe-$$-$RANDOM" --label retnd.release-env=probe \
    --cpus 1 --memory 256m -v /probe "$IMG" sh -c "$2" 2>&1
}

get() { tr ' ' '\n' <<<"$1" | sed -n "s/^$2=//p" | head -n 1; }

worst=0
for h in "$@"; do
  out="$(run_probe "$h" "$measure")" || { echo "$h: FAIL the probe did not run: $(tail -n 1 <<<"$out")"; worst=1; continue; }
  line="$(tr '\n' ' ' <<<"$out")"
  echo "$h: $line"
  why=""
  fs="$(get "$line" fsync50_s)"; wr="$(get "$line" write64M_s)"; io="$(get "$line" io_full_avg60)"
  under "$fs" "${PROBE_FSYNC_MAX_S:-15}" || why="$why; 50 fsync'd writes took ${fs:-?} s (limit ${PROBE_FSYNC_MAX_S:-15})"
  under "$wr" "${PROBE_WRITE_MAX_S:-5}" || why="$why; the 64 MiB direct write took ${wr:-?} s (limit ${PROBE_WRITE_MAX_S:-5})"
  under "$io" "${PROBE_IO_AVG60_MAX:-15}" || why="$why; io full avg60 is ${io:-unreadable} (limit ${PROBE_IO_AVG60_MAX:-15})"
  if [ "$h" = mars ]; then
    nas="$(run_probe nas 'sed -n "s/^full avg10=\([^ ]*\) avg60=\([^ ]*\) avg300=\([^ ]*\).*/nas_io_full_avg10=\1 nas_io_full_avg60=\2 nas_io_full_avg300=\3/p" /proc/pressure/io')" || nas=""
    echo "$h: behind its LUN, $(tr '\n' ' ' <<<"${nas:-the NAS could not be read}")"
    nio="$(get "$(tr '\n' ' ' <<<"$nas")" nas_io_full_avg60)"
    under "$nio" "${PROBE_NAS_AVG60_MAX:-60}" || why="$why; the NAS behind the LUN reads full avg60 ${nio:-unreadable} (limit ${PROBE_NAS_AVG60_MAX:-60})"
  fi
  if [ -z "$why" ]; then echo "$h: PASS"; else echo "$h: FAIL ${why#; }"; worst=1; fi
done
exit "$worst"
