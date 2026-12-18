#!/usr/bin/env bash
set -euo pipefail
exec python3 "$(cd "$(dirname "$0")/../.." && pwd)/scripts/bdtools/e2e/ui_burn_in.py" run "$@"
