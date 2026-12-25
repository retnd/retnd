#!/usr/bin/env bash
#
# Run anything in this repository in a container instead of on this machine.
#
#     bash scripts/ci-docker.sh                    # the whole gate
#     bash scripts/ci-docker.sh --fast             # flags pass to ci-local.sh
#     bash scripts/ci-docker.sh --shell            # a prompt in that environment
#     bash scripts/ci-docker.sh --exec go test ./core/...
#     bash scripts/ci-docker.sh --exec python3 -m unittest discover scripts/install
#     bash scripts/ci-docker.sh --host ssh://user@host [--fast]    # on another machine's daemon
#     bash scripts/ci-docker.sh --host user@host --keep-on-failure .e2e-gate --deps bash -c '...'
#
# --exec is the general form and the gate is one use of it. Nothing here
# should need the host's go, node, npm, python or linker: a toolchain that
# comes from whatever the laptop updated overnight cannot be the thing a
# red result is measured against.
#
# WHY THIS EXISTS. scripts/ci-local.sh is the gate and it is not changed
# by any of this: the same script runs, with the same steps, and its
# verdict is still the verdict. What changes is what it runs ON. The
# toolchain moves from "whatever this laptop has today" to the pinned set
# in scripts/ci/Dockerfile, which is the difference between a red run
# meaning something and a red run meaning macOS shipped a new SDK
# overnight. See that file for the four separate environment failures in
# one evening that produced it.
#
# WHY THE HOST'S DAEMON, AND NOT ONE INSIDE. Docker-out-of-docker: the
# socket is mounted and every container the gate starts is a SIBLING on
# this machine's daemon, not a child of a daemon in here. Two reasons,
# and the first is decisive. The two-machine proof needs a privileged
# container; running it under a nested daemon means asking for privilege
# twice and getting a different topology than the one the proof is about.
# The second is that sibling containers are exactly what the gate creates
# today, so nothing about how the proof runs changes.
#
# WHY THE REPOSITORY IS MOUNTED AT ITS OWN PATH. That is what makes
# docker-out-of-docker work at all. The gate takes REPO_ROOT from `pwd`
# and hands paths under it to `docker run -v`, and those are interpreted
# by the HOST daemon. Mounted anywhere else, every one of them would
# name a directory that does not exist out there, and the failure would
# be an empty mount rather than an error. Same path inside and out, and
# they resolve to the same bytes.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# CI_DOCKER_REPO: the tree to test when this script is a copy kept elsewhere
# (scripts/release-e2e.sh runs HEAD's copy from a temp dir during a merge).
repo="${CI_DOCKER_REPO:-$(cd "$here/.." && pwd)}"

say() { printf '==> ci-docker: %s\n' "$*"; }
die() { printf 'ci-docker: %s\n' "$*" >&2; exit 2; }

# REMOTE MODE (#1267). `--host ssh://user@host` (or CI_DOCKER_HOST, the flag
# wins) runs the same gate on another machine's Docker daemon, so several
# gates do not all pile onto one laptop.
#
# WHY IT IS NOT JUST DOCKER_HOST. The gate bind-mounts paths under the repo
# and the daemon resolves every one of them on ITS disk. Point DOCKER_HOST at
# another machine and each mount names a directory that is not there, which
# docker turns into an EMPTY directory instead of an error, so the gate
# judges nothing and can say ok. Remote mode therefore ships the tree first,
# and a bare remote DOCKER_HOST with no --host is refused below.
#
# WHAT IT DOES: refuses when the remote disk is short, copies the files git
# knows about (tracked, plus untracked that are not ignored, minus the usual
# credential files) and the git dir (without its config or hooks) into ONE
# scratch directory, runs the unchanged gate there with the remote uid,
# streams the output, returns the gate's exit status, then removes the
# scratch directory, the toolchain image if this run built it, and the cache
# volumes this run created. It sends no environment variables to the
# container and writes no token anywhere on the remote.
#
#   CI_DOCKER_HOST          user@host or ssh://user@host[:port]; --host overrides
#   CI_DOCKER_REMOTE_DIR    parent of the scratch directory (default
#                           /work/nas-work for devshell@ hosts, else
#                           $HOME/workspace/nas-work on the remote)
#   CI_DOCKER_MIN_FREE_MB   refuse below this much free space (default 20480)
#   CI_DOCKER_KEEP_CACHE    1 keeps the image and cache volumes for a faster next run
#   CI_DOCKER_SYNC          rsync (default, falls back to tar when the receiver refuses it) or tar
#   CI_DOCKER_MEMORY        memory limit of the gate container, no swap (default 12g,
#                           clamped to the daemon's memory)
#   CI_DOCKER_CPUS          CPU quota of the gate container (default 6, clamped to the
#                           daemon's CPU count)
#
# KEEPING A RED RUN'S FILES (#1451). `--keep-on-failure <path>`, right after
# --host: when the command exits non-zero, the reports and summaries (*.json
# two levels down), the rig's validate-*.txt and every test-results directory
# holding a failure (trace.zip, test-failed-*.png or error-context.md) under
# <path> in the scratch copy come back into
# <git common dir>/ci-docker-kept/<scratch name>/ before the copy is removed.
# Two red release e2e runs of 0.8.1 left nothing to look at without it.
# `--keep-max-mb N` caps the copy (default 1024): what would go over is named
# and left out. A failed copy is a loud warning, never a changed exit status.
# Flags rather than variables, like everything else the remote run is asked.
#
# Only ssh, docker and writes into the scratch directory happen on the host.
remote=""
port=""
if [ "${1:-}" = "--host" ]; then
  [ "$#" -ge 2 ] || die "--host needs user@host or ssh://user@host"
  remote="$2"; shift 2
  [ -n "$remote" ] || die "--host is empty"
else
  remote="${CI_DOCKER_HOST:-}"
fi

