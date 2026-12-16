# Backend (Go)

REST API between the browser, Keycloak, PostgreSQL, the academic oracle and Hyperledger Fabric. It is the only Fabric client. It implements `contracts/backend.openapi.yaml` (frozen). Module: `github.com/Incheon21/blockchain-paper/backend`; it imports `../attestation` through a `replace` directive.

Status: a prototype with unit tests and a PostgreSQL integration test. The real Fabric Gateway client has been driven by curl against a live native Fabric 2.5.9 network (see `native-fabric/README.md`; no automated test covers it). Everything marked "tested" below ran against the in-memory fake ledger, a simulated oracle, a local JWKS server and, for the SQL store, PostgreSQL 16.

## Run

```sh
# 1. Fully self-contained development mode: fake ledger, simulated oracle, in-memory store.
#    Needs only an OIDC issuer for token validation (Keycloak from infra/, or any issuer whose JWKS you control).
cd backend
cp .env.example .env            # edit if needed; .env is git-ignored
set -a; . ./.env; set +a
ORACLE_MOCK=1 FABRIC_MOCK=1 DATABASE_URL= go run ./cmd/server

# 2. With PostgreSQL + the real oracle service, still a fake ledger:
#    apply backend/migrations (infra/docker-compose.app.yml does this), set DATABASE_URL, ORACLE_URL, ORACLE_API_KEY, FABRIC_MOCK=1.

# 3. Real network: FABRIC_MOCK unset, FABRIC_CRYPTO_DIR and FABRIC_PEER_ENDPOINT_<ORG> set (see below).
```

Docker (build context is the repository root):

```sh
docker build -f backend/Dockerfile -t diploma-backend .                      # distroless, nonroot, backend only
docker build -f backend/Dockerfile --target backend-demo -t diploma-backend-demo .   # + /usr/local/bin/demoseed
```

`backend -healthcheck` does one GET to `/healthz` (database ping) on `LISTEN_ADDR` and exits 0 or 1; the image has no shell or wget, so the Dockerfile and compose files use it as the healthcheck.

`cmd/demoseed` is a one-shot tool for the demo stack (`make demo`, `../DEMO.md`): it logs in through the Keycloak token endpoint with the demo-only client `demo-seed` (exists only in `infra/keycloak/realm-ijazah.demo.json`), issues, revokes and replaces diplomas through this REST API and writes sample PDFs plus a README with the expected verdicts. Tests run it against the real handlers over the fake ledger. With `-dev-auth` it gets its tokens from `POST /dev/token` of a backend started with `DEV_AUTH=1` instead of Keycloak (native demo, `make demo-native`); the Docker flow is unchanged.

Tests and checks:

```sh
cd backend && gofmt -l . && go vet ./... && go test ./...
# SQL store tests need a throwaway database with backend/migrations applied:
TEST_DATABASE_URL='postgres://user@host:port/db?sslmode=disable' go test ./internal/store
```

### FABRIC_MOCK=1 (for the frontend and tests)

`FABRIC_MOCK=1` swaps in `internal/fabric.Mock`, an in-memory fake of the chaincode in `contracts/chaincode-api.md`. It enforces roles, the issuer registry, per-issuer oracle keys (revoked keys never verify), real attestation v2 verification (binding, purpose, freshness against its own transaction clock, status GRADUATED), challenge replay protection, holder uniqueness, the ACTIVE / REVOKED / SUPERSEDED state machine with `version`, history, anchors and `PurgeHolder`. At startup it registers `ITBMSP` and `UnivBMSP` and every key the oracle publishes at `GET /keys` (retrying for about 90 seconds), as a Regulator would. It does not model endorsement policies, MVCC conflicts or persistence: the ledger is empty after a restart, so do not combine it with a persistent PostgreSQL volume you care about.

`ORACLE_MOCK=1` replaces the oracle with an in-process simulation (`internal/oracle.Sim`) that signs real v2 envelopes. Its synthetic SIAKAD knows NIMs `13521001`, `13521002`, `13521003`, `13520010`, `18221001` with the names and certificate numbers of `backend/migrations/seed/dev_seed.sql`. Any other NIM yields `NO_RECORD`; a mismatching name, program, date or certificate number yields `NOT_GRADUATED` with the unsigned hint `CLAIMS_MISMATCH`.

## Configuration

Names follow `contracts/identities.md`. Defaults in brackets.

