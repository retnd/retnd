#!/usr/bin/env bash
# Self-test for the remote mode of scripts/ci-docker.sh (#1267).
#
# The defect: the gate bind-mounts paths under the repo, and a daemon on
# another machine reads those paths from ITS disk. Pointing DOCKER_HOST at
# one used to give empty mounts and a gate that judged nothing, with no
# error. Remote mode has to ship the tree to the machine the daemon runs
# on, run the same gate there, hand back its exit status, and leave the
# machine as it found it.
#
# Driven the way the other gate shell tests are: stand-ins for docker,
# rsync, tar and ssh on PATH that log what they were asked to do and answer
# from environment variables. Nothing here talks to a daemon or a network.
# What this proves is the script's behaviour (what it asks for, in what
# order, and what it returns); it does not prove a real remote run works.
#
# Every refusal is paired with a control, because "nothing ran" is also
# true when the script fell over before it started.
set -uo pipefail

repo_root="$(cd "$(dirname "$0")/../.." && pwd)"
script="$repo_root/scripts/ci-docker.sh"

work="$(mktemp -d "${TMPDIR:-/tmp}/ci-docker-remote.XXXXXX")"
case "$work" in /*/ci-docker-remote.*) ;; *) echo "refusing odd sandbox $work" >&2; exit 1 ;; esac
trap 'rm -rf "$work"' EXIT

checks=0
failures=0
pass() { checks=$((checks + 1)); echo "    ok   $1"; }
fail() { checks=$((checks + 1)); failures=$((failures + 1)); echo "    FAIL $1"; [ -z "${2:-}" ] || echo "         | $2"; }

# --- stand-ins --------------------------------------------------------------
bin="$work/bin"; log="$work/log"
mkdir -p "$bin" "$log"

cat > "$bin/docker" <<'SH'
#!/usr/bin/env bash
echo "DOCKER_HOST=${DOCKER_HOST:-} docker $*" >> "$FAKE_LOG/docker"
if [ -n "${FAKE_IMAGE_GONE_AFTER_RUNS:-}" ]; then
  runs="$(cat "$FAKE_LOG/vanish-runs" 2>/dev/null || echo 0)"
  case "$1" in
    build) touch "$FAKE_LOG/vanish-rebuilt" ;;
    run)
      runs=$((runs + 1)); echo "$runs" > "$FAKE_LOG/vanish-runs"
      if [ "$runs" -gt "$FAKE_IMAGE_GONE_AFTER_RUNS" ] && [ ! -f "$FAKE_LOG/vanish-rebuilt" ]; then
        echo "Unable to find image 'retnd-ci:gone' locally" >&2
        exit 125
      fi ;;
    image)
      if [ "$runs" -ge "$FAKE_IMAGE_GONE_AFTER_RUNS" ] && [ ! -f "$FAKE_LOG/vanish-rebuilt" ]; then exit 1; fi
      exit 0 ;;
  esac
fi
case "$1 ${2:-}" in
  "image inspect") [ "${FAKE_IMAGE:-0}" = 1 ]; exit $? ;;
  "volume ls") printf '%s' "${FAKE_VOLUMES:-}"; exit 0 ;;
  "volume rm"|"rmi "*) [ "${FAKE_RM_FAIL:-0}" != 1 ]; exit $? ;;
  "info --format")
    case "$3" in
      *NCPU*) printf '%s %s %s\n' "${FAKE_NCPU-8}" "${FAKE_MEMTOTAL-34359738368}" "${FAKE_SWAPLIMIT-true}"; exit 0 ;;
    esac
    printf '%s\n' "${FAKE_DAEMON_OS-Docker Desktop}"; exit 0 ;;
esac
case "$*" in *"stat -c %g /var/run/docker.sock"*) printf '%s\n' "${FAKE_SOCK_GID-0}"; exit 0 ;; esac
case "$*" in *"test -f "*"/scripts/ci-local.sh"*) [ "${FAKE_MOUNT_EMPTY:-0}" != 1 ]; exit $? ;; esac
case "$1 ${2:-} ${3:-}" in
  "ps -aq --filter") printf '%s\n' ${FAKE_RUN_LEFTOVERS:-}; exit 0 ;;
  "network ls -q") printf '%s\n' ${FAKE_RUN_NETWORKS:-}; exit 0 ;;
esac
case "$*" in *"bash scripts/ci-local.sh"*) [ -z "${FAKE_GATE_SLEEP:-}" ] || sleep "$FAKE_GATE_SLEEP"; exit "${FAKE_GATE_RC:-0}" ;; esac
exit 0
SH
cat > "$bin/rsync" <<'SH'
#!/usr/bin/env bash
echo "rsync $*" >> "$FAKE_LOG/rsync"
case "$*" in *--files-from=-*) tr '\0' '\n' >> "$FAKE_LOG/rsync-list" ;; esac
if [ "${FAKE_RSYNC_FAIL:-0}" = 1 ]; then
  echo 'rsync: [Receiver] ERROR: cannot stat destination "rom/workspace/x/repo/" (in home): Not a directory (20)' >&2
  exit 3
fi
exit 0
SH
cat > "$bin/tar" <<'SH'
#!/usr/bin/env bash
echo "tar $*" >> "$FAKE_LOG/tar"
# FAKE_REAL_TAR=1: the keep-on-failure cases (R19) need real archives.
[ "${FAKE_REAL_TAR:-0}" != 1 ] || exec /usr/bin/tar "$@"
case "$*" in *" -T -"*) tr '\0' '\n' >> "$FAKE_LOG/tar-list" ;; esac
exit 0
SH
cat > "$bin/ssh" <<'SH'
#!/usr/bin/env bash
cmd="${*: -1}"
echo "ssh $*" >> "$FAKE_LOG/ssh"
case "$cmd" in
  # FAKE_REMOTE_REPO stands in for the scratch copy's repo on the remote disk:
  # a command that packs files up there (R19) runs here against that directory.
  *"tar -c"*)
    if [ -n "${FAKE_REMOTE_REPO:-}" ]; then
      [ "${FAKE_KEEP_FAIL:-0}" != 1 ] || { echo "ssh: connection reset" >&2; exit 255; }
      bash -c "$(printf '%s' "$cmd" | sed -E "s#/home/fake/workspace/nas-work/ci-docker-[0-9]+-[0-9]+/repo#$FAKE_REMOTE_REPO#g")"
      exit $?
    fi ;;
  *"stat -f -c %T /tmp"*) [ "${FAKE_TMP_FS:-ext4}" != tmpfs ] || echo tmpfs ;;
  *"command -v docker"*) echo "${FAKE_REMOTE_DOCKER:-docker}" ;;
  *"id -u"*) echo "${FAKE_UID:-1000}" ;;
  *"id -g"*) echo "${FAKE_GID:-1000}" ;;
  *'$HOME'*) printf '%s' "/home/fake" ;;
  *"df -Pk"*) printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/x 999999999 1 %s 1%% /work\n' "${FAKE_AVAIL_KB:-99999999}" ;;
  *"cat >"*) { echo "--- stdin for: $cmd"; cat; } >> "$FAKE_LOG/ssh-stdin" ;;
esac
exit 0
SH
# `uname -s` answers FAKE_UNAME_S, so a Mac's local mode can be told from a Linux box's.
cat > "$bin/uname" <<'SH'
#!/bin/sh
if [ "$*" = "-s" ] && [ -n "${FAKE_UNAME_S:-}" ]; then echo "$FAKE_UNAME_S"; exit 0; fi
exec /usr/bin/uname "$@"
SH
chmod +x "$bin"/*

# Runs the real script with the stand-ins first on PATH. $1.. are the
# script's arguments; the environment is whatever the caller exports.
run_script() {
  : > "$log/docker"; : > "$log/rsync"; : > "$log/tar"; : > "$log/ssh"; : > "$log/ssh-stdin"; : > "$log/rsync-list"; : > "$log/tar-list"
  env -u DOCKER_HOST -u CI_DOCKER_HOST -u RETND_RUN_ID FAKE_LOG="$log" PATH="$bin:$PATH" "$@" > "$work/out" 2>&1
  echo $? > "$work/rc"
}
rc() { cat "$work/rc"; }
gate_line() { grep 'bash scripts/ci-local.sh' "$log/docker" || true; }

host="ssh://runner@builder.example"

# --- R0 control: local mode is unchanged ------------------------------------
run_script bash "$script" --fast
if [ "$(rc)" = 0 ] && [ -z "$(cat "$log/ssh" "$log/rsync" "$log/tar")" ] \
   && gate_line | grep -- "-v $repo_root:$repo_root" >/dev/null && ! grep -q 'DOCKER_HOST=ssh' "$log/docker"; then
  pass "R0 without a host the gate runs locally, mounts the repo at its own path, and touches no ssh or rsync"
else
  fail "R0 local mode is unchanged" "rc=$(rc) $(head -c 400 "$work/out")"
fi

# --- R0b the gate learns which OS the run started on (#1588) -----------------
# Inside the container `uname -s` is always Linux, so the Mac rule for the
# Chromium lane (heavy steps stay off the Mac) has to be told. Local mode
# says what this machine is; a remote run is on the daemon's machine, never
# this one, so it says Linux whatever this machine is.
run_script env FAKE_UNAME_S=Darwin bash "$script" --fast
if [ "$(rc)" = 0 ] && gate_line | grep -- ' RETND_GATE_HOST_OS=Darwin ' >/dev/null; then
  pass "R0b a local run on a Mac hands the gate RETND_GATE_HOST_OS=Darwin"
else
  fail "R0b a local run on a Mac names Darwin" "rc=$(rc) $(gate_line)"
fi
run_script env FAKE_UNAME_S=Linux bash "$script" --fast
if [ "$(rc)" = 0 ] && gate_line | grep -- ' RETND_GATE_HOST_OS=Linux ' >/dev/null; then
  pass "R0b control: a local run on Linux says Linux"
else
  fail "R0b control: Linux says Linux" "rc=$(rc) $(gate_line)"
fi
run_script env FAKE_UNAME_S=Darwin bash "$script" --host "ssh://runner@builder.example" --fast
if [ "$(rc)" = 0 ] && gate_line | grep -- ' RETND_GATE_HOST_OS=Linux ' >/dev/null && ! gate_line | grep 'RETND_GATE_HOST_OS=Darwin' >/dev/null; then
  pass "R0b a remote run from a Mac says Linux: the gate is not on the Mac"
else
  fail "R0b a remote run says Linux" "rc=$(rc) $(gate_line)"
fi

# --- R1 remote: daemon, mounts, platform, arguments --------------------------
run_script bash "$script" --host "$host" --fast
gl="$(gate_line)"
if [ "$(rc)" = 0 ] && [ -n "$gl" ]; then
  pass "R1a a remote run reaches the gate"
else
  fail "R1a a remote run reaches the gate" "rc=$(rc) $(head -c 400 "$work/out")"
fi
# One line per call starts with DOCKER_HOST=; the others are the rest of a
# multi-line `bash -c` script (prepare, bootstrap) and name no daemon.
if grep -q '^DOCKER_HOST=' "$log/docker" && ! grep '^DOCKER_HOST=' "$log/docker" | grep -v '^DOCKER_HOST=ssh://runner@builder.example ' | grep . >/dev/null; then
  pass "R1b every docker call is made against the remote daemon"
else
  fail "R1b every docker call is made against the remote daemon" "$(grep '^DOCKER_HOST=' "$log/docker" | grep -v '^DOCKER_HOST=ssh://runner@builder.example ' | head -3)"
fi
if ! printf '%s' "$gl" | grep -- "$repo_root" >/dev/null; then
  pass "R1c the gate mounts the copy on the remote disk, never the local repo path"
else
  fail "R1c the gate mounts the copy on the remote disk" "$gl"
fi
if printf '%s' "$gl" | grep -- '--user 1000:1000' >/dev/null && printf '%s' "$gl" | grep -- '--platform linux/amd64' >/dev/null \
   && printf '%s' "$gl" | grep -- 'scripts/ci-local.sh --fast' >/dev/null; then
  pass "R1d it runs as the remote user's uid and gid, defaults to amd64, and passes the gate's own flags through"
else
  fail "R1d remote uid, platform and flag pass-through" "$gl"
fi
if grep -q '^ssh .*runner@builder.example' "$log/ssh" && ! grep -q 'ssh://' "$log/ssh"; then
  pass "R1e ssh is given user@host, not the URL"
else
  fail "R1e ssh is given user@host" "$(head -3 "$log/ssh")"
fi

# --- R2 the gate's exit status comes back -----------------------------------
for code in 0 1 3 7; do
  run_script env FAKE_GATE_RC=$code bash "$script" --host "$host"
  if [ "$(rc)" = "$code" ]; then
    pass "R2 gate exit $code is the script's exit $code"
  else
    fail "R2 gate exit $code is the script's exit $code" "got $(rc)"
  fi
done

# --- R3 the host is left as it was found ------------------------------------
# A scratch copy is removed from inside a container (the tree is written by
# containers), on success and on failure alike, and an image this run built
# goes with it; an image that was already there stays.
for code in 0 5; do
  run_script env FAKE_GATE_RC=$code FAKE_IMAGE=0 bash "$script" --host "$host"
  if grep -qE 'docker run .*rm -rf -- /ws/ci-docker-' "$log/docker" && grep -q 'docker rmi retnd-ci:' "$log/docker"; then
    pass "R3 (gate exit $code) the scratch copy and the image this run built are removed"
  else
    fail "R3 (gate exit $code) cleanup of scratch copy and built image" "$(cat "$log/docker")"
  fi
done
run_script env FAKE_IMAGE=1 bash "$script" --host "$host"
if ! grep -q 'docker rmi' "$log/docker" && grep -qE 'rm -rf -- /ws/ci-docker-' "$log/docker"; then
  pass "R3 an image that was already on the host is kept, the scratch copy still goes"
else
  fail "R3 a pre-existing image is kept" "$(cat "$log/docker")"
fi
run_script env FAKE_VOLUMES=$'rcm-ci-u1000-gocache\n' bash "$script" --host "$host"
if grep -q 'docker volume rm' "$log/docker" && ! grep 'docker volume rm' "$log/docker" | grep 'u1000-gocache' >/dev/null; then
  pass "R3 cache volumes this run created are dropped, one that existed before is not touched"
else
  fail "R3 volume cleanup" "$(grep volume "$log/docker")"
fi
run_script env CI_DOCKER_KEEP_CACHE=1 bash "$script" --host "$host"
if ! grep -q 'docker volume rm' "$log/docker" && ! grep -q 'docker rmi' "$log/docker"; then
  pass "R3 CI_DOCKER_KEEP_CACHE=1 keeps the image and the volumes"
else
  fail "R3 CI_DOCKER_KEEP_CACHE=1" "$(cat "$log/docker")"
fi

# --- R4 a short disk is refused before anything is sent ---------------------
run_script env FAKE_AVAIL_KB=1048576 bash "$script" --host "$host"
if [ "$(rc)" != 0 ] && [ -z "$(cat "$log/rsync")" ] && [ -z "$(gate_line)" ] && grep -qi 'free' "$work/out"; then
  pass "R4a with 1 GiB free the run refuses, says why, sends nothing and runs no gate"
else
  fail "R4a short disk refusal" "rc=$(rc) $(head -c 300 "$work/out")"
fi
run_script env FAKE_AVAIL_KB=1048576 CI_DOCKER_MIN_FREE_MB=512 bash "$script" --host "$host"
if [ "$(rc)" = 0 ] && [ -n "$(gate_line)" ]; then
  pass "R4b control: the same disk passes when the floor is lowered, so R4a failed on space"
else
  fail "R4b control for the disk floor" "rc=$(rc) $(head -c 300 "$work/out")"
fi

# --- R5 nothing secret travels, nothing secret stays ------------------------
# A fixture checkout, so the file list is known: a tracked source file whose
# name contains "token", a tracked .npmrc, an untracked .env, and an ignored
# node_modules. The script copy sits in the fixture because it finds the
# Dockerfile and pins beside itself.
fx="$work/fx"
mkdir -p "$fx/scripts/ci" "$fx/src" "$fx/node_modules/dep"
cp "$script" "$fx/scripts/ci-docker.sh"
cp "$repo_root/scripts/ci/Dockerfile" "$repo_root/scripts/ci/pins.env" "$fx/scripts/ci/"
printf 'package x\n' > "$fx/src/token.go"
printf '//registry:_authToken=abc\n' > "$fx/.npmrc"
printf 'SECRET=1\n' > "$fx/.env"
printf 'x\n' > "$fx/node_modules/dep/index.js"
mkdir -p "$fx/container"
printf 'EXAMPLE=1\n' > "$fx/container/.env.example"
printf 'LOCAL=1\n' > "$fx/.env.local"
printf 'PROD=1\n' > "$fx/.env.prod"
printf 'node_modules/\n.env.prod\n' > "$fx/.gitignore"
git -C "$fx" init -q
git -C "$fx" add scripts src .npmrc .gitignore container
git -C "$fx" -c user.name=t -c user.email=t@t commit -q -m fixture --no-verify
fx_script="$fx/scripts/ci-docker.sh"

run_script env GITHUB_TOKEN=tok-should-not-travel NPM_TOKEN=npm-should-not-travel bash "$fx_script" --host "$host"
list="$(cat "$log/rsync-list")"
if printf '%s\n' "$list" | grep -x 'src/token.go' >/dev/null && printf '%s\n' "$list" | grep -x 'scripts/ci-docker.sh' >/dev/null; then
  pass "R5a the file list comes from git, so a source file called token.go is sent"
else
  fail "R5a the file list comes from git" "rc=$(rc) list=[$list] $(head -c 300 "$work/out")"
fi
if ! printf '%s\n' "$list" | grep -E '^(\.env|\.npmrc|node_modules/.*)$' >/dev/null; then
  pass "R5b .env (untracked), .npmrc (tracked) and the ignored node_modules are left out of the list"
else
  fail "R5b secrets and node_modules are left out" "$list"
fi
if printf '%s\n' "$list" | grep -x 'container/.env.example' >/dev/null; then
  pass "R5g a tracked .env.example is sent (a self-test copies it)"
else
  fail "R5g a tracked .env.example is sent" "$list"
fi
if ! printf '%s\n' "$list" | grep -E '(^|/)\.env(\.local|\.prod)$' >/dev/null; then
  pass "R5h an untracked .env.local and an ignored .env.prod are never sent"
else
  fail "R5h untracked or ignored .env files are never sent" "$list"
fi
if ! cat "$log"/ssh "$log"/ssh-stdin "$log"/rsync "$log"/docker | grep should-not-travel >/dev/null; then
  pass "R5f a token in the caller's environment appears in no ssh, rsync or docker argument"
else
  fail "R5f token leaked into an argument" "$(grep -l should-not-travel "$log"/*)"
fi
if ! grep -qE -- ' (-e|--env|--env-file)[ =]' "$log/docker"; then
  pass "R5c the gate container is given no environment variables"
else
  fail "R5c the gate container is given no environment" "$(grep -- "--env" "$log/docker" | head -2)"
fi
if grep -q 'gitdir: ' "$log/ssh-stdin" && ! grep -q 'url = ' "$log/ssh-stdin"; then
  pass "R5d the remote git config is a minimal one written fresh, so remote URLs and credentials in .git/config do not travel"
else
  fail "R5d remote git config is written fresh" "$(cat "$log/ssh-stdin")"
fi
if grep -F -- '--exclude=config' "$log/rsync" | grep -F -- '--exclude=hooks' >/dev/null; then
  pass "R5e the local .git/config and hooks are excluded from the sync"
else
  fail "R5e the local .git/config and hooks are excluded from the sync" "$(cat "$log/rsync")"
fi

# --- R5i the NAS receiver rejects the default sync -----------------------------
# The NAS's rsync is a restricted receiver (a daemon-style wrapper whose
# module root is the account's home) and answers "Not a directory" for the
# absolute destination. The default sync has to fall back to tar, say why,
# and still succeed. Control: where rsync works, tar is never used.
run_script env FAKE_RSYNC_FAIL=1 bash "$script" --host "$host"
if [ "$(rc)" = 0 ] && [ -s "$log/tar-list" ] && grep -q 'falling back to tar' "$work/out" \
   && gate_line | grep . >/dev/null; then
  pass "R5i a refused rsync falls back to tar with a message, and the gate still runs"
else
  fail "R5i a refused rsync falls back to tar" "rc=$(rc) $(head -c 400 "$work/out")"
fi
run_script bash "$script" --host "$host"
if [ "$(rc)" = 0 ] && [ ! -s "$log/tar" ] && ! grep -q 'falling back' "$work/out"; then
  pass "R5j control: when rsync works it is used alone and tar is not touched"
else
  fail "R5j control: rsync alone when it works" "rc=$(rc) $(head -2 "$log/tar")"
fi
run_script env FAKE_RSYNC_FAIL=1 CI_DOCKER_SYNC=tar bash "$script" --host "$host"
if [ "$(rc)" = 0 ] && [ ! -s "$log/rsync" ]; then
  pass "R5k CI_DOCKER_SYNC=tar never calls rsync"
else
  fail "R5k CI_DOCKER_SYNC=tar never calls rsync" "rc=$(rc) $(head -2 "$log/rsync")"
fi

# --- R6 the host string is validated ----------------------------------------
for bad in 'x; touch /tmp/pwned' 'ssh://nouser' 'tcp://u@h' '$(id)@h' 'u@h h2' ''; do
  run_script bash "$script" --host "$bad" --fast
  if [ "$(rc)" != 0 ] && [ -z "$(cat "$log/ssh" "$log/rsync" "$log/docker")" ]; then
    pass "R6 host [$bad] is refused before anything runs"
  else
    fail "R6 host [$bad] is refused" "rc=$(rc) $(cat "$log/ssh" | head -2)"
  fi
done
for good in 'u@h' 'ssh://u@h' 'ssh://u@h.example:2222' 'devshell@192.168.0.100'; do
  run_script bash "$script" --host "$good"
  if [ "$(rc)" = 0 ]; then pass "R6 control: host [$good] is accepted"; else fail "R6 control: host [$good] is accepted" "rc=$(rc) $(head -c 200 "$work/out")"; fi
done

# --- R6b the gate container is resource-limited (#1373) ----------------------
# A memory limit, no swap (memory-swap equal to memory) and a CPU quota, so one
# gate run cannot take the machine down with it. The env vars move the numbers.
run_script bash "$script" --fast
mem="$(gate_line | sed -nE 's/.*--memory[ =]([0-9]+[gGmM]).*/\1/p' | head -1)"
if [ -n "$mem" ] && gate_line | grep -E -- "--memory-swap[ =]$mem( |\$)" >/dev/null \
   && gate_line | grep -E -- '--cpus[ =][0-9.]+' >/dev/null; then
  pass "R6b the gate container gets a memory limit, memory-swap equal to it, and a cpu quota"