keep_path=""
keep_max_mb=1024
cache_mode=""
cache_file=""
while :; do
  case "${1:-}" in
    --cache-snapshot)
      [ "$#" -ge 2 ] || die "--cache-snapshot needs the file to write"
      cache_mode=snapshot; cache_file="$2"; shift 2
      ;;
    --cache-remove-new)
      [ "$#" -ge 2 ] || die "--cache-remove-new needs the file --cache-snapshot wrote"
      cache_mode=remove-new; cache_file="$2"; shift 2
      ;;
    --keep-on-failure)
      [ "$#" -ge 2 ] || die "--keep-on-failure needs a path relative to the repository"
      keep_path="$2"; shift 2
      case "$keep_path" in
        ""|/*|*[!A-Za-z0-9._/-]*|..|../*|*/..|*/../*) die "--keep-on-failure wants a path inside the repository, relative to it [$keep_path]" ;;
      esac
      ;;
    --keep-max-mb)
      [ "$#" -ge 2 ] || die "--keep-max-mb needs a number of MiB"
      keep_max_mb="$2"; shift 2
      case "$keep_max_mb" in ""|*[!0-9]*) die "--keep-max-mb wants a whole number of MiB [$keep_max_mb]" ;; esac
      ;;
    *) break ;;
  esac
done
[ -z "$keep_path" ] || [ -n "$remote" ] || die "--keep-on-failure is for a remote (--host) run: a local run's files are already on this disk"

[ -z "$cache_mode" ] || [ -n "$remote" ] || die "--cache-snapshot and --cache-remove-new are for a remote (--host) run"
cache_scope="${CI_DOCKER_CACHE_SCOPE:-}"
case "$cache_scope" in
  *[!a-z0-9-]*) die "CI_DOCKER_CACHE_SCOPE takes lowercase letters, digits and dashes, not '$cache_scope'" ;;
esac
[ -z "$cache_mode" ] || [ -n "$cache_scope" ] || die "--cache-snapshot and --cache-remove-new need CI_DOCKER_CACHE_SCOPE: they only look at one run's own image and volumes, because the unscoped ones belong to every session on the host"

target=""
if [ -n "$remote" ]; then
  target="${remote#ssh://}"
  case "$target" in
    *[!A-Za-z0-9._@:-]*|@*|*@|*@*@*) die "not a usable host [$remote]: want user@host or ssh://user@host[:port]" ;;
  esac
  case "$target" in
    [A-Za-z0-9._-]*@[A-Za-z0-9._-]*) : ;;
    *) die "not a usable host [$remote]: want user@host or ssh://user@host[:port]" ;;
  esac
  case "${remote%%://*}" in
    "$remote"|ssh) : ;;
    *) die "not a usable host [$remote]: only ssh:// is supported" ;;
  esac
  # ssh takes the port as -p, not as host:port.
  port=""
  case "$target" in
    *:*) port="${target##*:}"; target="${target%:*}" ;;
  esac
  case "$port" in *[!0-9]*) die "not a usable port in [$remote]" ;; esac
  export DOCKER_HOST="ssh://$target${port:+:$port}"
else
  case "${DOCKER_HOST:-}" in
    ""|unix://*) : ;;
    *) die "DOCKER_HOST=$DOCKER_HOST points at another machine, and the gate's bind mounts would be empty there. Use --host (or CI_DOCKER_HOST) so the tree is copied first." ;;
  esac
fi

# A git worktree keeps its objects somewhere else, and .git is a file
# pointing at them. Without this mount every git call in the gate fails
# in a checkout that looks perfectly normal from the outside.
git_common="$(cd "$repo" && git rev-parse --git-common-dir 2>/dev/null || true)"
case "$git_common" in
  /*) : ;;
  "") git_common="" ;;
  *)  git_common="$repo/$git_common" ;;
esac

# arm64 by default, and stated rather than derived. DOCKER_DEFAULT_PLATFORM
# is linux/amd64 in at least one shell around here, and inheriting that
# would put every run under qemu: correct, and slow enough that nobody
# would do it twice. Deriving it from `uname -m` instead would be quietly
# wrong the first time this runs somewhere else, so the default is the
# declared preference and RCM_CI_PLATFORM is how you say otherwise.
unset DOCKER_DEFAULT_PLATFORM
rsh=(ssh -o BatchMode=yes -o LogLevel=ERROR)
[ -z "$port" ] || rsh+=(-p "$port")

# docker on a remote that only has it on an interactive PATH (#1331). The
# CLI reaches a ssh:// daemon by running `docker system dial-stdio` over
# ssh, and a non-interactive ssh on a Mac with Homebrew or colima does not
# have /opt/homebrew/bin on PATH, so every docker call died with 127. When
# the remote's PATH has no docker but a usual install path does, a stand-in
# ssh first on this shell's PATH rewrites that one word to the full path.
# Nothing changes on the remote.
ssh_shim=""
if [ -n "$target" ]; then
  remote_docker="$("${rsh[@]}" "$target" 'command -v docker >/dev/null 2>&1 && echo docker && exit 0; for p in /usr/local/bin/docker /opt/homebrew/bin/docker /usr/bin/docker /snap/bin/docker; do [ -x "$p" ] && { echo "$p"; exit 0; }; done; exit 1' 2>/dev/null)" ||
    die "there is no docker on $target, neither on a non-interactive PATH nor at /usr/local/bin, /opt/homebrew/bin, /usr/bin or /snap/bin"
  case "$remote_docker" in
    docker) : ;;
    /*[!A-Za-z0-9._/-]*|[!/]*) die "unusable docker path on $target [$remote_docker]" ;;
    *)
      ssh_shim="$(mktemp -d "${TMPDIR:-/tmp}/ci-docker-ssh.XXXXXX")"
      real_ssh="$(command -v ssh)"
      cat >"$ssh_shim/ssh" <<SHIM
#!/usr/bin/env bash
# Written by scripts/ci-docker.sh: the remote docker is $remote_docker.
args=()
for a in "\$@"; do
  case "\$a" in
    docker) args+=("$remote_docker") ;;
    "docker "*) args+=("$remote_docker \${a#docker }") ;;
    *) args+=("\$a") ;;
  esac
done
exec "$real_ssh" "\${args[@]}"
SHIM
      chmod +x "$ssh_shim/ssh"
      trap 'rm -rf -- "$ssh_shim"' EXIT
      export PATH="$ssh_shim:$PATH"
      say "docker on $target is $remote_docker, which a non-interactive ssh does not find; calling it by that path"
      ;;
  esac
fi
if [ -n "$target" ]; then
  # The remote hosts are x86_64, and the emulation warning below is about
  # THIS machine's architecture, which says nothing about theirs.
  platform="${RCM_CI_PLATFORM:-linux/amd64}"
  host_arch="remote"
else
  platform="${RCM_CI_PLATFORM:-linux/arm64}"
  host_arch="$(uname -m)"
fi
case "$host_arch:$platform" in
  remote:*) : ;;
  arm64:linux/arm64|aarch64:linux/arm64|x86_64:linux/amd64|amd64:linux/amd64) : ;;
  *) printf '==> ci-docker: %s on a %s host, so this runs emulated. RCM_CI_PLATFORM overrides it.\n' \
       "$platform" "$host_arch" >&2 ;;
esac

# Tagged by the Dockerfile's own hash AND the uid it is built for, so a
# changed Dockerfile rebuilds and two users on one machine never collide
# over an image whose passwd entry names only one of them.
# In remote mode that is the remote account: the copy is written by it, and
# a container running as another uid could not write into it.
if [ -n "$target" ]; then
  ci_uid="$("${rsh[@]}" "$target" 'id -u')"; ci_gid="$("${rsh[@]}" "$target" 'id -g')"
  case "$ci_uid:$ci_gid" in
    *[!0-9:]*|:*|*:) die "could not read the uid and gid of $target over ssh" ;;
  esac
else
  ci_uid="$(id -u)"; ci_gid="$(id -g)"
fi
image="retnd-ci:$(shasum -a 256 "$here/ci/Dockerfile" | cut -c1-12)-u${ci_uid}${cache_scope:+-$cache_scope}"

# Named volumes, and the reason is the same failure story as the image.
# The Go build cache on the host was wiped by three concurrent `go clean
# -cache` runs in the middle of a gate, and entries vanished mid-compile.
# In here the caches belong to the gate, so nothing else on the machine
# can take them away, and a second run is fast rather than cold.
# Keyed by uid. A named volume takes its ownership from whoever first
# wrote it, so one created by a root run is unwritable to a run as the
# host user, and Go reports it as "permission denied" on a cache file
# rather than as anything to do with ownership.
vol_prefix="rcm-ci-u${ci_uid}${cache_scope:+-$cache_scope}"
if [ -n "$cache_mode" ]; then
  volumes_now="$(docker volume ls -q 2>/dev/null || true)"
  present=()
  if docker image inspect "$image" >/dev/null 2>&1; then present+=("image $image"); fi
  for v in gocache gomodcache npm xdg nm-ui-shared nm-apps-common-tests; do
    if grep -qxF "${vol_prefix}-$v" <<<"$volumes_now"; then present+=("volume ${vol_prefix}-$v"); fi
  done
  if [ "$cache_mode" = snapshot ]; then
    : >"$cache_file"
    for item in ${present[@]+"${present[@]}"}; do printf '%s\n' "$item" >>"$cache_file"; done
    say "${#present[@]} of the gate's image and cache volumes are on $target now"
    exit 0
  fi
  [ -f "$cache_file" ] || die "--cache-remove-new needs the file --cache-snapshot wrote, and $cache_file is not there"
  removal_failed=0
  for item in ${present[@]+"${present[@]}"}; do
    if grep -qxF "$item" "$cache_file"; then continue; fi
    case "$item" in
      "image "*) docker rmi "${item#image }" >/dev/null 2>&1 || { printf 'ci-docker: could not remove %s on %s\n' "${item#image }" "$target" >&2; removal_failed=1; } ;;
      "volume "*) docker volume rm "${item#volume }" >/dev/null 2>&1 || { printf 'ci-docker: could not remove %s on %s\n' "${item#volume }" "$target" >&2; removal_failed=1; } ;;
    esac
  done
  [ "$removal_failed" = 0 ] || exit 1
  say "removed what the kept run added on $target"
  exit 0
fi
# Where the container sees the repo and its git dir. Locally that is where
# they already are; remotely it is the scratch copy made here.
run_repo="$repo"
run_git="$git_common"
# The gate's stall watchdog keeps each host's step durations under that
# host's name (#1540), and a container's own hostname is its id, new every
# run. So the container is named for the machine its daemon runs on, and a
# remote run's record comes back here afterwards (cleanup), so the next copy
# carries it out again.
if [ -n "$target" ]; then
  gate_host_id="${target#*@}"
else
  gate_host_id="$(hostname -s 2>/dev/null || hostname)"
fi
gate_host_id="ci-docker-$(printf '%s' "$gate_host_id" | tr -c 'A-Za-z0-9.-' '-')"
built_here=0
have_image=0
mount_ok=0
scratch_base=""
scratch_name=""
vols_before=""

# The files a red run leaves under $keep_path in the scratch copy, packed on
# the remote and unpacked here (#1451). The list is built there: the *.json
# reports and summaries, validate-*.txt, then each test-results directory
# with a failure in it, in that order, so the small files survive the cap.
keep_failed_run() {
  local dest="$git_common/ci-docker-kept/$scratch_name"
  local pack='cd '"'$run_repo/$keep_path'"' 2>/dev/null || exit 0
t=0
{ find . -maxdepth 2 -type f \( -name "*.json" -o -name "validate-*.txt" \)
  find . -type f -path "*/test-results/*" \( -name "test-failed-*.png" -o -name trace.zip -o -name error-context.md \) | sed "s#/[^/]*\$##" | sort -u
} | while IFS= read -r p; do
  k=$(du -sk "$p" | cut -f1); t=$((t + k))
  if [ "$t" -le '"$((keep_max_mb * 1024))"' ]; then printf "%s\n" "$p"
  else t=$((t - k)); echo "ci-docker: over the '"$keep_max_mb"' MiB cap for kept files, left out: '"$keep_path"'/${p#./}" >&2; fi
done | tar -cf - -T -'
  mkdir -p "$dest"
  if "${rsh[@]}" "$target" "$pack" >"$dest.tar" && { [ ! -s "$dest.tar" ] || tar -xf "$dest.tar" -C "$dest"; }; then
    rm -f "$dest.tar"
    if [ -n "$(ls -A "$dest")" ]; then
      say "kept the failed run's artifacts in $dest"
    else
      rmdir "$dest"
      say "the failed run left nothing under $keep_path to keep"
    fi
  else
    rm -f "$dest.tar"
    printf 'ci-docker: WARNING could not keep the failed run'"'"'s artifacts from %s:%s/%s\n' "$target" "$run_repo" "$keep_path" >&2
    rmdir "$dest" 2>/dev/null || say "what did arrive is in $dest"
  fi
}

remove_run_leftovers() {
  [ -n "${run_id:-}" ] || return 0
  local id ids=() nets=() gone=0
  while IFS= read -r id; do [ -z "$id" ] || ids+=("$id"); done < <(docker ps -aq --filter "label=retnd.run=$run_id" 2>/dev/null)
  [ "${#ids[@]}" = 0 ] || docker rm -f "${ids[@]}" >/dev/null 2>&1
  while IFS= read -r id; do [ -z "$id" ] || nets+=("$id"); done < <(docker network ls -q --filter "label=retnd.run=$run_id" 2>/dev/null)
  for id in ${nets[@]+"${nets[@]}"}; do docker network rm "$id" >/dev/null 2>&1 && gone=$((gone + 1)); done
  [ "${#ids[@]}" = 0 ] && [ "$gone" = 0 ] || say "removed ${#ids[@]} container(s) and $gone network(s) left by run $run_id"
}

stop_gate() {
  [ -n "${gate_pid:-}" ] || return 0
  kill -TERM "$gate_pid" 2>/dev/null
  local waited=0
  while kill -0 "$gate_pid" 2>/dev/null && [ "$waited" -lt "${CI_DOCKER_STOP_GRACE:-10}" ]; do sleep 1; waited=$((waited + 1)); done
  docker rm -f "$gate_container" >/dev/null 2>&1
  gate_pid=""
}

local_cleanup() {
  local st=$?
  trap - EXIT INT TERM
  set +e
  stop_gate
  remove_run_leftovers
  exit "$st"
}

cleanup() {
  local st=$?
  trap - EXIT INT TERM
  set +e
  stop_gate
  if [ -n "$target" ] && [ -n "$scratch_name" ]; then
    remove_run_leftovers
    # The container the command ran in, by name, before its scratch directory
    # goes: a dropped ssh session can leave it running on the host (#1375).
    docker rm -f "$scratch_name" >/dev/null 2>&1
    # The step durations this run recorded, back into this checkout's git dir
    # before the copy goes (#1540). Only a non-empty answer replaces the old.
    rec_name="ci-local-step-durations.$gate_host_id"
    "${rsh[@]}" "$target" "cat '$run_git/$rec_name' 2>/dev/null" >"$git_common/$rec_name.$$" 2>/dev/null
    if [ -s "$git_common/$rec_name.$$" ]; then
      mv -f "$git_common/$rec_name.$$" "$git_common/$rec_name"
    else
      rm -f "$git_common/$rec_name.$$"
    fi
    # A red run's artifacts, before the copy goes (#1451). Only once the copy
    # was there to run in: before that, nothing under it is the run's.
    if [ "$st" != 0 ] && [ -n "$keep_path" ] && [ "$mount_ok" = 1 ]; then
      keep_failed_run
    fi
    # From inside a container: the gate's containers write into the copy
    # (mount points, build output) and the host account may not own that.
    # Not when the daemon saw the copy as empty: a container would then
    # remove the daemon's own phantom and leave the real copy behind.
    if [ "$have_image" = 1 ] && [ "$mount_ok" = 1 ]; then
      docker run --rm ${run_label[@]+"${run_label[@]}"} --user 0:0 -v "$scratch_base:/ws" "$image" rm -rf -- "/ws/$scratch_name" >/dev/null 2>&1
    else
      # Nothing has run in a container yet, so the ssh account owns it all.
      "${rsh[@]}" "$target" "rm -rf -- '$scratch_base/$scratch_name'" >/dev/null 2>&1
    fi
    if [ "${CI_DOCKER_KEEP_CACHE:-0}" != 1 ]; then
      [ "$built_here" = 1 ] && docker rmi "$image" >/dev/null 2>&1
      for v in gocache gomodcache npm xdg nm-ui-shared nm-apps-common-tests; do
        case "$vols_before" in *"${vol_prefix}-$v"*) continue ;; esac
        docker volume rm "${vol_prefix}-$v" >/dev/null 2>&1
      done
    fi
    say "removed $target:$scratch_base/$scratch_name"
  fi
  # Last: the ssh calls above go through it, and bash has already hashed
  # its path, so removing it first made them fail silently (#1331).
  [ -z "$ssh_shim" ] || rm -rf -- "$ssh_shim"
  exit "$st"
}

canon() { (cd "$1" && pwd -P); }

if [ -n "$target" ]; then
  [ -n "$git_common" ] && [ -d "$git_common" ] || die "remote mode needs a git checkout"
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM

  scratch_base="${CI_DOCKER_REMOTE_DIR:-}"
  if [ -z "$scratch_base" ]; then
    case "$target" in
      devshell@*) scratch_base=/work/nas-work ;;
      *) scratch_base="$("${rsh[@]}" "$target" 'printf %s "$HOME"')/workspace/nas-work" ;;
    esac
  fi
  case "$scratch_base" in
    /*[!A-Za-z0-9._/-]*|[!/]*|/) die "unusable scratch parent [$scratch_base]" ;;
  esac

  min_free_mb="${CI_DOCKER_MIN_FREE_MB:-20480}"
  avail_kb="$("${rsh[@]}" "$target" "mkdir -p '$scratch_base' && df -Pk '$scratch_base'" | awk 'NR==2{print $4}')"
  case "$avail_kb" in ""|*[!0-9]*) die "could not read the free space under $scratch_base on $target" ;; esac
  if [ $((avail_kb / 1024)) -lt "$min_free_mb" ]; then
    die "only $((avail_kb / 1024)) MiB free under $scratch_base on $target and the gate needs $min_free_mb (CI_DOCKER_MIN_FREE_MB). Nothing was sent."
  fi

  scratch_name="ci-docker-$$-$(date +%s)"
  remote_root="$scratch_base/$scratch_name"
  run_repo="$remote_root/repo"
  run_git="$remote_root/git"
  # umask 022 and the chmod after the copy, because a Linux account's
  # default umask is often 002 (MARS's is), which leaves the scratch
  # directories group-writable. The SSH key and secret-file checks walk
  # every directory above a key and refuse a group-writable one, so every
  # SFTP fixture failed with "has a containing directory ... with
  # permissions 0775" and nothing about the remote copy said why (#1331).
  "${rsh[@]}" "$target" "umask 022 && mkdir -p '$run_repo' '$run_git' '$remote_root/xdg'"

  # The files git knows about, so what .gitignore keeps out (node_modules,
  # build output, most credential files) stays out. node_modules would be
  # macOS binaries anyway: the container installs its own.
  # Two passes, because the two sets are trusted differently. A TRACKED file
  # is in the repository already, so a tracked .env.example ships (a self-test
  # copies it and failed when it was missing). An UNTRACKED file is whatever
  # happens to sit in the directory, so every .env* and credential file stays
  # home. Tracked .npmrc, .netrc and .git-credentials stay out in both.
  # The existence test runs in the repo too, not in whatever directory the
  # script was started from: run from elsewhere, it used to drop every file
  # that did not also happen to exist under the caller's cwd.
  file_list() {
    ( cd "$repo" &&
      {
        git ls-files -z --cached | while IFS= read -r -d '' f; do printf 't\0%s\0' "$f"; done
        git ls-files -z --others --exclude-standard | while IFS= read -r -d '' f; do printf 'u\0%s\0' "$f"; done
      } | while IFS= read -r -d '' kind && IFS= read -r -d '' f; do
        [ -e "$f" ] || [ -L "$f" ] || continue
        case "$f" in
          .npmrc|*/.npmrc|.netrc|*/.netrc|.git-credentials|*/.git-credentials) continue ;;
          .env|.env.*|*/.env|*/.env.*) [ "$kind" = t ] || continue ;;
        esac
        printf '%s\0' "$f"
      done )
  }
  # The git dir without its config (remote URLs can carry credentials), its
  # hooks (they are the local gate) and the local gate lock.
  git_excludes=(--exclude=config --exclude=config.worktree --exclude=hooks --exclude=ci-local.lock)

  sync_rsync() {
    rsync_ssh="ssh -o BatchMode=yes -o LogLevel=ERROR${port:+ -p $port}"
    file_list | rsync -a --no-owner --no-group --from0 --files-from=- -e "$rsync_ssh" "$repo/" "$target:$run_repo/" &&
      rsync -a --no-owner --no-group "${git_excludes[@]}" -e "$rsync_ssh" "$git_common/" "$target:$run_git/"
  }
  sync_tar() {
    file_list | tar -cf - -C "$repo" --null -T - | "${rsh[@]}" "$target" "tar -xf - -C '$run_repo'" &&
      tar -cf - -C "$git_common" "${git_excludes[@]}" . | "${rsh[@]}" "$target" "tar -xf - -C '$run_git'"
  }

  say "copying the tree to $target:$remote_root"
  case "${CI_DOCKER_SYNC:-rsync}" in
    rsync)
      # A restricted receiver (the NAS's rsync is a daemon-style wrapper whose
      # module root is the account's home) rejects the absolute destination
      # with "Not a directory". tar over ssh needs nothing from the receiver,
      # so it is the automatic fallback, and mars never reaches it.
      if ! sync_rsync; then
        say "rsync to $target failed (the NAS's restricted receiver rejects absolute destinations, and a file that vanishes mid-copy fails it too); falling back to tar"
        sync_tar || die "copying the tree to $target failed with rsync and with tar"
      fi
      ;;
    tar) sync_tar || die "copying the tree to $target failed with tar" ;;
    *) die "CI_DOCKER_SYNC must be rsync or tar" ;;
  esac

  "${rsh[@]}" "$target" "chmod go-w '$remote_root' '$run_repo' '$run_git'"

  # A fresh .git pointer and config instead of the local ones, whose paths
  # and remotes mean nothing there.
  abs_gitdir="$(canon "$(cd "$repo" && git rev-parse --absolute-git-dir)")"
  common_canon="$(canon "$git_common")"
  gitdir_rel="${abs_gitdir#"$common_canon"}"
  printf 'gitdir: %s\n' "$run_git$gitdir_rel" | "${rsh[@]}" "$target" "cat > '$run_repo/.git'"
  # And the way back. A linked worktree's admin dir records where its
  # checkout lives, and that still named the local path, so the first
  # `git worktree prune` in the copy (every architecture proof runs one)
  # judged this checkout gone and deleted its admin dir, and every git call
  # after it failed with "not a git repository" (#1331).
  if [ -n "$gitdir_rel" ]; then
    printf '%s\n' "$run_repo/.git" | "${rsh[@]}" "$target" "cat > '$run_git$gitdir_rel/gitdir'"
  fi
  printf '[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n' |
    "${rsh[@]}" "$target" "cat > '$run_git/config'"

  if [ "${CI_DOCKER_KEEP_CACHE:-0}" != 1 ]; then
    vols_before="$(docker volume ls -q 2>/dev/null || true)"
  fi