| Variable | Meaning |
|---|---|
| `LISTEN_ADDR` [`:$PORT` or `:8080`] | listen address |
| `FRONTEND_URL` [`http://localhost:5173`] | base of the QR URL `<FRONTEND_URL>/v/<issuerMSP>/<diplomaId>` |
| `CORS_ORIGINS` [`http://localhost:5173`] | comma separated allow-list; never `*` |
| `DATABASE_URL` | PostgreSQL URL. Empty is allowed only with `FABRIC_MOCK=1` or `ALLOW_MEMORY_STORE=1` (memory store) |
| `OIDC_ISSUER`, `OIDC_AUDIENCE` [`backend`] | expected `iss` and `aud` |
| `DEV_AUTH` | `1` = native demo only: the backend signs RS256 tokens itself and serves `GET /dev/jwks`, `GET /dev/users`, `POST /dev/token {"user":"<persona>"}` (the eight users of the demo realm, no passwords). **Refuses to start unless `FABRIC_MOCK=1`**, prints a warning banner, and the routes do not exist otherwise. Under `DEV_AUTH` the defaults are `OIDC_ISSUER=http://localhost:8080/dev` and `OIDC_JWKS_URL=http://127.0.0.1:<port>/dev/jwks`; the normal `auth.Validator` checks the tokens unchanged (`internal/devauth`) |
| `OIDC_JWKS_URL` [`<issuer>/protocol/openid-connect/certs`] | override when the issuer host is not reachable from the backend |
| `ORACLE_URL` [`http://localhost:8090`], `ORACLE_API_KEY`, `ORACLE_TIMEOUT` [`10s`], `ORACLE_MOCK` | oracle access (`Authorization: Bearer`) |
| `FABRIC_MOCK` | `1` = fake ledger |
| `FABRIC_CRYPTO_DIR` [`network/organizations`], `FABRIC_CHANNEL` [`diplomas`], `FABRIC_CHAINCODE` [`diploma-registry`] | Gateway settings |
| `FABRIC_PEER_ENDPOINT_<ORG>` | `host:port` per org. `<ORG>` is `ITB`/`ITBMSP`, `REGULATOR`/`REGULATORMSP`, `UNIVB`/`UNIVBMSP` (the compose file uses the `...MSP` form) |
| `FABRIC_TLS_NAME_<ORG>` [`peer0.<domain>`] | TLS server name override |
| `FABRIC_READER_MSP` [`ITBMSP`] | org whose `reader` identity serves public verification |
| `KNOWN_ISSUER_MSPS` [orgs with a peer endpoint minus Regulator] | MSPs the admin views ask the ledger about |
| `AUDIT_SALT` | keys the actor pseudonyms; if empty a random one is used per process (pseudonyms then change on restart) |
| `AUDIT_ANCHOR_INTERVAL` [`10m`], `RECONCILE_INTERVAL` [`30s`], `OUTBOX_STUCK_AFTER` [`2m`], `CHALLENGE_TTL` [`2m`] | background jobs |
| `MOCK_REQUIRE_EMPTY_DB` | `1` (demo stack): with `FABRIC_MOCK=1` refuse to start if the database already holds diplomas or audit entries, because the fake ledger is empty after every restart |
| `RATE_LIMIT_PER_MINUTE` [`60`], `MAX_BODY_BYTES` [`1048576`], `TRUST_PROXY` | limits |

`.env.example` has a copy-paste starting point with dev values only.

### Fabric identities

The identity for a call is chosen from the caller's role and `msp` claim, never from request fields: registrar (`<org>-registrar`) for issue, issuerAdmin (`<org>-issuerAdmin`) for revoke, replace and erasure by an institution admin, `regulator-governanceAdmin` for governance, anchoring and Regulator erasure, `<FABRIC_READER_MSP>-reader` for evaluates. Files are read from `<FABRIC_CRYPTO_DIR>/peerOrganizations/<domain>/users/<user>/msp/{signcerts,keystore}` and the peer TLS CA from `.../peers/peer0.<domain>/tls/ca.crt`; an optional `users/<user>/tls/client.{crt,key}` pair enables client TLS. Connections are opened lazily on first use, so the backend can start before the network. The Gateway runs against the identity's own org peer and relies on its service discovery to collect the other endorsers required by the policy (Regulator plus the issuer).

## Endpoints