else
  fail "R6b the gate container gets a memory limit, no swap and a cpu quota" "$(gate_line | head -c 500)"
fi
run_script env CI_DOCKER_MEMORY=3g CI_DOCKER_CPUS=2 bash "$script" --fast
if gate_line | grep -E -- '--memory[ =]3g' >/dev/null && gate_line | grep -E -- '--memory-swap[ =]3g' >/dev/null && gate_line | grep -E -- '--cpus[ =]2( |$)' >/dev/null; then
  pass "R6b CI_DOCKER_MEMORY and CI_DOCKER_CPUS set the limits"
else
  fail "R6b CI_DOCKER_MEMORY and CI_DOCKER_CPUS set the limits" "$(gate_line | head -c 500)"
fi

# --- R6c the limits follow what the daemon has (#1373 panel) ------------------
# Docker refuses --cpus above the daemon's CPU count, so a small Docker Desktop
# VM would fail every gate run. The numbers are clamped to `docker info`, the
# flags sit in their own fence, and a pids limit comes with them.
run_script env FAKE_NCPU=4 bash "$script" --fast
if gate_line | grep -E -- '--cpus[ =]4( |$)' >/dev/null && gate_line | grep -E -- '--pids-limit[ =]4096( |$)' >/dev/null; then
  pass "R6c a daemon with 4 CPUs gets --cpus 4 (the default 6 is clamped) and --pids-limit 4096"