fi

launch() {
  set +e
  "$@" &
  gate_pid=$!
  wait "$gate_pid"
  local st=$?
  gate_pid=""
  exit "$st"
}

launch_tty() {
  if [ -n "$target" ]; then
    set +e
    "$@"
    exit $?
  fi
  exec "$@"
}

gate_container="${scratch_name:-ci-docker-$$-$(date +%s)}"
cname=(--name "$gate_container")
[ -z "$scratch_name" ] || cname+=(--label retnd.ci-docker=1)

xdg_env=()
declare -a mounts=(
  -v "/var/run/docker.sock:/var/run/docker.sock"
  -v "$run_repo:$run_repo"
  -v "${vol_prefix}-gocache:/ci/.cache/go-build"
  -v "${vol_prefix}-gomodcache:/ci/go/pkg/mod"
  -v "${vol_prefix}-npm:/ci/.npm"
)
# The pinned tests checkout cache. Locally a named volume. Remotely a
# directory inside the shipped scratch copy, mounted at the same path inside
# and out and handed over as XDG_CACHE_HOME (#1421): the browser lane bind
# mounts the checkout into its client machine, the REMOTE daemon makes that
# mount, and a named volume's /ci path is not on its disk, so the client got
# an empty root-owned /suite and died on mkdir /suite/test-results (EACCES).
# The scratch copy is removed with everything else on exit.
if [ -n "$target" ]; then
  mounts+=(-v "$remote_root/xdg:$remote_root/xdg")
  # `env` in front of the command rather than a -e flag, because this mode
  # promises the container no environment variables from the caller.
  xdg_env=(env "XDG_CACHE_HOME=$remote_root/xdg")