All under `/api/v1`. Error bodies are `{code, reason, message}` (`code` is the chaincode `E_*` code where the chaincode refused, otherwise `E_BAD_REQUEST`, `E_FORBIDDEN`, `E_UNAUTHENTICATED`, `E_NOT_FOUND`, `E_CONFLICT`, `E_RATE_LIMITED`, `E_UPSTREAM_UNAVAILABLE`, ...; `reason` is the oracle's unsigned hint such as `CLAIMS_MISMATCH`, or empty).

| Endpoint | Who | Notes |
|---|---|---|
| `POST /verify` | public, rate limited | `{issuerMSP, diplomaId, documentDigest}` -> `VerifyResult`. A valid bearer token only changes the pseudonymous audit actor |
| `GET /share/{token}`, `GET /share/{token}/pdf` | public, token-gated, rate limited | 404 for unknown, expired, revoked or malformed tokens |
| `GET /diplomas`, `GET /diplomas/{id}/pdf` | `institution-registrar`, `institution-admin` | own issuer only (`msp` claim); PDF only after commit |
| `POST /diplomas` | `institution-registrar` | 201 on valid commit; 422 `{code, reason}` on oracle/chaincode refusal; 502 when ledger or oracle is down (row stays recoverable) |
| `POST /diplomas/{id}/revoke`, `POST /diplomas/{id}/replace` | `institution-admin` | replace keeps the same NIM, creates version+1 |
| `GET /me/diplomas`, `POST /me/diplomas/{id}/share`, `DELETE /me/shares/{token}` | `student` | matched by the `nim` claim; token creation limited to 1..720 hours |
| `GET/POST /admin/issuers`, `PATCH /admin/issuers/{msp}` | `regulator-admin` | list is `[{mspId, enabled, ...}]` |
| `GET/POST /admin/oracle-keys`, `DELETE /admin/oracle-keys/{issuerMSP}/{keyId}` | `regulator-admin` | list is `[{issuerMSP, keyId, publicKey, revoked, ...}]`; POST without `publicKey` fetches it from the oracle's `/keys` |
| `GET /admin/audit[?diplomaId=&issuerMSP=]` | `regulator-admin` | `{entries, anchors, history?}`; no personal data |
| `POST /admin/audit/verify-chain` | `regulator-admin` | `{ok, firstBadSeq?, entries, anchorsChecked, problem?}` |
| `POST /admin/erasure/{diplomaId}` | `regulator-admin`, `institution-admin` (own issuer) | idempotent and resumable; order: chain purge, oracle `DELETE /holders/{issuerMSP}/{diplomaId}` for each of the holder's diplomas, then off-chain rows |
| `GET /healthz` | anyone | database ping |

There is no list or search endpoint for the public. Institution lists are limited to the caller's `msp`, student lists to their `nim`, and the audit view is Regulator-only.

## Verification and verdicts

`POST /verify`: the ledger `VerifyDiploma` evaluate runs first. Only when the record is found, ACTIVE and the digest matches does the backend ask the oracle for a fresh `VERIFY` attestation (challenge from `attestation.ChallengeBook`, consumed once). The envelope is checked with `attestation.Verifier` using the non-revoked keys returned by `ReadOracleKeys` for that issuer, then merged with `attestation.Combine`. `service.MapVerdict` applies D5 in the order documented in the OpenAPI file: `NOT_FOUND`, `REVOKED`, `SUPERSEDED`, `INVALID` (hash mismatch, or valid evidence saying `NOT_GRADUATED`/`NO_RECORD`), `INCONCLUSIVE` (any other evidence outcome), `VALID`. `TestMapVerdictTable` covers every row.

- Oracle unreachable, 401 (bad API key), 5xx, expired, stale, unknown key, bad signature, replayed challenge: `INCONCLUSIVE` with `academicEvidence` naming the outcome. Never `INVALID`.
- Oracle 4xx other than 401 (for example 409 id bound to another holder, 413): hard error, HTTP 502 `E_ORACLE_REJECTED`, no verdict.
- Ledger unreachable: HTTP 503 `E_LEDGER_UNAVAILABLE`, no verdict.
- When the oracle is skipped (not found, revoked, superseded, hash mismatch) `academicEvidence` is `NOT_CHECKED` and `academicStatus` is `INCONCLUSIVE`.
- Each answered verification is appended to the audit chain: pseudonymous actor (`anonymous`, `share`, or `u:` + truncated HMAC of the Keycloak subject), opaque diploma id, issuer MSP, verdict. If the append fails, the answer is still returned and the failure is logged at error level (fail open).

## Issuance outbox

`DRAFT -> ATTESTED -> SUBMITTED -> COMMITTED | FAILED` in `issuance_outbox`. The PDF (with QR) is rendered and hashed first; `diplomas_offchain` (PENDING), `pdf_blobs`, the `graduates` upsert and the DRAFT row are written in one transaction, then the oracle is asked for an `ISSUE` attestation, the transaction is submitted with the attestation in the transient map and the call waits for the VALID commit before the row becomes COMMITTED and the diploma ACTIVE. Rejections (chaincode `E_*`) mark the row FAILED, delete the PDF blob and, for a first issuance, the holder row. Pending rows are never visible to students, share links or PDF download.

The reconciler runs 5 seconds after start and then every `RECONCILE_INTERVAL`. For every in-flight row older than `OUTBOX_STUCK_AFTER` it asks the ledger first (`ReadDiploma`): a diploma present with the expected hash becomes COMMITTED. Otherwise it resumes (re-attests a DRAFT row, re-submits an ATTESTED or SUBMITTED row, replacing a stale attestation once), and after 15 minutes without success it marks the row FAILED. Tested with an oracle outage, a crash after ledger commit, a stale stored attestation and give-up.

## Known limits and honest caveats

- The Gateway client is compile-checked only. Assumptions to confirm during integration: transaction names `GetDiplomaHistory`, `ReadAuditAnchors`, `ReadOracleKeys`, `PurgeHolder`, `AnchorAuditLog`; error codes surfacing in the endorsement error text; a gateway peer that can discover Regulator endorsers.
- The chaincode has no "list issuers" transaction. `GET /admin/issuers` and `/admin/oracle-keys` query only MSPs in `KNOWN_ISSUER_MSPS` (plus ones registered through this process).
- A transaction that is endorsed but commits after the 15-minute give-up window could exist on the ledger while the row is FAILED; the next reconcile does not revisit FAILED rows. Unlikely, not impossible.
- A replace overwrites the `graduates` row with the corrected claims when the draft is created; if the replacement then fails, the old diploma keeps its old PDF but the holder view shows the corrected name until a retry succeeds.
- Revoke commits on the ledger before updating PostgreSQL. If the second step fails, repeating the call heals it (the ledger answers `E_INVALID_STATE`, the backend reads the status and syncs). There is no background sync of statuses changed outside the backend.
- The audit log grows with every public verification (including `NOT_FOUND`). Rate limiting is per client address in process memory (a token bucket), so it does not coordinate between instances and does not stop a distributed flood. Behind a proxy set `TRUST_PROXY=1` only if the proxy overwrites `X-Forwarded-For`.
- Single-instance assumption: the reconciler, anchor job and challenge book are in-process. Outstanding verification challenges are lost on restart (harmless, the verification just fails closed to `INCONCLUSIVE`).
- The audit hash chain detects modification and truncation relative to on-chain anchors only up to the last anchor; entries after it are protected by the append-only trigger and nothing else. The database owner can disable the triggers; run the backend with a non-owner role (see `migrations/README.md`).
- PDFs use the built-in PDF fonts: characters outside Latin-1 are printed as `?`. The PDF layout is a prototype, not a designed certificate.
- Share tokens are 256-bit random values returned once; only SHA-256 is stored. Anyone holding a link can view the PDF and verification result until it expires or is revoked.
- Erasure removes the PDF, the holder row and share tokens in PostgreSQL asks the chaincode to purge the holder's private entries (the chaincode follows the replacement chain), and asks the oracle to delete its stored NIM binding for every diploma of that holder (the oracle endpoint is an extension not yet listed in `contracts/oracle.openapi.yaml`). If the oracle call fails (unreachable, 5xx), the request is marked `FAILED`, the off-chain rows are kept and the API returns an error; retrying the same call repeats the idempotent steps. A holder's diplomas still in `PENDING` status are not listed for the oracle step (the off-chain erase refuses while an issuance is in flight). It does not delete the Keycloak user, and the ledger record (hash, status, ids, version) stays by design. The optional `reason` text is stored in `erasure_requests`: it is limited to 200 characters and must not contain personal data.
- Logs carry the route pattern, status, duration and a request id; never paths with tokens, query strings, headers, bodies or client addresses.
- No formal security analysis. Do not describe this as proven secure.