else
  fail "R6c the cpu quota is clamped to the daemon's NCPU" "$(gate_line | head -c 500)"
fi
run_script env FAKE_NCPU=4 CI_DOCKER_CPUS=2 bash "$script" --fast
if gate_line | grep -E -- '--cpus[ =]2( |$)' >/dev/null; then
  pass "R6c a quota below the daemon's CPU count is kept as asked"
else
  fail "R6c a lower CI_DOCKER_CPUS is kept" "$(gate_line | head -c 500)"
fi
run_script env FAKE_MEMTOTAL=2147483648 bash "$script" --fast
if gate_line | grep -E -- '--memory[ =]2147483648( |$)' >/dev/null && gate_line | grep -E -- '--memory-swap[ =]2147483648( |$)' >/dev/null; then
  pass "R6c a daemon with 2 GiB gets that as the memory limit, and memory-swap equal to it"
else
  fail "R6c the memory limit is clamped to the daemon's MemTotal" "$(gate_line | head -c 500)"
fi
fences="$(gate_line | grep -oE -- '--memory[ =]' | wc -l | tr -d ' ')"
if [ "$fences" = 1 ]; then
  pass "R6c the fence is on the gate line once, not doubled"
else
  fail "R6c the fence appears once on the gate line" "$(gate_line | head -c 500)"
fi
run_script env FAKE_SWAPLIMIT=false bash "$script" --fast
if [ "$(rc)" = 0 ] && grep -q 'ci-docker: WARNING' "$work/out" && grep -q 'swap' "$work/out"; then
  pass "R6d a daemon that cannot limit swap gets one WARNING line and the run carries on"
else
  fail "R6d SwapLimit=false warns and continues" "rc=$(rc) $(head -c 400 "$work/out")"
fi
run_script bash "$script" --fast
if ! grep -q 'ci-docker: WARNING' "$work/out"; then
  pass "R6d control: with swap limits available there is no warning"
else
  fail "R6d control: no warning when SwapLimit=true" "$(head -c 400 "$work/out")"
fi

# --- R6e the remote container is named and removed on every exit (#1375 panel) ----
# An interrupted or dropped ssh session can leave the fenced container running
# on the host while the scratch directory is deleted under it.
run_script bash "$script" --host "$host" --fast
name="$(gate_line | sed -nE 's/.*--name ([^ ]+).*/\1/p' | head -1)"
if case "$name" in ci-docker-*) true ;; *) false ;; esac && gate_line | grep -- '--label retnd.ci-docker=1' >/dev/null \
   && grep -q "docker rm -f $name" "$log/docker"; then
  pass "R6e a remote run names its container ci-docker-<pid>-<epoch>, labels it, and docker rm -f's it on cleanup"
else
  fail "R6e named remote container removed by cleanup" "name=[$name] $(gate_line | head -c 400) | $(grep 'rm -f' "$log/docker" | head -2)"
