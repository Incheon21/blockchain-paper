#!/bin/sh
# cek tool yang dibutuhin, ga nginstall apa apa. docker opsional
set -u

failed=0
for tool in git go node npm curl; do
  if command -v "$tool" >/dev/null 2>&1; then
    printf 'OK: %s is installed\n' "$tool"
  else
    printf 'MISSING: %s\n' "$tool"
    failed=1
  fi
done

if command -v docker >/dev/null 2>&1; then
  if docker compose version >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    printf 'OK (optional): Docker and its daemon are available (only needed for the Docker demo and network/)\n'
  else
    printf 'NOTE (optional): Docker is installed but not usable; the native demos do not need it\n'
  fi
else
  printf 'NOTE (optional): Docker is not installed; the native demos do not need it\n'
fi

exit "$failed"
