#!/usr/bin/env bash
set -euo pipefail

exec python3 "$(cd "$(dirname "$0")/../.." && pwd)/scripts/bdtools/architecture/run_core_tests.py" "$@"
