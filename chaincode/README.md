# Diploma registry smart contract

Chaincode `diploma-registry` (Go, `fabric-contract-api-go` v2), run as Chaincode-as-a-Service. The normative API is `contracts/chaincode-api.md`; this file describes what the code does and what its tests do and do not show.

Layout:

- `registry/contract.go`: issue, revoke, replace, read, verify, history.
- `registry/issuer.go`, `registry/oraclekeys.go`: issuer governance and the oracle key registry.
- `registry/attest.go`: attestation verification inside the chaincode.
- `registry/holders.go`: holder pseudonyms in private data, and `PurgeHolder`.
- `registry/audit.go`, `registry/events.go`, `registry/errors.go`, `registry/models.go`.
- `main.go`: starts the chaincode, normally or as an external server (below).
- `collections_config.json`, `Dockerfile`, `ccaas/`: deployment inputs for the network.

The chaincode imports the sibling `attestation` module (`require ... v0.0.0` plus `replace => ../attestation`), so builds need the repository layout, and the Docker build context is the repository root.

## Transactions

| Transaction | Args (transient) | Caller | Behavior |
| --- | --- | --- | --- |
| `RegisterIssuer` | `mspId` | `RegulatorMSP`, `role=governanceAdmin` | Create an enabled issuer; event `IssuerChanged` |
| `SetIssuerEnabled` | `mspId, enabled` | same | Toggle new issuance; existing diplomas untouched; event `IssuerChanged` |
| `ReadIssuer` | `mspId` | any | Issuer record, else `E_ISSUER_UNKNOWN` |
| `RegisterOracleKey` | `issuerMSP, keyId, publicKeyB64` | `RegulatorMSP` governanceAdmin | Issuer must exist; 32-byte Ed25519 key, standard base64; key ID unique per issuer; event `OracleKeyChanged` |
| `RevokeOracleKey` | `issuerMSP, keyId` | same | Sets `revokedAt` to the tx time. A revoked key never verifies, even for attestations it signed earlier |
| `ReadOracleKeys` | `issuerMSP` | any | All keys of the issuer (revoked ones included, with `revokedAt`), ordered by key ID |
| `IssueDiploma` | `diplomaId, documentHash` (`attestation`) | enabled issuer, `role=registrar` | Verifies the ISSUE attestation, checks holder uniqueness, creates `ACTIVE` `version=1`, sets the state-based policy, event `DiplomaIssued` |
| `RevokeDiploma` | `diplomaId, reasonCode` | own issuer, `role=issuerAdmin` | `ACTIVE` to `REVOKED`; frees the holder slot; allowed while the issuer is disabled; event `DiplomaRevoked` |
| `ReplaceDiploma` | `oldId, newId, newHash, reasonCode` (`attestation`) | enabled issuer, `role=issuerAdmin` | Old `SUPERSEDED`, new `ACTIVE` with `version = old+1`; the new attestation's holder must equal the old holder; event `DiplomaReplaced` only |
| `ReadDiploma` | `issuerMSP, diplomaId` | any | Record or `E_NOT_FOUND` |
| `VerifyDiploma` | `issuerMSP, diplomaId, candidateHash` | any | Separate facts (`found, documentMatch, status, issuerRegistered, issuerEnabled, replacedBy, version`); no combined "valid" field |
| `GetDiplomaHistory` | `issuerMSP, diplomaId` | any | `[{txId, timestamp, status, version, isDelete}]` from `GetHistoryForKey`; `E_NOT_FOUND` when empty |
| `AnchorAuditLog` | `headHash, count` | `RegulatorMSP` governanceAdmin | Append-only record numbered from 1; event `AuditAnchored` |
| `ReadAuditAnchors` | | any | All anchors in order |
| `PurgeHolder` | `diplomaId` | Regulator governanceAdmin, or own `issuerAdmin` | `PurgePrivateData` for the holder entries of that diploma; the diploma record is untouched; no event |

Reason codes: `ADMIN_ERROR`, `FRAUD_CONFIRMED`, `DOCUMENT_REISSUED`. There is no unrevoke, delete, or hash edit.

