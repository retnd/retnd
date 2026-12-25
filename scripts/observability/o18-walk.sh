#!/usr/bin/env bash
set -euo pipefail

name=retnd-o18-walk
volume=retnd-o18-walk-npm
image=node:24-bookworm
port="${O18_WALK_PORT:-8765}"
root="$(cd "$(dirname "$0")/../.." && pwd)"

usage() {
  cat >&2 <<EOF
usage: scripts/observability/o18-walk.sh start | stop | status

start   serves the web UI against its mock API at http://127.0.0.1:$port/settings
        from one throw-away container (first start installs the UI's packages,
        about a minute). Nothing real is reachable from it: no engine, no
        deployment, no credential. Edits live in the page and a reload resets them.
stop    removes the container and the package cache volume it used.
status  says whether it is up and where.

The sheet to walk with is docs/o18-walk.md. O18_WALK_PORT picks another port.
EOF
  exit 2
}

need_docker() {
  command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1 || {
    echo "o18-walk: no Docker daemon answers on this machine, so there is nothing to serve it from" >&2
    exit 3
  }
}

remove_all() {
  failed=0
  if docker inspect "$name" >/dev/null 2>&1; then
    docker rm -f "$name" >/dev/null || { echo "o18-walk: could not remove container $name" >&2; failed=1; }
  fi
  if docker volume inspect "$volume" >/dev/null 2>&1; then
    docker volume rm "$volume" >/dev/null || { echo "o18-walk: could not remove volume $volume" >&2; failed=1; }
  fi
  return "$failed"
}

start() {
  need_docker
  if docker inspect "$name" >/dev/null 2>&1; then
    echo "o18-walk: $name is already there; run '$0 stop' first, or '$0 status'" >&2
    exit 1
  fi
  trap 'echo "o18-walk: interrupted, removing what this start made" >&2; sleep 2; remove_all || true; exit 130' INT TERM
  docker run -d --name "$name" --memory 3g --cpus 2 --pids-limit 2048 \
    -p "127.0.0.1:$port:5173" -v "$root:/src:ro" -v "$volume:/root/.npm" "$image" \
    bash -c 'set -e
      mkdir /work
      tar -C /src -cf - --exclude=node_modules --exclude=.git ui apps scripts/observability/o18-walk | tar -C /work -xf -
      cd /work/ui/shared
      npm ci --ignore-scripts --no-audit --no-fund
      cp /work/scripts/observability/o18-walk/vite.walk.config.mjs .
      exec npx vite --config vite.walk.config.mjs' >/dev/null || {
    echo "o18-walk: docker run failed (is port $port taken?); removing what it made" >&2
    remove_all || true
    exit 1
  }
  for _ in $(seq 1 150); do
    if curl -fsS -o /dev/null "http://127.0.0.1:$port/" 2>/dev/null; then
      dirty=""
      [ -z "$(git -C "$root" status --porcelain 2>/dev/null)" ] || dirty=" plus uncommitted changes"
      echo "o18-walk: up, serving $(git -C "$root" rev-parse --short=9 HEAD)$dirty of $root"
      echo "o18-walk: open http://127.0.0.1:$port/settings and walk docs/o18-walk.md"
      echo "o18-walk: when you are done: bash scripts/observability/o18-walk.sh stop"
      trap - INT TERM
      return 0
    fi
    if [ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null)" != "true" ]; then
      echo "o18-walk: the container stopped before it answered; its log:" >&2
      docker logs --tail 40 "$name" >&2 || true
      remove_all || true
      exit 1
    fi
    sleep 2
  done
  echo "o18-walk: no answer from http://127.0.0.1:$port/ after 300 seconds; its log:" >&2
  docker logs --tail 40 "$name" >&2 || true
  remove_all || true
  exit 1
}

stop() {
  need_docker
  remove_all || { echo "o18-walk: stop failed, something is still there; check 'docker ps -a' and 'docker volume ls'" >&2; exit 1; }
  echo "o18-walk: stopped, container and package cache removed"
}

status() {
  need_docker
  if [ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null)" = "true" ]; then
    echo "o18-walk: up at http://127.0.0.1:$port/settings"
  else
    echo "o18-walk: not running"
    exit 1
  fi
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  status) status ;;
  *) usage ;;
esac
