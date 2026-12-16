#!/bin/sh
# Generates keycloak/realm-ijazah.e2e.json from realm-ijazah.json for AUTOMATED TESTS ONLY:
#   - enables direct access (password) grants on the `frontend` client
#   - removes the CONFIGURE_TOTP required action so headless logins work for admin users
# Never use the output for anything but a throwaway local stack. Requires jq.
set -eu
here="$(cd "$(dirname "$0")" && pwd)"
jq '(.clients[] | select(.clientId=="frontend") | .directAccessGrantsEnabled) = true
    | (.users[] | .requiredActions) = []
    | .displayName = "Ijazah verification (E2E TEST ONLY - passwords grant on, MFA off)"' \
   "$here/realm-ijazah.json" > "$here/realm-ijazah.e2e.json"
echo "wrote $here/realm-ijazah.e2e.json (git-ignore it; test use only)"
