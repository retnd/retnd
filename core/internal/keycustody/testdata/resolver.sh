#!/bin/sh
set -eu
mode=$1
counter=$2
key=${3:-}
echo run >> "$counter"
runs=$(wc -l < "$counter")
runs=$((runs))
case $mode in
  ok)
    cat "$key"
    ;;
  fail)
    echo "RETND-STDERR-CANARY-1513 the resolver could not reach its secrets manager" >&2
    exit 1
    ;;
  once)
    if [ "$runs" -gt 1 ]; then
      echo "RETND-STDERR-CANARY-1513 the resolver failed on run $runs" >&2
      exit 1
    fi
    cat "$key"
    ;;
  sleep)
    cat "$key"
    sleep 30
    ;;
  keyonstderr)
    echo "RETND-STDERR-CANARY-1513 the resolver echoed what it read:" >&2
    cat "$key" >&2
    exit 1
    ;;
  *)
    echo "resolver.sh: unknown mode $mode" >&2
    exit 2
    ;;
esac