The attestation envelope goes in the transient map under the key `attestation` (the JSON envelope, raw bytes). Transient data is not part of the transaction on the ledger. The caller's MSP ID and role come from the authenticated identity, never from arguments.

### Errors

Every transaction error message starts with a stable code and `": "`. `E_UNAUTHORIZED`, `E_ISSUER_DISABLED`, `E_ISSUER_UNKNOWN`, `E_BAD_ARGUMENT`, `E_EXISTS`, `E_NOT_FOUND`, `E_INVALID_STATE`, `E_HOLDER_HAS_ACTIVE`, and `E_ATTESTATION_<OUTCOME>`, where `<OUTCOME>` is one of the `attestation` evidence statuses (`MALFORMED`, `UNKNOWN_KEY`, `BAD_SIGNATURE`, `PURPOSE_MISMATCH`, `BINDING_MISMATCH`, `CHALLENGE_MISMATCH`, `EXPIRED`, `STALE`, `NOT_YET_VALID`) or a chaincode-specific one: `MISSING` (no transient entry), `NOT_GRADUATED`, `NO_RECORD`, `CHALLENGE_REUSED`, `HOLDER_MISMATCH` (replacement for a different person). Ledger or peer faults return `E_INTERNAL`, which is not a stable client-facing code. `registry.CodeOf(err)` returns the code for Go callers.

## How an issuance is checked

1. Caller must be a `registrar` of a registered, enabled issuer. The diploma ID must be free.
2. The chaincode loads the issuer's registered, non-revoked oracle keys from the ledger and verifies the attestation with `attestation.Verifier`. The verifier's clock is the transaction timestamp, so every endorser reaches the same verdict. No code in `registry` calls `time.Now`, a random source, the network or the filesystem (`TestContractSourceHasNoNondeterminism` greps for it). The freshness rule is `observedAt <= txTime + 1m`, `txTime < expiresAt`, `txTime - observedAt <= 5m`.
3. The attestation must be `ISSUE`-purpose and bound to the caller's MSP, the diploma ID and the document hash, and must say `GRADUATED`.
4. The challenge must not have been stored before (`challenge~<challenge>` -> tx ID). It is stored only if the whole transaction succeeds.
5. The holder pseudonym (`holderRef`) must not map to an `ACTIVE` diploma in the issuer's collection.
6. The record is written with `attestationDigest` (SHA-256 of the exact signed payload bytes), the state-based policy is set, and the holder entries are written to private data.

The chaincode did not choose the challenge, so it reads the claimed value out of the envelope (`attestation.PeekChallenge`) to build the request; `Verify` then authenticates the payload. That the oracle answered a challenge the backend generated for this request is therefore the backend's check. The chaincode only guarantees a challenge is used once.

## Endorsement (D2)

Chaincode-level policy, set at deploy time with the lifecycle commands (also in `ccaas/endorsement-policy.txt`):

```
AND('RegulatorMSP.peer', OR('ITBMSP.peer', 'UnivBMSP.peer'))
```

Every diploma key also gets a state-based policy `AND(<issuerMSP>.peer, RegulatorMSP.peer)` when it is created, which then governs later revoke and replace writes. The policy is set once; revoke does not touch it. Consequences to know:

- Governance transactions (issuers, oracle keys, audit anchors) are endorsed by the Regulator plus one issuer peer, because that is the chaincode-level policy. There is no Regulator-only policy for them.
- Both endorsers run the full attestation check and the holder check, so a registrar cannot get a forged attestation past the Regulator's peer.
- Every write needs the Regulator's peer. If it is down, writes stop; reads still work.
- Key-level policies cover public state only. Private data writes (including `PurgePrivateData`) to a collection are governed by that collection's own `endorsementPolicy` in `collections_config.json`: `AND('<issuerMSP>.peer', 'RegulatorMSP.peer')` (see Private data). Without it, the chaincode-level policy would let the Regulator plus any other issuer's peer endorse a write into `holders_ITBMSP`.

## Private data (D7)

