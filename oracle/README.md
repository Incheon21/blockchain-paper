# oracle

The academic-status oracle. It sits between the backend and an institution's SIAKAD, asks SIAKAD what its records say, and returns a signed attestation (format: `contracts/attestation-v2.md`, implemented by the `attestation/` module). The chaincode and the backend verify that signature; neither talks to SIAKAD.

Status: a prototype with unit and integration tests against a mock SIAKAD (`siakad-mock/`). It has not been run against a real student system and has no formal security analysis. Dev signing keys are generated on first run; production key management (HSM, rotation, on-chain registration workflow) is not implemented.

API contract: `contracts/oracle.openapi.yaml`.

## What it does

`POST /attest` (Bearer `ORACLE_API_KEY`):

| Purpose | Behavior |
|---|---|
| `ISSUE` | Validates the request, normalizes the submitted claims (NFC, trim), asks SIAKAD, and signs `GRADUATED` only if SIAKAD status is `GRADUATED` and all five claims match (name case-insensitive only, everything else exact; the NIM must be 1-32 ASCII letters or digits, otherwise `400`). Wrong status gives signed `NOT_GRADUATED` (hint `NOT_YET_GRADUATED`), claim mismatch gives signed `NOT_GRADUATED` (hint `CLAIMS_MISMATCH`), unknown NIM gives signed `NO_RECORD` (hint `UNKNOWN_STUDENT`). On `GRADUATED` it stores `(issuerMSP, diplomaId) -> {NIM, holderRef}`. Every ISSUE attestation carries `holderRef = hex(HMAC(ORACLE_HOLDER_KEY, NIM))` and `claimsDigest = hex(HMAC(ORACLE_CLAIMS_KEY, canonicalClaims))` (the attestation format requires both on any ISSUE payload). |
| `VERIFY` | No claims. Looks up `diplomaId` in the store and re-asks SIAKAD about the stored NIM: `GRADUATED` if still graduated, `NOT_GRADUATED` if the status changed, `NO_RECORD` if the student is gone, the diploma ID was never issued here, or it was issued by a different issuer MSP. Payload carries no holder fields. |

The `reason` field of the response is an unsigned hint for the registrar UI; it is never in the signed payload and must not be trusted. It also does not say which claim field differed.

Errors: `401` bad or missing key, `400` invalid request (unknown issuer, malformed field, claims on VERIFY, missing claims on ISSUE, unknown JSON fields), `409` the `diplomaId` is already bound to a different holder or issuer (see Deviations), `413` body too large, `503` SIAKAD unreachable, timing out, returning 5xx or a malformed answer, rejecting the oracle's key, or answering about a different NIM. The backend maps `503` to `INCONCLUSIVE`. An outage is never signed as "not graduated".

`DELETE /holders/{issuerMSP}/{diplomaId}` (Bearer `ORACLE_API_KEY`) erases the oracle's stored binding for that issuer and diploma (right to erasure). Both path values must match `^[A-Za-z0-9_-]{1,128}$` (`400` otherwise). It is idempotent: `204` whether or not a binding existed, and `204` for an issuer the oracle does not know. Afterwards `VERIFY` for that diploma answers `NO_RECORD`, and the same diploma ID can be bound again. The backend calls it from its erasure flow. This endpoint is an extension that `contracts/oracle.openapi.yaml` does not list yet.

Other endpoints (no auth): `GET /healthz`, `GET /keys` (`[{keyId, publicKey}]`, base64 Ed25519; the Regulator registers this on-chain out of band).