fi
FAKE_GATE_RC=1 run_script env FAKE_GATE_RC=1 bash "$script" --host "$host" --fast
if grep -q 'docker rm -f ci-docker-' "$log/docker"; then
  pass "R6e the container is removed when the gate is red, too"
else
  fail "R6e container removed on a red gate" "$(grep 'rm -f' "$log/docker" | head -2)"
fi
run_script bash "$script" --fast
if gate_line | grep -- '--name ci-docker-' >/dev/null && ! gate_line | grep -- '--label ' >/dev/null; then
  pass "R6e a local run names its container (the tests need it, #1615) but does not label it for the remote sweep"
else
  fail "R6e local run named, not labelled" "$(gate_line | head -c 300)"
fi

# --- R7 host selection ------------------------------------------------------
run_script env CI_DOCKER_HOST=env@envhost bash "$script"
if grep -q 'DOCKER_HOST=ssh://env@envhost ' "$log/docker"; then pass "R7a CI_DOCKER_HOST selects the host"; else fail "R7a CI_DOCKER_HOST selects the host" "$(head -2 "$log/docker")"; fi
run_script env CI_DOCKER_HOST=env@envhost bash "$script" --host flag@flaghost
if grep -q 'DOCKER_HOST=ssh://flag@flaghost ' "$log/docker" && ! grep -q 'envhost' "$log/docker"; then pass "R7b --host beats CI_DOCKER_HOST"; else fail "R7b --host beats CI_DOCKER_HOST" "$(head -2 "$log/docker")"; fi
# The original silent failure: a remote DOCKER_HOST and no remote mode.
: > "$log/docker"
env FAKE_LOG="$log" PATH="$bin:$PATH" DOCKER_HOST=ssh://u@h bash "$script" > "$work/out" 2>&1; echo $? > "$work/rc"
if [ "$(rc)" != 0 ] && grep -q -- '--host' "$work/out" && ! grep -q 'ci-local.sh' "$log/docker"; then
  pass "R7c a remote DOCKER_HOST without --host is refused and points at --host (the empty-mount trap)"
else
  fail "R7c remote DOCKER_HOST without --host is refused" "rc=$(rc) $(head -c 300 "$work/out")"
fi
: > "$log/docker"
env FAKE_LOG="$log" PATH="$bin:$PATH" DOCKER_HOST=unix:///var/run/docker.sock bash "$script" --fast > "$work/out" 2>&1; echo $? > "$work/rc"
if [ "$(rc)" = 0 ]; then pass "R7d control: a unix:// DOCKER_HOST is still fine locally"; else fail "R7d control: unix DOCKER_HOST" "rc=$(rc) $(head -c 300 "$work/out")"; fi

# --- R8 where the copy goes -------------------------------------------------
run_script bash "$script" --host devshell@192.168.0.100
if grep -qE 'docker run .* /work/nas-work/ci-docker-' "$log/docker" || grep -q '/work/nas-work/ci-docker-' "$log/ssh"; then
  pass "R8a devshell@ hosts use /work/nas-work for scratch"
else
  fail "R8a devshell@ scratch is /work/nas-work" "$(cat "$log/ssh" | head -3)"
fi
run_script bash "$script" --host rom@192.168.0.10
if grep -q '/home/fake/workspace/nas-work/ci-docker-' "$log/ssh"; then
  pass "R8b other hosts use \$HOME/workspace/nas-work for scratch"
else
  fail "R8b other hosts scratch is under ~/workspace" "$(cat "$log/ssh" | head -3)"
fi
run_script env CI_DOCKER_REMOTE_DIR=/srv/gates bash "$script" --host u@h
if grep -q '/srv/gates/ci-docker-' "$log/ssh"; then
  pass "R8c CI_DOCKER_REMOTE_DIR overrides the scratch parent"
else
  fail "R8c CI_DOCKER_REMOTE_DIR overrides the scratch parent" "$(cat "$log/ssh" | head -3)"
fi

# --- R9 transfer without rsync on the host ----------------------------------
run_script env CI_DOCKER_SYNC=tar bash "$script" --host u@h
if [ -s "$log/tar" ] && [ -s "$log/tar-list" ] && [ ! -s "$log/rsync" ] && [ "$(rc)" = 0 ]; then
  pass "R9 CI_DOCKER_SYNC=tar ships the tree with tar over ssh and never calls rsync"
else
  fail "R9 CI_DOCKER_SYNC=tar" "rc=$(rc) tar=$(wc -c < "$log/tar") rsync=$(wc -c < "$log/rsync")"
fi

# --- R11 Linux daemons: the socket's group, the host's network and /tmp (#1331)
# Docker Desktop: the socket arrives as root:root, so group 0, and nothing
# else changes. This is the Mac path and it has to stay exactly as it was.
run_script env FAKE_SOCK_GID=0 "FAKE_DAEMON_OS=Docker Desktop" bash "$script" --fast
gl="$(gate_line)"
if [ "$(rc)" = 0 ] && printf '%s' "$gl" | grep -- '--group-add 0 ' >/dev/null \
   && ! printf '%s' "$gl" | grep -- '--network' >/dev/null && ! printf '%s' "$gl" | grep -- '-v /tmp:/tmp' >/dev/null; then
  pass "R11a Docker Desktop: group 0 for the socket, no host network, no shared /tmp"
else
  fail "R11a Docker Desktop is unchanged" "rc=$(rc) $gl"
fi
# A Linux host: root:docker with that machine's own gid.
run_script env FAKE_SOCK_GID=116 "FAKE_DAEMON_OS=Debian GNU/Linux 13 (trixie)" bash "$script" --host "$host" --fast
gl="$(gate_line)"
if [ "$(rc)" = 0 ] && printf '%s' "$gl" | grep -- '--group-add 116 ' >/dev/null && ! printf '%s' "$gl" | grep -- '--group-add 0 ' >/dev/null \
   && printf '%s' "$gl" | grep -- '--network host' >/dev/null && printf '%s' "$gl" | grep -- '-v /tmp:/tmp' >/dev/null; then
  pass "R11b a Linux daemon: the socket's own gid, the host's network and the host's /tmp"
else
  fail "R11b a Linux daemon gets the socket gid, host network and /tmp" "rc=$(rc) $gl"
fi
run_script env FAKE_SOCK_GID=121 "FAKE_DAEMON_OS=Debian GNU/Linux 12 (bookworm)" bash "$script" --host "$host" --exec true
el="$(grep -E 'docker run .* true$' "$log/docker" | grep -v -- '--user 0:0' || true)"
if [ "$(rc)" = 0 ] && printf '%s' "$el" | grep -- '--group-add 121 ' >/dev/null && printf '%s' "$el" | grep -- '--network host' >/dev/null; then
  pass "R11c --exec gets the same group and network as the gate"
else
  fail "R11c --exec gets the same group and network" "rc=$(rc) $el"
fi
run_script env CI_DOCKER_SHARE_HOST=0 FAKE_SOCK_GID=116 "FAKE_DAEMON_OS=Debian GNU/Linux 13 (trixie)" bash "$script" --host "$host" --fast
gl="$(gate_line)"
if [ "$(rc)" = 0 ] && ! printf '%s' "$gl" | grep -- '--network' >/dev/null && ! printf '%s' "$gl" | grep -- '-v /tmp:/tmp' >/dev/null \
   && printf '%s' "$gl" | grep -- '--group-add 116 ' >/dev/null; then
  pass "R11d CI_DOCKER_SHARE_HOST=0 turns the host network and /tmp off and keeps the socket group"
else
  fail "R11d CI_DOCKER_SHARE_HOST=0" "rc=$(rc) $gl"
fi
run_script env CI_DOCKER_SHARE_HOST=1 FAKE_SOCK_GID=0 "FAKE_DAEMON_OS=Docker Desktop" bash "$script" --fast
gl="$(gate_line)"
if [ "$(rc)" = 0 ] && printf '%s' "$gl" | grep -- '--network host' >/dev/null; then
  pass "R11e CI_DOCKER_SHARE_HOST=1 forces it on"
else
  fail "R11e CI_DOCKER_SHARE_HOST=1" "rc=$(rc) $gl"
fi
run_script env CI_DOCKER_SHARE_HOST=yes bash "$script" --fast
if [ "$(rc)" != 0 ] && [ -z "$(gate_line)" ]; then
  pass "R11f a CI_DOCKER_SHARE_HOST that is not auto, 1 or 0 is refused before the gate runs"
else
  fail "R11f bad CI_DOCKER_SHARE_HOST is refused" "rc=$(rc) $(head -c 300 "$work/out")"
fi
run_script env FAKE_SOCK_GID= bash "$script" --host "$host" --fast
if [ "$(rc)" != 0 ] && [ -z "$(gate_line)" ] && grep -q 'socket' "$work/out"; then
  pass "R11g a socket group that cannot be read is refused, not guessed"
else
  fail "R11g unreadable socket group is refused" "rc=$(rc) $(head -c 300 "$work/out")"
fi

# --- R12 the scratch copy is not group-writable on a umask-002 host (#1331)
run_script bash "$script" --host "$host" --fast
if grep -q "umask 022 && mkdir -p '.*/repo' '.*/git'" "$log/ssh" && grep -qE "chmod go-w '[^']*/ci-docker-[^']*' '[^']*/repo' '[^']*/git'" "$log/ssh"; then
  pass "R12 the scratch directories are made under umask 022 and chmod go-w after the copy, so the key-directory checks do not refuse them"
