#!/bin/sh
# bikin realm-ijazah.demo.json dari realm-ijazah.json, jalanin lagi kalo realm aslinya diubah. butuh jq.
#
# bedanya sama realm asli:
#   - admin ga dipaksa pasang totp
#   - batas brute force dilonggarin (30 kali salah, nunggu maksimal 30 detik)
#   - sslRequired=none soalnya demo pake http
#   - ada client `demo-seed` yang bisa login pake password
#   - nim mahasiswa disamain sama siakad-mock/data/students.json, ditambah student-2003 (Rizky Pratama)
# jangan diimport ke keycloak selain demo.
#
# cara pake: sh make-demo-realm.sh            nulis realm-ijazah.demo.json
#            sh make-demo-realm.sh --stdout   print doang (dipake scripts/check-demo-realm.sh)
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
gen >"$here/realm-ijazah.demo.json"
echo "wrote $here/realm-ijazah.demo.json (demo stack only)"
