#!/bin/sh
# Generates realm-ijazah.demo.json from realm-ijazah.json for the DEMO STACK ONLY (make demo).
# The output is checked in; rerun this script after editing realm-ijazah.json. Requires jq.
#
# Differences from the production-like realm (nothing else changes):
#   - no required actions: the admin users are not forced to enrol TOTP/MFA
#   - brute-force protection stays on but is relaxed (30 failures, wait at most 30 s)
#   - sslRequired=none: the demo runs on plain http inside the Docker network, so the check cannot
#     depend on which private address Docker assigns
#   - a demo-only client `demo-seed` with direct access (password) grants, used by the
#     one-shot demo-seed service. It does not exist in realm-ijazah.json.
#   - the student NIMs line up with infra/../siakad-mock/data/students.json:
#       student-2001 -> 13520001 (Budi Santoso), student-2002 -> 13520002 (Siti Rahmawati)
#     and one extra student, student-2003 -> 13518005 (Rizky Pratama), who owns the
#     SUPERSEDED + replacement pair of the seeded demo data.
#   - passwords are the same DEV ONLY values; the credential label says DEMO ONLY.
# Never import this file into anything that is not a throwaway local stack.
# Usage: sh make-demo-realm.sh            writes realm-ijazah.demo.json next to this script
#        sh make-demo-realm.sh --stdout   prints the realm instead (used by scripts/check-demo-realm.sh)
set -eu
here="$(cd "$(dirname "$0")" && pwd)"
gen() {
  jq '
    def student($id; $user; $first; $last; $nim):
      { id: $id, username: $user, enabled: true, emailVerified: true,
        email: ($user + "@ijazah.example.invalid"), firstName: $first, lastName: $last,
        attributes: { nim: [$nim] },
        credentials: [ { type: "password", value: ("DevOnly-" + $user + "-2026"), temporary: false } ],
        realmRoles: ["student"], requiredActions: [] };
  
    .displayName = "Ijazah verification (DEMO ONLY - MFA off, relaxed lockout, password-grant seed client)"
    | .sslRequired = "none"
    | .failureFactor = 30
    | .maxFailureWaitSeconds = 30
    | .waitIncrementSeconds = 5
    | .minimumQuickLoginWaitSeconds = 5
    | .clients += [
        ( .clients[] | select(.clientId == "frontend")
          | { clientId: "demo-seed",
              name: "DEMO ONLY: seed/test client (password grant). Not present in the production-like realm.",
              enabled: true, protocol: "openid-connect", publicClient: true,
              standardFlowEnabled: false, implicitFlowEnabled: false, directAccessGrantsEnabled: true,
              serviceAccountsEnabled: false, bearerOnly: false, fullScopeAllowed: true,
              protocolMappers: .protocolMappers } )
      ]
    | .users |= (
        map( .requiredActions = []
             | .credentials |= map(.userLabel = "DEMO ONLY dev password (see DEMO.md)")
             | if .username == "student-2001" then .attributes.nim = ["13520001"] | .firstName = "Budi" | .lastName = "Santoso"
               elif .username == "student-2002" then .attributes.nim = ["13520002"] | .firstName = "Siti" | .lastName = "Rahmawati"
               else . end )
        + [ student("0b5a0001-0000-4000-8000-000000000013"; "student-2003"; "Rizky"; "Pratama"; "13518005")
            | .credentials[0].userLabel = "DEMO ONLY dev password (see DEMO.md)" ] )
  ' "$here/realm-ijazah.json"
}
if [ "${1:-}" = "--stdout" ]; then
  gen
  exit 0
fi
gen > "$here/realm-ijazah.demo.json"
echo "wrote $here/realm-ijazah.demo.json (demo stack only)"