else
  fail "R12 scratch directories are not group-writable" "$(grep -E 'mkdir|chmod' "$log/ssh" | head -3)"
fi

# --- R13 a remote whose docker is not on a non-interactive PATH (#1331)
# Compared before and after rather than "none there": /tmp can be shared
# with other runs (it is, under ci-docker on a Linux daemon).
shims() { ls -d "${TMPDIR:-/tmp}"/ci-docker-ssh.* 2>/dev/null | sort; }
shims_before="$(shims)"
run_script env FAKE_REMOTE_DOCKER=/opt/homebrew/bin/docker bash "$script" --host "$host" --fast
if [ "$(rc)" = 0 ] && grep -q 'calling it by that path' "$work/out" && [ "$(shims)" = "$shims_before" ]; then
  pass "R13 a docker found only at /opt/homebrew/bin is called by that path, and the stand-in ssh is removed afterwards"
else
  fail "R13 remote docker by full path" "rc=$(rc) $(head -c 300 "$work/out")"
fi
# The stand-in rewrites the dial-stdio command docker's ssh helper sends,
# in both of the shapes CLIs have used, and leaves everything else alone.
shim_dir="$work/shimcheck"; mkdir -p "$shim_dir"
sed -n '/^      cat >"\$ssh_shim\/ssh" <<SHIM$/,/^SHIM$/p' "$script" | sed '1d;$d' |
  sed -e 's/\$remote_docker/\/opt\/homebrew\/bin\/docker/g' -e "s#\$real_ssh#$bin/echo-args#" -e 's/\\\$/$/g' >"$shim_dir/ssh"
printf '#!/usr/bin/env bash\nprintf "[%%s]" "$@"\n' >"$bin/echo-args"; chmod +x "$shim_dir/ssh" "$bin/echo-args"
got_a="$("$shim_dir/ssh" -o X -- u@h docker system dial-stdio)"
got_b="$("$shim_dir/ssh" -- u@h "docker system dial-stdio")"
got_c="$("$shim_dir/ssh" u@h "mkdir -p '/x/dockerish'")"
if [ "$got_a" = "[-o][X][--][u@h][/opt/homebrew/bin/docker][system][dial-stdio]" ] \
   && [ "$got_b" = "[--][u@h][/opt/homebrew/bin/docker system dial-stdio]" ] && [ "$got_c" = "[u@h][mkdir -p '/x/dockerish']" ]; then
  pass "R13b the stand-in ssh rewrites only the docker word, split or quoted"
else
  fail "R13b the stand-in ssh rewrite" "a=$got_a b=$got_b c=$got_c"
fi
rm -f "$bin/echo-args"

# The cleanup's own ssh goes through the stand-in too, so it has to outlive
# it: MERCURY (Homebrew docker, colima's empty mounts) is that case exactly.
run_script env FAKE_REMOTE_DOCKER=/opt/homebrew/bin/docker FAKE_MOUNT_EMPTY=1 bash "$script" --host "$host" --fast
if [ "$(rc)" != 0 ] && grep -q "rm -rf -- '.*/ci-docker-" "$log/ssh" && [ "$(shims)" = "$shims_before" ]; then
  pass "R13c with the stand-in ssh in place the scratch copy is still removed over ssh, and the stand-in goes last"
else
  fail "R13c cleanup through the stand-in ssh" "rc=$(rc) $(grep -c 'rm -rf' "$log/ssh") $(head -c 300 "$work/out")"
fi

# --- R15 a linked worktree's admin dir points at the copy, not the local path
run_script bash "$script" --host "$host" --fast
if grep -q -- "--- stdin for: cat > '.*/git/worktrees/[^']*/gitdir'" "$log/ssh-stdin" \
   && grep -A1 -- "/gitdir'" "$log/ssh-stdin" | grep -E '/ci-docker-[^/]*/repo/\.git$' >/dev/null; then
  pass "R15 the copied worktree's gitdir names the copy, so a git worktree prune there keeps it"
elif [ "$(git -C "$repo_root" rev-parse --git-dir)" = "$(git -C "$repo_root" rev-parse --git-common-dir)" ]; then
  pass "R15 (not a linked worktree here, so there is no admin dir to point back)"
else
  fail "R15 the copied worktree's gitdir is rewritten" "$(grep -A1 gitdir "$log/ssh-stdin" | head -4)"
fi

# --- R14 a daemon that sees the copy as empty is refused before the gate runs
run_script env FAKE_MOUNT_EMPTY=1 bash "$script" --host "$host" --fast
if [ "$(rc)" != 0 ] && [ -z "$(gate_line)" ] && grep -q 'empty directory' "$work/out" \
   && ! grep -qE 'rm -rf -- /ws/ci-docker-' "$log/docker" && grep -q "rm -rf -- '.*/ci-docker-" "$log/ssh"; then
  pass "R14 an empty bind mount is a named refusal, and the real copy is removed over ssh rather than through the daemon"
else
  fail "R14 empty bind mount refused" "rc=$(rc) $(head -c 300 "$work/out")"
fi

# --- R16 the tests-checkout cache is a path the daemon can see (#1421) --------
# The browser lane bind-mounts the pinned tests checkout into the client
# machine as /suite, and that mount is made by the REMOTE daemon. A named
# volume's /ci/... path means nothing on the daemon's disk, so the mount came
# up as an empty root-owned directory and the client died on
# `mkdir /suite/test-results: EACCES`. In remote mode the cache has to be a
# bind mount of a directory inside the shipped scratch copy, at the same path
# inside and out, and XDG_CACHE_HOME has to say so.
run_script bash "$script" --host "$host" --fast
gl="$(gate_line)"
xdg_src="$(printf '%s' "$gl" | grep -oE -- '-v [^ ]*/ci-docker-[^ ]*/xdg:[^ ]*' | head -1)"
xdg_dir="${xdg_src#-v }"; xdg_dir="${xdg_dir%%:*}"
if [ -n "$xdg_dir" ] && [ "$(printf '%s' "$xdg_src" | cut -d: -f2)" = "$xdg_dir" ] \
   && printf '%s' "$gl" | grep -- " env XDG_CACHE_HOME=$xdg_dir " >/dev/null \
   && ! printf '%s' "$gl" | grep -- '-xdg:/ci/.cache/retnd-tests-gate' >/dev/null; then
  pass "R16a remote mode mounts the tests cache from the scratch copy at the same path and points XDG_CACHE_HOME at it through env, not a -e flag"
else
  fail "R16a remote tests cache is a same-path bind mount" "$gl"
fi
if grep -q "mkdir -p .*/xdg" "$log/ssh" || grep -q "/xdg" "$log/ssh"; then
  pass "R16b the cache directory is made by the remote account, so the remote uid owns it"
else
  fail "R16b the cache directory is made over ssh" "$(head -5 "$log/ssh")"
fi
run_script bash "$script" --fast
if gate_line | grep -- '-xdg:/ci/.cache/retnd-tests-gate' >/dev/null && ! gate_line | grep XDG_CACHE_HOME >/dev/null; then
  pass "R16c local mode keeps the named cache volume"
else
  fail "R16c local mode keeps the named cache volume" "$(gate_line)"
fi

# --- R17 the gate container is named for its host (#1540) --------------------
# The stall watchdog records step durations under the hostname, and a
# container's own hostname is its id, new every run.
run_script bash "$script" --host "$host" --fast
if gate_line | grep -- '--hostname ci-docker-builder.example ' >/dev/null; then
  pass "R17a a remote gate container is named for the remote host"
else
  fail "R17a a remote gate container is named for the remote host" "$(gate_line)"
fi
if grep -q "cat '/home/fake/workspace/nas-work/ci-docker-[0-9-]*/git/ci-local-step-durations.ci-docker-builder.example'" "$log/ssh"; then
  pass "R17b and its step durations are fetched back before the copy goes"
else
  fail "R17b and its step durations are fetched back before the copy goes" "$(grep durations "$log/ssh" || true)"
fi
run_script bash "$script" --fast
r17_want="ci-docker-$(printf '%s' "$(hostname -s 2>/dev/null || hostname)" | tr -c 'A-Za-z0-9.-' '-')"
if gate_line | grep -F -- "--hostname $r17_want " >/dev/null; then
  pass "R17c a local gate container is named for this machine"
else
  fail "R17c a local gate container is named for this machine ($r17_want)" "$(gate_line)"
fi

run_script bash "$script" --host "$host" --fast
r22_name="$(gate_line | grep -oE -- '--name [^ ]+' | head -1 | cut -d' ' -f2)"
if [ -n "$r22_name" ] && gate_line | grep -F -- " RETND_CI_CONTAINER=$r22_name " >/dev/null; then
  pass "R22a a remote gate container hands the tests its --name as RETND_CI_CONTAINER"
else
  fail "R22a a remote gate container hands the tests its --name as RETND_CI_CONTAINER" "$(gate_line)"