else
  mounts+=(-v "${vol_prefix}-xdg:/ci/.cache/retnd-tests-gate")
fi

# Which machine the run started on (#1588). Inside the container `uname -s` is
# always Linux, and the gate keeps heavy steps (the Chromium lane) off the
# maintainer's Mac, so a by-hand local run here says what this machine is.
# A remote run is on the daemon's machine, never this one: Linux.
if [ -n "$target" ]; then gate_host_os=Linux; else gate_host_os="$(uname -s)"; fi
[ "${#xdg_env[@]}" -gt 0 ] || xdg_env=(env)
xdg_env+=("RETND_GATE_HOST_OS=$gate_host_os" "RETND_CI_CONTAINER=$gate_container")

# The host's own uid, not root, plus the socket's group (set once the image
# exists, below).
#
# Root ignores file modes, and one installer test sets a directory
# unwritable to check the installer refuses rather than raising: as root
# it cannot set the case up and skips itself, which is coverage lost with
# nobody deciding to lose it. Docker Desktop maps writes on the bind mount
# back to the host user whatever uid makes them, so the repository stays
# owned by you.
as_user=(--user "$ci_uid:$ci_gid")
run_id="${RETND_RUN_ID:-$gate_container}"
case "$run_id" in
  ""|*[!A-Za-z0-9._-]*) die "RETND_RUN_ID [$run_id] is not a docker label value (letters, digits, dot, dash and underscore only)" ;;