Attestations are valid for `ORACLE_ATTESTATION_TTL` (default 2 minutes, max 4 minutes because the chaincode's `MaxAge` is 5 minutes).

## Configuration

Copy `.env.example`. All values below are dev-only defaults.

| Env var | Default | Meaning |
|---|---|---|
| `ORACLE_ADDR` | `:8090` | listen address |
| `ORACLE_API_KEY` | required | bearer token the backend sends (constant-time compared) |
| `ORACLE_HOLDER_KEY` | required, >= 16 bytes | HMAC key for `holderRef`; also derives the store encryption key |
| `ORACLE_CLAIMS_KEY` | required, >= 16 bytes, differs from holder key | HMAC key for `claimsDigest` |
| `ORACLE_KEY_ID` | `oracle-key-1` | key ID in envelope and payload |
| `ORACLE_ED25519_SEED` | empty | base64 32-byte seed; overrides the key file |
| `ORACLE_DATA_DIR` | `<user config dir>/diploma-oracle` | directory for key file and store, deliberately outside the repo |
| `ORACLE_KEY_FILE` | `$ORACLE_DATA_DIR/oracle-ed25519.key` | generated with mode 0600 on first run if absent |
| `ORACLE_STORE_FILE` | `$ORACLE_DATA_DIR/diplomas.json` | (issuerMSP, diplomaId) -> holder bindings |
| `ORACLE_ATTESTATION_TTL` | `2m` | attestation validity (max `4m`) |
| `ORACLE_MAX_BODY_BYTES` | `16384` | request size limit |
| `ORACLE_ISSUERS` | `ITBMSP,UnivBMSP` | issuer MSPs the oracle signs for (one key, one signer per MSP) |
| `SIAKAD_URL` | required unless per-issuer URLs set | default SIAKAD base URL |
| `SIAKAD_URL_<UPPERCASE MSP>` | none | per-issuer override, for example `SIAKAD_URL_UNIVBMSP` |
| `SIAKAD_API_KEY` | required | sent as `X-API-Key` |
| `SIAKAD_TIMEOUT` | `5s` | per-request timeout |

## Run

```sh
# terminal 1: mock SIAKAD
cd siakad-mock && SIAKAD_API_KEY=dev-siakad-key go run ./cmd/siakad-mock
# terminal 2: oracle
cd oracle
export ORACLE_API_KEY=dev-oracle-key ORACLE_HOLDER_KEY=dev-holder-hmac-key ORACLE_CLAIMS_KEY=dev-claims-hmac-key
export SIAKAD_URL=http://localhost:8091 SIAKAD_API_KEY=dev-siakad-key
go run ./cmd/oracle
```

Docker (build context is the repository root, because the module resolves `../attestation`):

```sh
docker build -f oracle/Dockerfile -t diploma-oracle .
docker run --rm -p 8090:8090 -v oracle-data:/data --env-file oracle/.env diploma-oracle
```

The image is distroless and runs as `nonroot` (uid 65532); `/data` ships owned by that user, so a fresh named volume is writable. `oracle -healthcheck` does one GET to `/healthz` on `ORACLE_ADDR` and exits 0 or 1; the Dockerfile and compose files use it as the container healthcheck.

## curl walkthrough

```sh
H='Authorization: Bearer dev-oracle-key'
D=$(printf 'a%.0s' $(seq 64))   # documentDigest: 64 lowercase hex chars
C=$(printf 'c%.0s' $(seq 64))   # challenge: 64 lowercase hex chars; use a fresh random one per request

curl localhost:8090/keys

# ISSUE for a genuine graduate -> GRADUATED
curl -s -X POST localhost:8090/attest -H "$H" -d '{
  "purpose":"ISSUE","issuerMSP":"ITBMSP","diplomaId":"diploma-001","documentDigest":"'$D'","challenge":"'$C'",
  "claims":{"name":"Budi Santoso","nim":"13520001","program":"Teknik Informatika","graduationDate":"2024-07-20","certificateNumber":"ITB/2024/IJZ/000101"}}'

# Altered printed name -> NOT_GRADUATED, reason CLAIMS_MISMATCH (SIAKAD says "Rizky")
curl -s -X POST localhost:8090/attest -H "$H" -d '{
  "purpose":"ISSUE","issuerMSP":"ITBMSP","diplomaId":"diploma-002","documentDigest":"'$D'","challenge":"'$C'",
  "claims":{"name":"Rizki Pratama","nim":"13518005","program":"Teknik Sipil","graduationDate":"2023-03-18","certificateNumber":"ITB/2023/IJZ/000055"}}'

# VERIFY later (no claims) -> GRADUATED
curl -s -X POST localhost:8090/attest -H "$H" -d '{"purpose":"VERIFY","issuerMSP":"ITBMSP","diplomaId":"diploma-001","documentDigest":"'$D'","challenge":"'$C'"}'

# Annul the degree in SIAKAD, VERIFY again -> NOT_GRADUATED
curl -X PUT -H 'X-API-Key: dev-siakad-key' -d '{"status":"WITHDRAWN"}' localhost:8091/admin/students/13520001/status
curl -s -X POST localhost:8090/attest -H "$H" -d '{"purpose":"VERIFY","issuerMSP":"ITBMSP","diplomaId":"diploma-001","documentDigest":"'$D'","challenge":"'$C'"}'

# Inspect the signed payload (contains no name, NIM, program, or date)
... | jq -r .envelope.payload | base64 -d | jq
```

Stop siakad-mock and repeat a request to see `503`.

## Design notes and limits

- **Privacy.** The signed payload holds only pseudonyms (`holderRef`, `claimsDigest`), digests, status, challenge and times. The service logs route, status code, issuer MSP, purpose, outcome and duration; never NIM, names, claims, diploma IDs, or request bodies. Error messages never echo input. `holderRef` is deterministic per NIM, so anyone who learns `ORACLE_HOLDER_KEY` and has a list of NIMs can recompute it; guard that key like the signing key.
- **Store.** `(issuerMSP, diplomaId) -> {NIM, holderRef}` is kept in a small JSON file (atomic write, mode 0600, format `{"version":2,"records":{...}}`). Records are keyed by issuer and diploma ID together (length-prefixed key), so one issuer cannot reserve an ID against another. The NIM is encrypted with AES-256-GCM under a key derived from `ORACLE_HOLDER_KEY`, with the issuer MSP, diploma ID and holderRef as associated data (each length-prefixed), so the file alone does not reveal NIMs and editing any of those fields, or moving a record to another key, makes decryption fail (`VERIFY` then returns `500`, not `NO_RECORD`). Rotating `ORACLE_HOLDER_KEY` makes the file unreadable and changes every `holderRef`. `store.Delete` backs the erasure endpoint. It is not designed for high concurrency, replication or backup. **Migration:** a file in the old format (keyed by diploma ID alone) is decrypted and rewritten in the new format on first start; if any record cannot be decrypted the oracle refuses to start and leaves the file untouched, and the documented recovery is to delete the store file (all bindings are lost, so earlier diplomas verify as `NO_RECORD` until reissued). A deleted binding also stays in older copies of the file and in backups; the endpoint does not recall those.
- **Challenge replay** is the chaincode's job (it stores used challenges); the oracle does not remember challenges.
- **Claim comparison.** NFC, trim, then exact match, except name which is compared lower-cased (case-insensitive only, not Unicode simple folding: the Kelvin sign U+212A and long s U+017F do not match ASCII `k` and `s`, and neither do the dotted and dotless i). `Matches` must be given the claims as submitted, because NFC would already turn the Kelvin sign into `K`. Inner whitespace is not collapsed, so `Budi  Santoso` (two spaces) fails closed with `NOT_GRADUATED`.
- **VERIFY checks status only.** It does not re-compare name or certificate number against what was issued, so a later legitimate name correction in SIAKAD does not invalidate diplomas. It also means silent edits to those fields in SIAKAD are not detected here.
- **Trust.** A signature shows the oracle said so. If SIAKAD or the oracle's keys are compromised, the attestation is wrong and the verifier cannot tell.
- The oracle is a single point of failure for issuance and verification; there is no HA, rate limiting, or mTLS in this prototype (API key only).

## Check

```sh
gofmt -l . && go vet ./... && go test -race ./...
```

`service/integration_test.go` runs the oracle against `siakad-mock` in-process with `httptest` and verifies every envelope with `attestation.Verifier`.