fi
run_script bash "$script" --fast
r22_name="$(gate_line | grep -oE -- '--name [^ ]+' | head -1 | cut -d' ' -f2)"
if [ -n "$r22_name" ] && gate_line | grep -F -- " RETND_CI_CONTAINER=$r22_name " >/dev/null; then
  pass "R22b a local gate container is named, and hands the tests that name"
else
  fail "R22b a local gate container is named, and hands the tests that name" "$(gate_line)"
fi
run_script bash "$script" --host "$host" --exec true
if grep -F 'docker run' "$log/docker" | grep -F -- ' RETND_CI_CONTAINER=' | grep -F ' true' >/dev/null; then
  pass "R22c --exec hands the tests the name too"
else
  fail "R22c --exec hands the tests the name too" "$(grep 'docker run' "$log/docker" | tail -1)"
fi
run_script bash "$script" --host "$host" --shell
r22_shell="$(grep 'docker run' "$log/docker" | grep -F -- ' -it ' | tail -1)"
r22_name="$(printf '%s' "$r22_shell" | grep -oE -- '--name [^ ]+' | head -1 | cut -d' ' -f2)"
if [ -n "$r22_name" ] && printf '%s' "$r22_shell" | grep -F -- " RETND_CI_CONTAINER=$r22_name " >/dev/null; then
  pass "R22d --shell hands the tests the name too, so a by-hand run joins the same container"
else
  fail "R22d --shell hands the tests the name too" "$r22_shell"
fi

# --- R18 scratch goes to disk, not to the host's tmpfs /tmp (#1580) ---------
# On a Linux daemon the container shares the host's /tmp (R11b), and MARS's
# /tmp is tmpfs: every byte a self-test writes there is memory charged to the
# container's fence, which cannot be swapped out. The architecture self-test's
# tree copies took the gate past 7g that way. When the remote host's /tmp is
# tmpfs, remote mode points TMPDIR at a directory inside the shipped scratch
# copy, on disk, mounted at the same path inside and out (so a test that
# bind-mounts a temp directory into a sibling container still names a path the
# daemon can find), and keeps /tmp shared for the tests that need a short /tmp
# root. Anywhere else TMPDIR is left alone: on colima the scratch copy sits on
# the VM's file share, where a test that makes a named pipe would skip.
linux_tmpfs=(env FAKE_TMP_FS=tmpfs FAKE_SOCK_GID=116 "FAKE_DAEMON_OS=Debian GNU/Linux 13 (trixie)")
run_script "${linux_tmpfs[@]}" bash "$script" --host "$host" --fast
gl="$(gate_line)"
tmp_src="$(printf '%s' "$gl" | grep -oE -- '-v [^ ]*/ci-docker-[^ ]*/tmp:[^ ]*' | head -1)"
tmp_dir="${tmp_src#-v }"; tmp_dir="${tmp_dir%%:*}"
if [ "$(rc)" = 0 ] && [ -n "$tmp_dir" ] && [ "$(printf '%s' "$tmp_src" | cut -d: -f2)" = "$tmp_dir" ] \
   && printf '%s' "$gl" | grep -- " TMPDIR=$tmp_dir " >/dev/null \
   && printf '%s' "$gl" | grep -- '-v /tmp:/tmp' >/dev/null; then
  pass "R18a a remote Linux host with a tmpfs /tmp gets TMPDIR in the scratch copy on disk, same path inside and out, and still shares /tmp"
else
  fail "R18a remote TMPDIR is a same-path bind mount of the scratch copy" "rc=$(rc) $gl"
fi
if grep -q "mkdir -p .*ci-docker-[^ ]*/tmp'" "$log/ssh"; then
  pass "R18b the TMPDIR directory is made by the remote account, so the remote uid owns it"
else
  fail "R18b the TMPDIR directory is made over ssh" "$(head -5 "$log/ssh")"
fi
run_script env FAKE_TMP_FS=tmpfs FAKE_SOCK_GID=121 "FAKE_DAEMON_OS=Debian GNU/Linux 12 (bookworm)" bash "$script" --host "$host" --exec true
el="$(grep -E 'docker run .* true$' "$log/docker" | grep -v -- '--user 0:0' || true)"
if [ "$(rc)" = 0 ] && printf '%s' "$el" | grep -E -- ' TMPDIR=[^ ]*/ci-docker-[^ ]*/tmp ' >/dev/null; then
  pass "R18c --exec gets the same TMPDIR as the gate"
else
  fail "R18c --exec gets the same TMPDIR" "rc=$(rc) $el"
fi
run_script bash "$script" --fast
if ! gate_line | grep TMPDIR >/dev/null; then
  pass "R18d local mode leaves TMPDIR alone"
else
  fail "R18d local mode leaves TMPDIR alone" "$(gate_line)"
fi
run_script env FAKE_TMP_FS=ext4 FAKE_SOCK_GID=116 "FAKE_DAEMON_OS=Debian GNU/Linux 13 (trixie)" bash "$script" --host "$host" --fast
gl="$(gate_line)"
if [ "$(rc)" = 0 ] && ! printf '%s' "$gl" | grep TMPDIR >/dev/null && ! printf '%s' "$gl" | grep -E -- '/ci-docker-[^ ]*/tmp:' >/dev/null \
   && printf '%s' "$gl" | grep -- '-v /tmp:/tmp' >/dev/null; then
  pass "R18e a remote host whose /tmp is on disk (colima's VM, a NAS) keeps TMPDIR as it was"
else
  fail "R18e a remote host whose /tmp is not tmpfs keeps TMPDIR as it was" "rc=$(rc) $gl"
fi
run_script env FAKE_TMP_FS=tmpfs FAKE_SOCK_GID=0 "FAKE_DAEMON_OS=Docker Desktop" bash "$script" --host "$host" --fast
if [ "$(rc)" = 0 ] && ! gate_line | grep TMPDIR >/dev/null; then
  pass "R18f a remote Docker Desktop, whose container /tmp is its own, keeps TMPDIR as it was"
else
  fail "R18f a remote Docker Desktop keeps TMPDIR as it was" "rc=$(rc) $(gate_line)"
fi

# --- R19 a red remote run keeps its Playwright artifacts (#1451) --------------
# The scratch copy goes on every exit path, and with it the traces, videos and
# screenshots the browser lane wrote under .e2e-gate. Two red release runs of
# 0.8.1 left nothing to look at. --keep-on-failure <repo-relative path> copies
# the reports, the lane summary, the rig's validate-*.txt and every
# test-results directory that holds a failure back into this checkout's git
# dir before the copy goes. A green run keeps nothing, the exit status is the
# gate's, and a tree over the cap is cut rather than copied whole. Run on the
# fixture checkout, so nothing lands in this repository's own git dir.
rr="$work/remote-repo"
mk_remote() {
  rm -rf "$rr"; mkdir -p "$rr/.e2e-gate/web-ui-artifacts/test-results/backups-row-click-chromium" \
    "$rr/.e2e-gate/web-ui-artifacts/test-results/shell-ok-chromium" "$rr/.e2e-gate/fresh-artifacts"
  printf '{"passed":254,"failed":4}\n' > "$rr/.e2e-gate/web-ui-lane.json"
  printf '{"suites":[]}\n' > "$rr/.e2e-gate/web-ui-artifacts/playwright-report.json"
  printf 'happy\n' > "$rr/.e2e-gate/web-ui-artifacts/validate-happy.txt"
  printf 'trace\n' > "$rr/.e2e-gate/web-ui-artifacts/test-results/backups-row-click-chromium/trace.zip"
  printf 'png\n' > "$rr/.e2e-gate/web-ui-artifacts/test-results/backups-row-click-chromium/test-failed-1.png"
  printf 'passed, nothing to see\n' > "$rr/.e2e-gate/web-ui-artifacts/test-results/shell-ok-chromium/note.txt"
  printf '{"suites":[]}\n' > "$rr/.e2e-gate/fresh-artifacts/playwright-report.json"
}
kept_root="$fx/.git/ci-docker-kept"
keep_env=(env FAKE_REAL_TAR=1 FAKE_REMOTE_REPO="$rr")
mk_remote; rm -rf "$kept_root"
run_script "${keep_env[@]}" FAKE_GATE_RC=1 bash "$fx_script" --host "$host" --keep-on-failure .e2e-gate
kd="$(ls -d "$kept_root"/ci-docker-* 2>/dev/null | head -n 1)"
if [ "$(rc)" = 1 ] && [ -n "$kd" ] && [ -f "$kd/web-ui-lane.json" ] && [ -f "$kd/web-ui-artifacts/playwright-report.json" ] \
   && [ -f "$kd/web-ui-artifacts/validate-happy.txt" ] && [ -f "$kd/fresh-artifacts/playwright-report.json" ] \
   && [ -f "$kd/web-ui-artifacts/test-results/backups-row-click-chromium/trace.zip" ]; then
  pass "R19a a red run keeps the lane summary, both reports, validate-*.txt and the failed test's trace on this side"
else
  fail "R19a a red run keeps its artifacts" "rc=$(rc) kept=[$kd] $(find "$kept_root" -type f 2>/dev/null | head -8 | tr '\n' ' ') $(tail -c 400 "$work/out")"
