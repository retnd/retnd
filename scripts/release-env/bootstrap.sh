#!/usr/bin/env bash
# Sets up, or checks, a computer for the release gate (docs/reference/release-env.md).
#
#   bash scripts/release-env/bootstrap.sh check     read-only: what is missing and which known traps are set
#   bash scripts/release-env/bootstrap.sh fixture   arm64 hosts: build the SFTP fixture and tag it atmoz/sftp:alpine
#   bash scripts/release-env/bootstrap.sh linter    install the pinned golangci-lint for this host
#   bash scripts/release-env/bootstrap.sh prepull   pull the pinned third-party images one at a time, after reading Docker Hub's limit
#   bash scripts/release-env/bootstrap.sh all       check, fixture (arm64 only), linter, prepull, check again
#
# The release key is the one thing it never sets up or reads: the owner loads it at the keyboard,
# and the recorder's --preflight checks it.
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/release-env/common.sh
. "$HERE/common.sh"
COMPOSE=(docker compose -f "$HERE/docker-compose.yml")
FAILED=0
ok() { printf 'ok    %s\n' "$*"; }
bad() { printf 'FAIL  %s\n' "$*"; FAILED=1; }
note() { printf 'note  %s\n' "$*"; }
is_arm() { [ "$ARCH" = arm64 ] || [ "$ARCH" = aarch64 ]; }

hub_remaining() { # read-only: a HEAD on Docker's rate-limit probe repository spends no pull
  local t h
  t="$(curl -fsS -m 20 'https://auth.docker.io/token?service=registry.docker.io&scope=repository:ratelimitpreview/test:pull' \
    | python3 -c 'import sys, json; print(json.load(sys.stdin)["token"])')" || return 1
  h="$(curl -sS -m 20 --head -H "Authorization: Bearer $t" https://registry-1.docker.io/v2/ratelimitpreview/test/manifests/latest)" || return 1
  awk -F'[:;]' 'tolower($1) == "ratelimit-remaining" { gsub(/[ \r]/, "", $2); print $2; exit }' <<<"$h"
}

prepull_images() { "${COMPOSE[@]}" --profile prepull config --images; }

check() {
  local v nm nb arch img miss h load free
  if v="$(docker info --format '{{.ServerVersion}} {{.Architecture}}' 2>/dev/null)"; then ok "docker answers ($v)"; else bad "docker does not answer"; fi
  nm="$(node --version 2>/dev/null || true)"; nb="$(node_bin)"
  if [ "${nm%%.*}" = "v$NODE_MAJOR" ]; then ok "node $nm is the pinned major ($NODE_MAJOR, scripts/ci/pins.env)"
  elif [ -n "$nb" ]; then ok "node $NODE_MAJOR is installed ($nb); gate-env.sh puts it first on PATH"
  else bad "no Node $NODE_MAJOR (default node: ${nm:-none}); install one, for example nvm install $NODE_MAJOR"; fi
  if [ -x "$LINTER_DIR/golangci-lint" ]; then
    v="$("$LINTER_DIR/golangci-lint" --version 2>/dev/null || true)"
    case "$v" in
      *"version $GOLANGCI_LINT_VERSION "*) ok "golangci-lint $GOLANGCI_LINT_VERSION in $LINTER_DIR" ;;
      *) bad "$LINTER_DIR/golangci-lint is not $GOLANGCI_LINT_VERSION (${v:0:60}); run bootstrap.sh linter" ;;
    esac
  else bad "no golangci-lint in $LINTER_DIR (bootstrap.sh linter)"; fi
  if [ -n "${GOLANGCI_LINT_DIR:-}" ]; then bad "GOLANGCI_LINT_DIR is set; unset it, it makes the real linter beat the self-tests' planted fake"; else ok "GOLANGCI_LINT_DIR is not set"; fi
  if [ -n "${DOCKER_DEFAULT_PLATFORM:-}" ]; then bad "DOCKER_DEFAULT_PLATFORM=$DOCKER_DEFAULT_PLATFORM is set; the preflight refuses it"; else ok "DOCKER_DEFAULT_PLATFORM is not set"; fi
  if is_arm; then
    arch="$(docker image inspect --format '{{.Os}}/{{.Architecture}}' atmoz/sftp:alpine 2>/dev/null || true)"
    if [ "$arch" = linux/arm64 ]; then ok "atmoz/sftp:alpine is a native arm64 build"
    else bad "atmoz/sftp:alpine is missing or not arm64 (${arch:-missing}); run bootstrap.sh fixture, and never docker pull it on arm64"; fi
  fi
  # The prepull list is copied from the sources that name each image. One missing from the tree has drifted.
  miss=""
  while IFS= read -r img; do
    [ -n "$img" ] || continue
    git -C "$ROOT" grep -qF -e "$img" -- ':!scripts/release-env' ':!docs' ':!provenance' || miss="$miss ${img}"
  done < <(prepull_images)
  if [ -z "$miss" ]; then ok "every image in the prepull profile is still named in the tree"; else bad "prepull images no longer named in the tree:$miss (update docker-compose.yml)"; fi
  h="$(hub_remaining || true)"
  if [ -z "$h" ]; then note "could not read Docker Hub's limit"
  elif [ "$h" -ge 50 ]; then ok "Docker Hub pulls left: $h"
  else bad "Docker Hub pulls left: $h (need 50 or more; the window is an hour)"; fi
  load="$(uptime | awk -F'load averages?: *' '{ split($2, a, /[, ]+/); print a[2] }')"
  free="$(df -Pk "$ROOT" | awk 'NR == 2 { printf "%d", $4 / 1048576 }')"
  note "load(5m)=$load free-disk=${free}G (the gate wants the 5 minute load under 10 and 60 GiB free)"
  return "$FAILED"
}

fixture() {
  if ! is_arm; then echo "not an arm64 host: docker pull atmoz/sftp:alpine works here, nothing to build"; return 0; fi
  "${COMPOSE[@]}" --profile fixtures-arm64 build sftp-fixture
  docker image inspect --format '{{.Os}}/{{.Architecture}} {{.Id}}' atmoz/sftp:alpine
}

linter() { # the same command scripts/ci-local.sh names in its install hint
  mkdir -p "$LINTER_DIR"
  GOTOOLCHAIN="go$GO_FLOOR" GOBIN="$LINTER_DIR" go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$GOLANGCI_LINT_VERSION"
  "$LINTER_DIR/golangci-lint" --version
}

prepull() {
  local h img
  h="$(hub_remaining || echo 0)"
  [ "${h:-0}" -ge 50 ] || { echo "Docker Hub has ${h:-0} pulls left, need 50 or more. Wait up to an hour and retry." >&2; return 3; }
  while IFS= read -r img; do
    [ -n "$img" ] || continue
    docker pull "$img"
  done < <(prepull_images)
}

case "${1:-check}" in
  check) check ;;
  fixture) fixture ;;
  linter) linter ;;
  prepull) prepull ;;
  all) check || true; fixture; linter; prepull; check ;;
  *) sed -n 2,9p "$0" >&2; exit 2 ;;
esac