esac
run_label=(--label "retnd.run=$run_id")
[ -z "$target" ] || cname+=("${run_label[@]}")
xdg_env+=("RETND_RUN_ID=$run_id")
if [ -z "$target" ]; then
  trap local_cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
fi
# The fence (#1373): a memory limit, memory-swap equal to it (so no swap), a
# CPU quota and a pids limit, on every container that runs as the host user. One
# runaway gate run then dies on its own instead of taking the host down with it.
# CI_DOCKER_MEMORY and CI_DOCKER_CPUS move the numbers on a host that has more or
# less to give, and both are clamped to what the daemon reports: Docker refuses
# --cpus above its CPU count, so a small Docker Desktop VM would otherwise fail
# every run. Asked once, after DOCKER_HOST is final.
gate_mem="${CI_DOCKER_MEMORY:-12g}"
gate_cpus="${CI_DOCKER_CPUS:-6}"
d_ncpu=""; d_mem=""; d_swap=""
read -r d_ncpu d_mem d_swap < <(docker info --format '{{.NCPU}} {{.MemTotal}} {{.SwapLimit}}' 2>/dev/null) || true
mem_num="${gate_mem%[gGmMkK]}"
case "$mem_num" in ""|*[!0-9]*) die "CI_DOCKER_MEMORY [$gate_mem] must be a whole number with an optional k, m or g" ;; esac
case "$gate_mem" in
  *[gG]) mem_bytes=$((mem_num * 1073741824)) ;;
  *[mM]) mem_bytes=$((mem_num * 1048576)) ;;
  *[kK]) mem_bytes=$((mem_num * 1024)) ;;
  *) mem_bytes=$mem_num ;;
