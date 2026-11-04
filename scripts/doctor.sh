#!/bin/sh
# Report prerequisites without installing dependencies or starting services.
set -u

failed=0
for tool in git go node docker; do
  if command -v "$tool" >/dev/null 2>&1; then
    printf 'OK: %s is installed\n' "$tool"
  else
    printf 'MISSING: %s\n' "$tool"
    failed=1
  fi
done

if command -v docker >/dev/null 2>&1; then
  if docker compose version >/dev/null 2>&1; then
    printf 'OK: Docker Compose is available\n'
  else
    printf 'MISSING: Docker Compose plugin\n'
    failed=1
  fi

  if docker info >/dev/null 2>&1; then
    printf 'OK: Docker daemon is reachable\n'
  else
    printf 'UNAVAILABLE: Docker daemon; start Docker and check access before running Fabric\n'
    failed=1
  fi
fi

exit "$failed"
