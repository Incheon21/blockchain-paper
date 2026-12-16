#!/bin/sh
# Checks the machine before `make demo`: docker CLI, compose plugin, a reachable daemon and free ports.
# Skips the port check when the demo project is already running (re-running `make demo` is fine).
set -u
fail=0
command -v docker >/dev/null 2>&1 || { echo "docker not found. Install Docker (with the Compose plugin)." >&2; exit 1; }
docker compose version >/dev/null 2>&1 || { echo "'docker compose' is not available. Install Docker Compose v2." >&2; exit 1; }
docker info >/dev/null 2>&1 || { echo "Cannot reach the Docker daemon. Start Docker Desktop (or the docker service) first." >&2; exit 1; }
running="$(docker compose -f infra/docker-compose.demo.yml ps -q 2>/dev/null | head -n 1)"
if [ -n "$running" ]; then
  echo "demo project already has containers; skipping the port check"
  exit 0
fi
if command -v nc >/dev/null 2>&1; then
  for p in 5173 8080 8090 8091 8180 "${DEMO_PG_PORT:-5432}"; do
    if nc -z 127.0.0.1 "$p" >/dev/null 2>&1; then
      echo "port $p is already in use on this machine. Free it first (see DEMO.md, 'Pemecahan masalah')." >&2
      fail=1
    fi
  done
else
  echo "nc not found; skipping the port check"
fi
[ "$fail" -eq 0 ] || exit 1
echo "preflight ok"