fi
if [ -n "$kd" ] && [ ! -e "$kd/web-ui-artifacts/test-results/shell-ok-chromium" ]; then
  pass "R19b a test-results directory with no failure in it is not kept"
else
  fail "R19b only failed tests' directories are kept" "$(find "$kd" -type d 2>/dev/null | head -8 | tr '\n' ' ')"
fi
if grep -qE 'docker run .*rm -rf -- /ws/ci-docker-' "$log/docker" && [ -n "$kd" ] && grep -qF -- "/ci-docker-kept/${kd##*/}" "$work/out"; then
  pass "R19c the scratch copy is still removed, and the output names where the artifacts were kept"
else
  fail "R19c scratch removed and the kept path named" "$(grep -c 'rm -rf' "$log/docker") $(tail -c 300 "$work/out")"
fi
mk_remote; rm -rf "$kept_root"
run_script "${keep_env[@]}" FAKE_GATE_RC=0 bash "$fx_script" --host "$host" --keep-on-failure .e2e-gate
if [ "$(rc)" = 0 ] && [ -z "$(ls -A "$kept_root" 2>/dev/null)" ] && ! grep -q 'tar -c' "$log/ssh"; then
  pass "R19d control: a green run keeps nothing and asks the remote for nothing"
else
  fail "R19d a green run keeps nothing" "rc=$(rc) $(ls -A "$kept_root" 2>/dev/null) $(grep -c 'tar -c' "$log/ssh")"
fi
mk_remote; rm -rf "$kept_root"
dd if=/dev/zero of="$rr/.e2e-gate/web-ui-artifacts/test-results/backups-row-click-chromium/video.webm" bs=1024 count=3072 2>/dev/null
run_script "${keep_env[@]}" FAKE_GATE_RC=1 bash "$fx_script" --host "$host" --keep-on-failure .e2e-gate --keep-max-mb 1
kd="$(ls -d "$kept_root"/ci-docker-* 2>/dev/null | head -n 1)"
if [ "$(rc)" = 1 ] && [ -n "$kd" ] && [ -f "$kd/web-ui-lane.json" ] && [ -f "$kd/web-ui-artifacts/playwright-report.json" ] \
   && [ ! -e "$kd/web-ui-artifacts/test-results/backups-row-click-chromium" ] && grep -q 'backups-row-click-chromium' "$work/out"; then
  pass "R19e over the cap (--keep-max-mb), the 3 MiB directory is left out and named, the small reports are still kept"
else
  fail "R19e the cap cuts what is kept" "rc=$(rc) $(find "$kept_root" -type f 2>/dev/null | head -8 | tr '\n' ' ') $(tail -c 400 "$work/out")"
fi
mk_remote; rm -rf "$kept_root"
run_script "${keep_env[@]}" FAKE_KEEP_FAIL=1 FAKE_GATE_RC=7 bash "$fx_script" --host "$host" --keep-on-failure .e2e-gate
if [ "$(rc)" = 7 ] && grep -qi 'could not keep' "$work/out" && grep -qE 'docker run .*rm -rf -- /ws/ci-docker-' "$log/docker"; then
  pass "R19f a copy that fails says so loudly, the gate's exit 7 is still the exit, and the scratch still goes"
else
  fail "R19f a failed copy is loud and changes nothing else" "rc=$(rc) $(tail -c 400 "$work/out")"
fi
for bad in /etc ../outside 'a b' '.e2e-gate;id' ''; do
  run_script bash "$fx_script" --host "$host" --keep-on-failure "$bad"
  if [ "$(rc)" = 2 ] && [ -z "$(cat "$log/rsync" "$log/docker")" ]; then
    pass "R19g keep path [$bad] is refused before anything is sent"
  else
    fail "R19g keep path [$bad] is refused" "rc=$(rc) $(head -c 200 "$work/out")"
  fi
done
run_script bash "$fx_script" --keep-on-failure .e2e-gate --fast
if [ "$(rc)" = 2 ] && [ -z "$(gate_line)" ] && grep -q 'remote' "$work/out"; then
  pass "R19h a local run refuses --keep-on-failure (the files are already on this disk)"
else
  fail "R19h a local run refuses --keep-on-failure" "rc=$(rc) $(head -c 200 "$work/out")"
fi
rm -rf "$kept_root" "$rr"

snap="$work/cache-before"
scoped=$'rcm-ci-u1000-rec-1-gocache\nrcm-ci-u1000-rec-1-npm\nrcm-ci-u1000-xdg\nsomebody-elses-volume\n'
run_script env CI_DOCKER_CACHE_SCOPE=rec-1 FAKE_IMAGE=1 FAKE_VOLUMES="$scoped" bash "$script" --host "$host" --cache-snapshot "$snap"
if [ "$(rc)" = 0 ] && grep -qx 'image retnd-ci:.*-u1000-rec-1' "$snap" && grep -qx 'volume rcm-ci-u1000-rec-1-gocache' "$snap" \
   && grep -qx 'volume rcm-ci-u1000-rec-1-npm' "$snap" && ! grep -q 'somebody\|rcm-ci-u1000-xdg' "$snap" && [ -z "$(gate_line)" ] && [ -z "$(cat "$log/rsync" "$log/tar")" ]; then
  pass "R21a --cache-snapshot writes the image and cache volumes of this scope the host has now, nothing else, and ships and runs nothing"
else
  fail "R21a --cache-snapshot" "rc=$(rc) snap=[$(cat "$snap" 2>/dev/null)] $(head -c 300 "$work/out")"
fi
rm -f "$snap"
run_script env CI_DOCKER_CACHE_SCOPE=rec-1 FAKE_IMAGE=0 FAKE_VOLUMES= bash "$script" --host "$host" --cache-snapshot "$snap"
if [ "$(rc)" = 0 ] && [ -f "$snap" ] && [ ! -s "$snap" ]; then
  pass "R21b a host with none of them gets an empty snapshot"
else
  fail "R21b empty snapshot" "rc=$(rc) $(head -c 300 "$work/out")"
fi
printf 'volume rcm-ci-u1000-rec-1-gocache\n' >"$snap"
others=$'rcm-ci-u1000-rec-1-gocache\nrcm-ci-u1000-rec-1-npm\nrcm-ci-u1000-rec-1-xdg\nrcm-ci-u1000-npm\nrcm-ci-u1000-gomodcache\nrcm-ci-u1000-rec-2-npm\nsomebody-elses-volume\n'
run_script env CI_DOCKER_CACHE_SCOPE=rec-1 FAKE_IMAGE=1 FAKE_VOLUMES="$others" bash "$script" --host "$host" --cache-remove-new "$snap"
removed="$(grep -E 'docker (rmi|volume rm)' "$log/docker" | sed 's/.*docker //')"
if [ "$(rc)" = 0 ] && grep -qx 'rmi retnd-ci:.*-u1000-rec-1' <<<"$removed" && grep -qx 'volume rm rcm-ci-u1000-rec-1-npm' <<<"$removed" \
   && grep -qx 'volume rm rcm-ci-u1000-rec-1-xdg' <<<"$removed" && [ "$(wc -l <<<"$removed" | tr -d ' ')" = 3 ]; then
  pass "R21c --cache-remove-new removes this scope's image and volumes that are not in the snapshot, and nothing another run or session made"
else
  fail "R21c --cache-remove-new" "rc=$(rc) removed=[$removed]"
fi
run_script env CI_DOCKER_CACHE_SCOPE=rec-1 FAKE_IMAGE=1 FAKE_VOLUMES= bash "$script" --host "$host" --cache-snapshot "$snap"
run_script env CI_DOCKER_CACHE_SCOPE=rec-1 FAKE_IMAGE=1 FAKE_VOLUMES= bash "$script" --host "$host" --cache-remove-new "$snap"
if [ "$(rc)" = 0 ] && ! grep -q 'docker rmi' "$log/docker"; then
  pass "R21d an image the snapshot has is kept"
else
  fail "R21d snapshot image kept" "rc=$(rc) $(grep -E 'rmi' "$log/docker")"
fi
: >"$snap"
run_script env CI_DOCKER_CACHE_SCOPE=rec-1 FAKE_IMAGE=1 FAKE_VOLUMES=$'rcm-ci-u1000-rec-1-npm\n' FAKE_RM_FAIL=1 bash "$script" --host "$host" --cache-remove-new "$snap"
if [ "$(rc)" = 1 ] && grep -q 'rcm-ci-u1000-rec-1-npm' "$work/out" && grep -qi 'could not remove' "$work/out"; then
  pass "R21e a removal that fails exits 1 and names what is still on the host"
else
  fail "R21e failed removal" "rc=$(rc) $(head -c 400 "$work/out")"
fi
run_script env CI_DOCKER_CACHE_SCOPE=rec-1 bash "$script" --cache-snapshot "$snap"
if [ "$(rc)" != 0 ] && grep -q -- '--host' "$work/out"; then
  pass "R21f both modes are for a remote host"
else
  fail "R21f needs --host" "rc=$(rc) $(head -c 300 "$work/out")"
