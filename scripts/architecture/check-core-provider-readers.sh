#!/usr/bin/env bash
set -euo pipefail

exec python3 "$(cd "$(dirname "$0")/../.." && pwd)/scripts/bdtools/architecture/check_core_provider_readers.py" "$@"