esac
case "$d_mem" in
  ""|*[!0-9]*) : ;;
  *) if [ "$mem_bytes" -gt "$d_mem" ]; then
       say "the daemon has $d_mem bytes of memory, so the gate container gets that instead of $gate_mem"
       gate_mem="$d_mem"
     fi ;;
esac
case "$d_ncpu" in
  ""|*[!0-9]*) : ;;
  *) if awk -v a="$gate_cpus" -v b="$d_ncpu" 'BEGIN { exit !(a > b) }'; then
       say "the daemon has $d_ncpu CPUs, so the gate container gets that instead of $gate_cpus"
       gate_cpus="$d_ncpu"
     fi ;;
esac
if [ "$d_swap" = false ]; then
  printf 'ci-docker: WARNING the daemon cannot limit swap (SwapLimit=false), so the memory limit does not stop a run from swapping the host\n' >&2
fi
fence=(--memory "$gate_mem" --memory-swap "$gate_mem" --cpus "$gate_cpus" --pids-limit 4096 --hostname "$gate_host_id")
[ -n "$git_common" ] && [ -d "$git_common" ] && mounts+=(-v "$run_git:$run_git")

# node_modules never comes from the host, and this is not an
# optimisation. The host is macOS: ui/shared/node_modules holds darwin
# binaries for esbuild and rollup, and a linux container cannot execute
# them. Masking each workspace with its own volume gives the container a
# linux install of the same lockfile, and leaves the host's alone for
# whatever the developer runs outside this.
declare -a js_workspaces=("ui/shared" "apps/common/tests")
declare -a nm_paths=()
for ws in "${js_workspaces[@]}"; do
  [ -d "$repo/$ws" ] || continue
  mounts+=(-v "${vol_prefix}-nm-$(printf '%s' "$ws" | tr '/' '-'):$run_repo/$ws/node_modules")
  nm_paths+=("$run_repo/$ws/node_modules")
