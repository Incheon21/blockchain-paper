#!/bin/sh
# Waits until the named services of the demo compose project report "healthy" (or, for a service
# without a healthcheck, "running"). Usage: sh scripts/demo-wait.sh [-t SECONDS] service...
# Needs only the docker CLI. Exit 0 when all are ready, 1 on timeout or when a container has exited.
set -eu
timeout=600
if [ "${1:-}" = "-t" ]; then timeout="$2"; shift 2; fi
compose="docker compose -f infra/docker-compose.demo.yml"
deadline=$(( $(date +%s) + timeout ))
for svc in "$@"; do
  while :; do
    cid="$($compose ps -q "$svc" 2>/dev/null | head -n 1 || true)"
    state=""
    if [ -n "$cid" ]; then
      state="$(docker inspect -f '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}-{{end}}' "$cid" 2>/dev/null || true)"
    fi
    case "$state" in
      "running healthy"|"running -") break ;;
      exited*|dead*)
        echo "service $svc is not running ($state). See: make demo-logs SERVICE=$svc" >&2
        exit 1 ;;
    esac
    if [ "$(date +%s)" -ge "$deadline" ]; then
      echo "timeout waiting for $svc (last state: ${state:-none}). See: make demo-logs SERVICE=$svc" >&2
      exit 1
    fi
    sleep 3
  done
  echo "ready: $svc"
done
