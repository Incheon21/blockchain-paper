#!/bin/sh
# bikin realm-ijazah.e2e.json buat TES OTOMATIS doang: client frontend bisa login pake password,
# admin ga dipaksa pasang totp. butuh jq
set -eu
here="$(cd "$(dirname "$0")" && pwd)"
jq '(.clients[] | select(.clientId=="frontend") | .directAccessGrantsEnabled) = true
    | (.users[] | .requiredActions) = []
    | .displayName = "Ijazah verification (E2E TEST ONLY - passwords grant on, MFA off)"' \
  "$here/realm-ijazah.json" >"$here/realm-ijazah.e2e.json"
echo "wrote $here/realm-ijazah.e2e.json (git-ignore it; test use only)"