done

ensure_image() {
  docker image inspect "$image" >/dev/null 2>&1 && return 0
  say "building the toolchain image ($image, $platform)"
  docker build --platform "$platform" \
    --build-arg "CI_UID=$ci_uid" --build-arg "CI_GID=$ci_gid" \
    --build-arg "GOLANGCI_LINT_VERSION=v$(sed -n 's/^GOLANGCI_LINT_VERSION=//p' "$repo/scripts/ci/pins.env" | head -n 1)" \
    --build-arg "AGE_VERSION=v$(sed -n 's/^AGE_VERSION=//p' "$repo/scripts/ci/pins.env" | head -n 1)" \
    --build-arg "RUFF_VERSION=$(sed -n 's/^RUFF_VERSION=//p' "$repo/scripts/ci/pins.env" | head -n 1)" \
    --build-arg "MYPY_VERSION=$(sed -n 's/^MYPY_VERSION=//p' "$repo/scripts/ci/pins.env" | head -n 1)" \
    -t "$image" "$here/ci"
  built_here=1
}

if docker image inspect "$image" >/dev/null 2>&1; then
  say "toolchain image $image is already built"
else
  ensure_image
fi
have_image=1

# The empty-mount trap, checked rather than assumed (#1331). A daemon that
# cannot see the path it is asked to bind (colima's dockerd resolving the
# Mac's home on its own disk, a Docker Desktop path that is not shared)
# mounts an EMPTY directory instead of failing, and the gate then runs
# every step against nothing. One file the copy certainly has must be
# visible from a container before anything else runs.
ensure_image
if ! docker run --rm "${run_label[@]}" --platform "$platform" -v "$run_repo:$run_repo" --user 0:0 "$image" \
     test -f "$run_repo/scripts/ci-local.sh"; then
  die "the Docker daemon${target:+ on $target} sees $run_repo as an empty directory, so every bind mount the gate makes would be empty too. The daemon cannot see that path on its own disk (colima: restart it so dockerd sees the shared home; Docker Desktop: share the path under Settings > Resources > File sharing). Nothing was run."
fi
mount_ok=1

# The socket's group, read from inside a container, because that is where
# the group bit has to let the gate in (#1331). Docker Desktop hands the
# socket over as root:root 0660, so this is 0 there, exactly as before. A
# Linux host (MARS, the NAS) has it as root:docker, and the docker group's
# id is whatever that machine picked (116 on one, 121 on another), so a
# hard-coded 0 left every Docker-backed test with "permission denied".
ensure_image
sock_gid="$(docker run --rm "${run_label[@]}" --platform "$platform" -v /var/run/docker.sock:/var/run/docker.sock \
  --user 0:0 "$image" stat -c %g /var/run/docker.sock)" || die "could not read the docker socket's group from inside $image"
case "$sock_gid" in ""|*[!0-9]*) die "the docker socket's group came back as [$sock_gid], not a number" ;; esac
as_user+=(--group-add "$sock_gid")

# Docker Desktop, or a daemon that owns this machine's network and /tmp.
#
# Everything the gate starts is a sibling on the daemon's host, and two kinds
# of test reach those siblings through that host rather than through the
# repository mount (#1331):
#
#   - core/tests/machines (and the SFTP fixtures) publish ports on the
#     daemon host's 127.0.0.1 and dial them there. In a container on the
#     default bridge, 127.0.0.1 is the container's own loopback and nothing
#     answers;
#   - core/tests/containerhooks makes its runner layout under a short /tmp
#     root (unix socket paths have a length limit) and bind-mounts it into
#     each hook container, so the daemon has to find the same path on its
#     own disk. The container's private /tmp is not there.
#
# On a Linux daemon the fix is the same rule that mounts the repository at
# its own path: share the host's network namespace and its /tmp, so a port
# or a path means the same thing inside and out. Docker Desktop is left
# exactly as it was. Its daemon lives in a VM, so `--network host` is the
# VM's loopback and not the one ports are published on, and a /tmp mount
# would be the Mac's /tmp over the file-sharing layer, where unix sockets
# cannot be made. CI_DOCKER_SHARE_HOST=1 or 0 overrides the detection.
share_host="${CI_DOCKER_SHARE_HOST:-auto}"
case "$share_host" in
  auto)
    case "$(docker info --format '{{.OperatingSystem}}' 2>/dev/null || true)" in
      *"Docker Desktop"*) share_host=0 ;;
      *) share_host=1 ;;
    esac
    ;;
  0|1) : ;;
  *) die "CI_DOCKER_SHARE_HOST must be auto, 1 or 0" ;;
