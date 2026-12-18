#!/usr/bin/env bash
# Runs a command in the environment the release gate needs, in the checkout this script is in:
#
#   bash scripts/release-env/gate-env.sh bash scripts/release/record-local-gate.sh --preflight --shards
#
# Every line below is here because skipping it cost a run of the 0.8.1 cut
# (docs/reference/release-env.md has the register).
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/release-env/common.sh
. "$HERE/common.sh"
cd "$ROOT"

# The pinned linter goes first on PATH. Do NOT export GOLANGCI_LINT_DIR: ci-local.sh prepends it to
# PATH itself, and the gate's self-tests plant a fake golangci-lint on PATH to prove the gate notices,
# so with the variable exported the real linter wins and about 70 self-test checks fail.
[ -x "$LINTER_DIR/golangci-lint" ] || { echo "gate-env: no golangci-lint in $LINTER_DIR; run bash scripts/release-env/bootstrap.sh linter" >&2; exit 2; }
export PATH="$LINTER_DIR:$PATH"
unset GOLANGCI_LINT_DIR

# The Node major the gate pins. A developer Mac's default Node is often newer and the preflight refuses it.
nb="$(node_bin)"
if [ -n "$nb" ]; then export PATH="$nb:$PATH"; fi

# An exported DOCKER_DEFAULT_PLATFORM pushes every container onto one architecture, and the preflight refuses it.
unset DOCKER_DEFAULT_PLATFORM

export VITEST_MAX_WORKERS="${VITEST_MAX_WORKERS:-3}"   # more workers made the vitest suites flaky on a shared Mac
export RETND_UI_BROWSER_ALLOW_LOCAL=1                   # the Chromium lane may run here, through the Playwright lock
exec "$@"
