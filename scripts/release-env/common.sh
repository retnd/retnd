# Sourced by bootstrap.sh and gate-env.sh (HERE is set by the caller): where the pins come
# from and where the pinned linter lives. Nothing here is a pin of its own: the linter
# version and the Node major are read from scripts/ci/pins.env and the Go from core/go.mod,
# the same places scripts/ci-local.sh reads, so this project cannot drift from the gate.
# shellcheck shell=bash

ROOT="$(cd "$HERE/../.." && pwd)"
# An optional local .env (copied from .env.example) for the few knobs this project has.
# shellcheck source=/dev/null
if [ -f "$HERE/.env" ]; then set -a; . "$HERE/.env"; set +a; fi

pin() { awk -v k="$1" 'index($0, k "=") == 1 { print substr($0, length(k) + 2); exit }' "$ROOT/scripts/ci/pins.env"; }
GOLANGCI_LINT_VERSION="$(pin GOLANGCI_LINT_VERSION)"
NODE_MAJOR="$(pin NODE_MAJOR)"
GO_FLOOR="$(awk '$1 == "go" { print $2; exit }' "$ROOT/core/go.mod")"
if [ -z "$GOLANGCI_LINT_VERSION" ] || [ -z "$NODE_MAJOR" ] || [ -z "$GO_FLOOR" ]; then
  echo "release-env: could not read GOLANGCI_LINT_VERSION and NODE_MAJOR from scripts/ci/pins.env, or the go line of core/go.mod" >&2
  exit 2
fi

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
# Outside the tree on purpose: the linter is about 60 MB, and under the git common dir it is
# shared by every worktree, never committed, and never part of a Docker build context.
LINTER_DIR="${RELEASE_ENV_LINTER_DIR:-$(git -C "$ROOT" rev-parse --path-format=absolute --git-common-dir)/release-env/bin/$OS-$ARCH}"

# The newest nvm-installed Node of the pinned major, or nothing.
node_bin() {
  local d best=""
  for d in "$HOME"/.nvm/versions/node/v"$NODE_MAJOR".*/bin; do
    [ -x "$d/node" ] || continue
    if [ -z "$best" ] || [ "$(printf '%s\n%s\n' "$best" "$d" | sort -t. -k2,2n -k3,3n | tail -n 1)" = "$d" ]; then best="$d"; fi
  done
  printf '%s' "$best"
}