esac
if [ "$share_host" = 1 ]; then
  say "sharing the daemon host's network and /tmp with the container (CI_DOCKER_SHARE_HOST=0 turns it off)"
  as_user+=(--network host)
  mounts+=(-v /tmp:/tmp)
  # TMPDIR on disk, in the scratch copy, when the shared /tmp is tmpfs (#1580).
  # MARS's is: whatever a self-test writes there is memory charged to this
  # container's fence, which cannot be swapped out, and the architecture
  # self-test's tree copies took the gate past 7g that way. Same path inside
  # and out, so a test that bind-mounts a temp directory into a sibling
  # container still names a path the daemon can find. /tmp itself stays
  # shared: the tests that need a short root for a unix socket ask for /tmp
  # by name, not through TMPDIR. Only on a tmpfs /tmp, and only remotely: on
  # a colima host (MERCURY) the probe asks the Mac, whose /tmp is on disk,
  # and leaves TMPDIR alone, because there the scratch copy reaches the VM
  # through the Mac's file share, where a test that makes a named pipe would
  # skip rather than fail. The probe makes the
  # directory as the remote account and says "tmpfs" only when it did; it
  # goes with the rest of the scratch copy on exit.
  if [ -n "$target" ] && [ "$("${rsh[@]}" "$target" "if [ \"\$(stat -f -c %T /tmp 2>/dev/null)\" = tmpfs ]; then umask 022 && mkdir -p '$remote_root/tmp' && echo tmpfs; fi" 2>/dev/null || true)" = tmpfs ]; then
    say "the daemon host's /tmp is tmpfs, so TMPDIR is $remote_root/tmp, on disk"
    mounts+=(-v "$remote_root/tmp:$remote_root/tmp")
    xdg_env+=("TMPDIR=$remote_root/tmp")
  fi
fi

# A named volume that shadows a path the IMAGE does not have is created
# empty and owned by root, and this runs as the host user, so npm's first
# mkdir under ui/shared/node_modules fails with EACCES. The go and npm
# caches are the same story. One root container fixes the ownership of
# each mount point before anything else touches them.
#
# Guarded by a stat rather than chowned unconditionally: on a warm run
# the Go cache is thousands of files already owned correctly, and walking
# it every time would add more than the runner saves.
prepare='
set -eu
for d in /ci/.cache/go-build /ci/go/pkg/mod /ci/.npm /ci/.cache/retnd-tests-gate '"$(printf '%s ' "${nm_paths[@]}")"'; do
  [ -d "$d" ] || continue
  if [ "$(stat -c %u "$d")" != "'"$ci_uid"'" ]; then
    chown "'"$ci_uid:$ci_gid"'" "$d"
  fi
done
'

# npm ci inside the container, and only when the lockfile it was last run
# for has changed. The stamp lives in the volume rather than beside the
# lockfile, because the lockfile is on the host and shared with every
# other checkout.
bootstrap='
set -eu
for ws in '"${js_workspaces[*]}"'; do
  [ -d "$ws" ] || continue
  lock="$ws/package-lock.json"
  [ -f "$lock" ] || continue
  want="$(sha256sum "$lock" | cut -d" " -f1)"
  stamp="$ws/node_modules/.ci-docker-lockfile"
  if [ -f "$stamp" ] && [ "$(cat "$stamp")" = "$want" ]; then
    echo "==> ci-docker: $ws dependencies are current"
    continue
  fi
  echo "==> ci-docker: installing $ws dependencies (lockfile changed or volume empty)"
  ( cd "$ws" && npm ci )
  printf "%s" "$want" > "$stamp"
done
'

case "${1:-}" in
  --shell)
    shift
    say "a shell in $image ($platform)"
    ensure_image
    launch_tty docker run --rm ${cname[@]+"${cname[@]}"} -it --platform "$platform" "${mounts[@]}" "${fence[@]}" "${as_user[@]}" -w "$run_repo" "$image" ${xdg_env[@]+"${xdg_env[@]}"} bash
    ;;
  --exec|--deps|--shell)
    ensure_image
    docker run --rm "${run_label[@]}" --platform "$platform" "${mounts[@]}" --user 0:0 -w "$run_repo" "$image" \
      bash -c "$prepare"
    ;;&
  --exec)
    # Deliberately NOT preceded by the dependency bootstrap. --exec is for
    # one command, `go test` and `python3 -m unittest` are most of them,
    # and neither needs node_modules; paying an npm ci to find out a Go
    # test passes is how a runner stops being used. Ask for it with
    # --deps when the command does need them.
    shift
    [ "$#" -gt 0 ] || { echo "ci-docker: --exec needs a command" >&2; exit 2; }
    ensure_image
    launch docker run --rm ${cname[@]+"${cname[@]}"} --platform "$platform" "${mounts[@]}" "${fence[@]}" "${as_user[@]}" -w "$run_repo" "$image" ${xdg_env[@]+"${xdg_env[@]}"} "$@"
    ;;
  --deps)
    shift
    say "installing dependencies if the lockfiles moved"
    ensure_image
    docker run --rm "${run_label[@]}" --platform "$platform" "${mounts[@]}" "${fence[@]}" "${as_user[@]}" -w "$run_repo" "$image" bash -c "$bootstrap"
    [ "$#" -gt 0 ] || exit 0
    ensure_image
    launch docker run --rm ${cname[@]+"${cname[@]}"} --platform "$platform" "${mounts[@]}" "${fence[@]}" "${as_user[@]}" -w "$run_repo" "$image" ${xdg_env[@]+"${xdg_env[@]}"} "$@"
    ;;
esac

ensure_image
docker run --rm "${run_label[@]}" --platform "$platform" "${mounts[@]}" --user 0:0 -w "$run_repo" "$image" bash -c "$prepare"

say "installing dependencies if the lockfiles moved"
ensure_image
docker run --rm "${run_label[@]}" --platform "$platform" "${mounts[@]}" "${fence[@]}" "${as_user[@]}" -w "$run_repo" "$image" bash -c "$bootstrap"

say "running scripts/ci-local.sh in $image ($platform)"
ensure_image
launch docker run --rm ${cname[@]+"${cname[@]}"} --platform "$platform" "${mounts[@]}" "${fence[@]}" "${as_user[@]}" -w "$run_repo" "$image" \
  ${xdg_env[@]+"${xdg_env[@]}"} bash scripts/ci-local.sh "$@"
