#!/bin/sh
# Checks that infra/keycloak/realm-ijazah.demo.json is valid JSON and equals what its generator produces
# from realm-ijazah.json. Skipped (exit 0) when jq is not installed. Writes no files.
set -eu
f=infra/keycloak/realm-ijazah.demo.json
command -v jq >/dev/null 2>&1 || { echo "jq not installed; demo realm check skipped"; exit 0; }
have="$(jq -S . "$f")"
want="$(sh infra/keycloak/make-demo-realm.sh --stdout | jq -S .)"
if [ "$have" = "$want" ]; then
  echo "demo realm matches its generator"
else
  echo "$f is stale: run sh infra/keycloak/make-demo-realm.sh and commit the result" >&2
  exit 1
fi