`collections_config.json` defines `holders_ITBMSP` (members ITB and Regulator) and `holders_UnivBMSP` (UnivB and Regulator), `blockToLive: 0`, member-only read and write, and a collection-level `endorsementPolicy` (signature policy) that requires both the issuer's peer and the Regulator's peer: `holders_ITBMSP` needs `AND('ITBMSP.peer','RegulatorMSP.peer')`, `holders_UnivBMSP` needs `AND('UnivBMSP.peer','RegulatorMSP.peer')`. Fabric applies the collection policy to every write or purge in that collection, in addition to the chaincode-level policy, so a `PurgeHolder` that touches `holders_ITBMSP` has to be endorsed by an ITB peer and a Regulator peer (a Regulator purge that spans several issuers needs peers of each of them). `TestCollectionsConfig` checks the file's policies and members; no real peer enforces them here. The collection name is `holders_<issuerMSP>`, so registering a new issuer needs a new collection definition (and a chaincode definition update) before it can issue; otherwise `IssueDiploma` fails at the peer.

Entries: `holder~<holderRef>` -> active diploma ID, and `byDiploma~<diplomaId>` -> `holderRef`. Revoke deletes the `holder~` entry and keeps `byDiploma~`. Replace points `holder~` at the new diploma and adds `byDiploma~<newId>`. `PurgeHolder` follows the public `replaces` / `replacedBy` links of the diploma in both directions (at most 1000 hops each way, loop-safe, deterministic order) and purges the `byDiploma~` entry of every diploma in that chain plus the `holder~` slot they point through, so a diploma that was replaced does not leave its pseudonym behind (the Regulator's call applies to every issuer that has a record with that ID, because the contract takes only the diploma ID).

What this does and does not give:

- `holderRef` is `HMAC(oracle key, NIM)`, computed by the oracle; the registrar cannot compute or pick it. It never appears in public state, events, or return values (`TestNoPersonalDataInPublicWriteSetOrEvents`). Members of a collection can read it; peers outside the collection keep only hashes of keys and values.
- NIM space is small. Anyone who holds the oracle's HMAC key can recover NIMs by enumeration, and the hashes on non-member peers are only as good as that secret. Do not call it anonymous.
- After `PurgeHolder`, the holder can get a new ACTIVE diploma while the purged one is still ACTIVE (the uniqueness slot is gone), and the purged diploma can no longer be replaced because its holder cannot be checked. Revoke is still possible. Purging removes values from member peers' private state; hashes in blocks, off-ledger backups, and copies made by collection members earlier are not recalled.
- Retention duties may limit erasure of academic records. That is a policy decision outside this code.

## Events

One event per transaction, JSON, no personal data: `IssuerChanged{mspId,enabled}`, `OracleKeyChanged{issuerMSP,keyId,revoked}`, `DiplomaIssued{issuerMSP,diplomaId,version}`, `DiplomaRevoked{issuerMSP,diplomaId,reasonCode}`, `DiplomaReplaced{issuerMSP,oldId,newId,version}`, `AuditAnchored{seq,headHash,count}`.

## Ledger key layout (public state)

Composite keys: `diploma(issuer, id)`, `issuer(msp)`, `oraclekey(issuer, keyId)`, `challenge(challenge)`, `anchor(<10-digit seq>)`, `anchorseq()` (counter). These are implementation details; clients use transactions.

## Chaincode-as-a-Service

`main.go` runs `shim.ChaincodeServer` when both `CHAINCODE_SERVER_ADDRESS` and `CHAINCODE_ID` are set (setting only one is a fatal error), otherwise the classic `Start()`. TLS: on by default; give `CHAINCODE_TLS_KEY_FILE` and `CHAINCODE_TLS_CERT_FILE` (and `CHAINCODE_CLIENT_CA_CERT_FILE` to require the peer's client certificate), or set `CHAINCODE_TLS_DISABLED=true` for a local test. With nothing configured it refuses to start rather than silently running without TLS.

- `Dockerfile`: build from the repository root: `docker build -f chaincode/Dockerfile -t diploma-registry-cc:dev .` (multi-stage; Go 1.26 to match `go.mod`; distroless non-root runtime, port 9999).
- `ccaas/package.sh <outdir>`: builds the `diploma-registry.tar.gz` package for `peer lifecycle chaincode install` from `ccaas/connection.json.tmpl` and `ccaas/metadata.json`. Set `CC_ADDRESS` (the host:port the peer dials) and, for TLS, `CC_TLS_REQUIRED`, `CC_CLIENT_AUTH_REQUIRED`, `CC_CLIENT_KEY`, `CC_CLIENT_CERT`, `CC_ROOT_CERT`. The package ID that `queryinstalled` returns goes into `CHAINCODE_ID` of the container.
- Use `--collections-config chaincode/collections_config.json` and the signature policy above when approving and committing the definition. Use `--init-required=false` (there is no `Init`).

Verified here: the exact `go build` command from the Dockerfile succeeds on a copy containing only `attestation/` and `chaincode/`; the resulting binary listens in CCaaS mode with `CHAINCODE_TLS_DISABLED=true` and refuses to start with only one of the two variables or with no TLS settings; `ccaas/package.sh` produces a package with the expected files. Not verified: a complete `docker build` (the attempt reached the compile step and was killed with exit 137, most likely the Docker VM running out of memory, then the daemon went away) and any connection to a Fabric peer. The build context is the whole repository, so add a root `.dockerignore` (for example excluding `frontend/node_modules`) or the context upload will be slow.

## Check locally

```sh
make check   # from the repository root: gofmt, go vet, go test for chaincode and attestation
```

Unit tests use an in-memory stub that supports the transient map, private data, state-based policies, events, key history, and range queries, and that fails a test if the chaincode reads a key it wrote earlier in the same transaction (Fabric returns committed state only). They cover every reject path (forged signature, unknown and revoked keys, v1-context signature, expiry and staleness against the transaction timestamp, wrong purpose, binding mismatch, not graduated, challenge reuse, second ACTIVE diploma for a holder, replacement for another holder, wrong role or MSP), the lifecycle, key registry, history, anchors, purge, events, and the absence of personal data in public write sets.

What the unit tests do not prove:

- No real endorsement: the state-based and chaincode-level policies are set up and checked for content, but nothing enforces them. A policy mistake would only show on a network.
- No MVCC or concurrency. Two transactions that use the same challenge, claim the same holder slot, or race an issuer disable rely on Fabric's read-set validation (and, for private data, on hashed read versions) to reject one of them. That reasoning is from the Fabric architecture, not tested here.
- Atomicity of replace and failed transactions comes from Fabric discarding a failed write set; the stub applies writes immediately. The tests assert that rejected calls change nothing, which is stricter than Fabric requires.
- Private data dissemination, collection membership, `memberOnlyRead/Write`, `PurgePrivateData` semantics on a real peer, and `GetHistoryForKey` configuration are not exercised.
- The transaction timestamp is client-supplied. A client can pick a timestamp inside an old attestation's window; single-use challenges and the oracle's validity period bound this but do not remove it.
- Nothing here shows the attestation is true: the oracle's signature is trusted as registered. A compromised registrar plus a compromised oracle key is not detectable (see `attestation/README.md`).

## Calling the contract

These are payload examples for after deployment, not a demo. Digests are placeholders.

```json
{"function":"RegisterOracleKey","Args":["ITBMSP","key-2026-1","<base64 32-byte public key>"]}
{"function":"IssueDiploma","Args":["diploma-001","aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"],"transient":{"attestation":"<envelope JSON bytes>"}}
{"function":"ReplaceDiploma","Args":["diploma-001","diploma-002","bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","DOCUMENT_REISSUED"],"transient":{"attestation":"<envelope JSON bytes>"}}
{"function":"VerifyDiploma","Args":["ITBMSP","diploma-001","aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]}
```

Submit writes and wait for valid commit; evaluate reads, `VerifyDiploma`, `GetDiplomaHistory`, `ReadOracleKeys` and `ReadAuditAnchors`. Generate opaque random diploma IDs outside the chaincode; it checks the format (1 to 128 ASCII letters, digits, underscores, hyphens) but cannot tell a random ID from a student number. Never pass student details or PDF bytes to these functions.