fi
: >"$snap"
run_script env FAKE_IMAGE=1 FAKE_VOLUMES=$'rcm-ci-u1000-npm\n' bash "$script" --host "$host" --cache-remove-new "$snap"
if [ "$(rc)" != 0 ] && grep -q CI_DOCKER_CACHE_SCOPE "$work/out" && ! grep -qE 'docker (rmi|volume rm)' "$log/docker"; then
  pass "R21g without CI_DOCKER_CACHE_SCOPE neither mode runs, and nothing is removed: the unscoped names are every session's"
else
  fail "R21g remove-new needs a scope" "rc=$(rc) $(grep -E 'rmi|volume rm' "$log/docker") $(head -c 300 "$work/out")"
fi
run_script env CI_DOCKER_CACHE_SCOPE=rec-1 CI_DOCKER_KEEP_CACHE=1 bash "$script" --host "$host" --fast
if [ "$(rc)" = 0 ] && grep -q 'rcm-ci-u1000-rec-1-gocache:/ci/.cache/go-build' <<<"$(gate_line)" \
   && grep -q 'retnd-ci:[^ ]*-u1000-rec-1 ' <<<"$(gate_line)" && ! grep -q 'rcm-ci-u1000-gocache:' <<<"$(gate_line)"; then
  pass "R21h a gate run with a scope uses that scope's image and cache volumes"
else
  fail "R21h scoped run" "rc=$(rc) $(gate_line | head -c 600)"
fi
run_script env CI_DOCKER_CACHE_SCOPE='../x' bash "$script" --host "$host" --cache-snapshot "$snap"
if [ "$(rc)" != 0 ] && grep -q CI_DOCKER_CACHE_SCOPE "$work/out"; then
  pass "R21i a scope that is not lowercase letters, digits and dashes is refused"
else
  fail "R21i odd scope" "rc=$(rc) $(head -c 300 "$work/out")"
fi

for gone_after in 1 4; do
  rm -f "$log/vanish-runs" "$log/vanish-rebuilt"
  run_script env FAKE_IMAGE=1 FAKE_IMAGE_GONE_AFTER_RUNS="$gone_after" bash "$script" --host "$host" --fast
  builds="$(grep -c ' docker build ' "$log/docker" || true)"
  if [ "$(rc)" = 0 ] && [ "$builds" = 1 ] && [ -n "$(gate_line)" ]; then
    pass "R23 the toolchain image gone after $gone_after container runs is built again and the gate still runs"
  else
    fail "R23 image gone after $gone_after runs" "rc=$(rc) builds=$builds $(tail -c 400 "$work/out")"
  fi
done
rm -f "$log/vanish-runs" "$log/vanish-rebuilt"
run_script env FAKE_IMAGE=1 FAKE_IMAGE_GONE_AFTER_RUNS=99 bash "$script" --host "$host" --fast
if [ "$(rc)" = 0 ] && ! grep -q ' docker build ' "$log/docker" && [ -n "$(gate_line)" ]; then
  pass "R23 control: an image that stays is never built again"
else
  fail "R23 control: an image that stays" "rc=$(rc) $(tail -c 400 "$work/out")"
fi

run_script bash "$script" --host "$host" --fast
r24_name="$(gate_line | grep -oE -- '--name [^ ]+' | head -1 | cut -d' ' -f2)"
if [ -n "$r24_name" ] && gate_line | grep -F -- "--label retnd.run=$r24_name " >/dev/null \
   && gate_line | grep -F -- " RETND_RUN_ID=$r24_name " >/dev/null; then
  pass "R24a a remote gate container carries the run label retnd.run=<its name> and hands the tests RETND_RUN_ID"
else
  fail "R24a remote gate container run label" "name=[$r24_name] $(gate_line | head -c 500)"
fi
unlabelled="$(grep -F ' docker run ' "$log/docker" | grep -vF -- "--label retnd.run=$r24_name" || true)"
if [ -n "$r24_name" ] && [ -z "$unlabelled" ] && [ "$(grep -cF ' docker run ' "$log/docker")" -ge 4 ]; then
  pass "R24b every docker run a remote ci-docker.sh makes (mount check, socket group, prepare, install, gate) carries the run label"
else
  fail "R24b a remote docker run without the run label" "$(printf '%s' "$unlabelled" | head -c 500)"
fi
run_script env RETND_RUN_ID=e2e-rig-rest-77-1797700000 bash "$script" --host "$host" --fast
if gate_line | grep -F -- "--label retnd.run=e2e-rig-rest-77-1797700000 " >/dev/null \
   && gate_line | grep -F -- " RETND_RUN_ID=e2e-rig-rest-77-1797700000 " >/dev/null; then
  pass "R24c a caller's RETND_RUN_ID is the run label and the id the tests see"
else
  fail "R24c caller's RETND_RUN_ID" "$(gate_line | head -c 500)"
fi
run_script env "RETND_RUN_ID=a b;c" bash "$script" --host "$host" --fast
if [ "$(rc)" != 0 ] && [ -z "$(gate_line)" ] && grep -q 'RETND_RUN_ID' "$work/out"; then
  pass "R24d a RETND_RUN_ID that is no label value is refused before the gate runs"
else
  fail "R24d odd RETND_RUN_ID" "rc=$(rc) $(head -c 300 "$work/out")"
fi
for r24_rc in 0 1; do
  run_script env FAKE_GATE_RC="$r24_rc" FAKE_RUN_LEFTOVERS="c1 c2" FAKE_RUN_NETWORKS="n1" bash "$script" --host "$host" --fast
  r24_name="$(gate_line | grep -oE -- '--name [^ ]+' | head -1 | cut -d' ' -f2)"
  if [ "$(rc)" = "$r24_rc" ] && grep -F -- "docker ps -aq --filter label=retnd.run=$r24_name" "$log/docker" >/dev/null \
     && grep -E -- 'docker rm -f c1 c2$' "$log/docker" >/dev/null \
     && grep -F -- "docker network ls -q --filter label=retnd.run=$r24_name" "$log/docker" >/dev/null \
     && grep -E -- 'docker network rm n1$' "$log/docker" >/dev/null; then
    pass "R24e a remote run that ends with exit $r24_rc removes every container and network carrying its run label"
  else
    fail "R24e remote cleanup by label after exit $r24_rc" "rc=$(rc) $(grep -E 'ps -aq|rm -f|network' "$log/docker" | head -6)"
  fi
done
run_script env FAKE_RUN_LEFTOVERS="c9" FAKE_RUN_NETWORKS="n9" bash "$script" --fast
if [ "$(rc)" = 0 ] && gate_line | grep -E -- ' RETND_RUN_ID=ci-docker-[0-9]+-[0-9]+ ' >/dev/null \
   && ! gate_line | grep -- '--label ' >/dev/null \
   && grep -E -- 'docker rm -f c9$' "$log/docker" >/dev/null && grep -E -- 'docker network rm n9$' "$log/docker" >/dev/null; then
  pass "R24f a local run hands the tests a run id and removes what carries it on the way out, its own container still unlabelled"
else
  fail "R24f local run cleanup by label" "rc=$(rc) $(gate_line | head -c 300) | $(grep -E 'rm -f|network rm' "$log/docker" | head -4)"
fi
for r24_mode in remote local; do
  : > "$log/docker"; : > "$log/ssh"
  r24_args=(--fast); [ "$r24_mode" = local ] || r24_args=(--host "$host" --fast)
  env -u DOCKER_HOST -u CI_DOCKER_HOST -u RETND_RUN_ID FAKE_LOG="$log" PATH="$bin:$PATH" FAKE_GATE_SLEEP=60 FAKE_RUN_LEFTOVERS="c5" \
    bash "$script" "${r24_args[@]}" > "$work/out" 2>&1 &
  r24_pid=$!
  for _ in $(seq 1 100); do grep -q 'bash scripts/ci-local.sh' "$log/docker" 2>/dev/null && break; sleep 0.1; done
  r24_t0="$(date +%s)"
  kill -TERM "$r24_pid" 2>/dev/null
  wait "$r24_pid"; r24_rc=$?
  r24_took=$(( $(date +%s) - r24_t0 ))
  if [ "$r24_rc" = 143 ] && [ "$r24_took" -le 15 ] && grep -E -- 'docker rm -f c5$' "$log/docker" >/dev/null; then
    pass "R24g a $r24_mode run stopped with TERM mid-gate ends at once (143) and removes what carries its run label"
  else
    fail "R24g $r24_mode TERM mid-gate" "rc=$r24_rc took=${r24_took}s $(grep -E 'rm -f' "$log/docker" | head -3) $(tail -c 300 "$work/out")"
  fi
done

# --- R10 the page documents the knobs ---------------------------------------
for v in CI_DOCKER_HOST CI_DOCKER_REMOTE_DIR CI_DOCKER_MIN_FREE_MB CI_DOCKER_KEEP_CACHE CI_DOCKER_SYNC CI_DOCKER_SHARE_HOST CI_DOCKER_CACHE_SCOPE --keep-on-failure --cache-snapshot --cache-remove-new; do
  if grep -q "\`$v\`" "$repo_root/docs/reference/local-gate.md"; then
    pass "R10 docs/reference/local-gate.md documents $v"
  else
    fail "R10 docs/reference/local-gate.md documents $v"
  fi
done

echo "ci-docker-remote: $checks checks, $failures failures"
[ "$failures" -eq 0 ]
