# University diploma registry: smart contract design

Status: design plus implementation notes. The chaincode, attestation module, oracle and backend are implemented, unit-tested and have run on a local Fabric 2.5.9 network started as native processes (see README.md). Assumption: a small consortium of issuing universities and an independent regulator. These are proposed roles, not claims about actual institutional participation. The interfaces are summarized in [README.md](../README.md#9-referensi-antarmuka), with the REST specs in [`docs/api/`](api/); this document explains the reasoning and the evaluation plan.

What exists today: `smart-contract/registry` implements the issuer registry, the oracle key registry, issuance with on-chain attestation verification, revocation, atomic replacement, reads, a separated `RegistryVerification` result, history, audit anchors, private-data holder tracking and erasure, with unit tests on an in-memory stub. Events and endorsement policies have been observed on the native network but have no automated test. `RegulatorMSP` is a bootstrap constant. See [README.md](../README.md#9-referensi-antarmuka) for the implemented API.

## 1. Platform decision and research scope

Use **Hyperledger Fabric** for the prototype. Fabric is the specific platform; “Hyperledger” alone is not a smart contract runtime. The contract is Go chaincode, deployed as Chaincode-as-a-Service. The backend is Go and talks to the network only through the Fabric Gateway client API. Go is a choice, not a requirement; Fabric also supports Node.js and Java chaincode [1].

The justification is shared governance: separate organizations maintain ledger copies and endorse registry changes. If the final deployment has only one controlling organization, compare this design against a conventional database with signed diplomas and an audit log. Merely running several nodes under one administrator does not establish independent trust.

Research question: can a permissioned consortium enforce issuer authority, detect changes to issued diploma files, check graduation against the issuer's academic system both at issuance and at verification, and maintain auditable revocation and replacement, at acceptable latency and throughput?

Scope: document integrity, registry status and a signed statement of academic status. The ledger cannot independently prove that someone graduated. That evidence comes from an oracle in front of the institution's academic system (SIAKAD), so the claim is only as strong as that system and the separation of duties around the oracle key. Verification through a website also trusts that website and its gateway; it is not permissionless public verification. The scope is digital PDFs: a scan of a paper diploma will not match the recorded hash.

## 2. Prototype architecture

- `ITBMSP` and `UnivBMSP`: issuing organizations. UnivB is a second issuer used to show that adding an institution needs no chaincode change.
- `RegulatorMSP`: manages the issuer and oracle-key registries and co-endorses every issuer write.
- One shared channel, `diplomas`, and one chaincode package, `diploma-registry`.
- One peer and one Fabric CA per organization, CouchDB as state database, and a three-node Raft ordering service with one orderer per organization. TLS on every connection.
- Application roles are CA-issued certificate attributes. One Fabric identity per role is held by the backend; Keycloak users are mapped onto them.
- **Backend** (Go): validates Keycloak OIDC JWTs, picks the Fabric identity from the user's role and `msp` claim, submits writes, waits for a valid commit and evaluates reads [2]. PostgreSQL holds off-chain data: graduate records, PDFs, the issuance outbox, share tokens and the verification audit log.
- **Oracle** (Go, separate service): answers attestation requests after querying SIAKAD over REST. The chaincode never calls it.
- **SIAKAD**: the institution's academic system behind a small REST contract (`docs/api/siakad.openapi.yaml`). The prototype uses a mock.
- **Frontend** (React + TypeScript): hashes the PDF in the browser and shows verdicts in plain language.
- Students receive a PDF and a QR link. Employers use the verification website and need no Fabric identity.

Use Fabric's sample test network as a reference, not as a production blueprint [3]. Versions are pinned in `network/.env`; record them with the experiment results.

## 3. On-chain data

Keys use Fabric composite keys to avoid ambiguous concatenation.

| Record | Fields |
|---|---|
| Issuer, keyed by MSP ID | `mspId`, `enabled`, `registeredAt`, `updatedAt` |
| Oracle key, keyed by issuer MSP + key ID | `issuerMSP`, `keyId`, `publicKey`, `registeredAt`, optional `revokedAt` |
| Diploma, keyed by issuer MSP + opaque ID | `schemaVersion`, `diplomaId`, `issuerMSP`, `documentHash`, `status`, `version`, `issuedAt`, `updatedAt`, `issuedTxId`, `lastTxId`, `attestationDigest`, optional `replaces`, `replacedBy`, `reasonCode` |
| Used challenge | `challenge~<challenge>` with the transaction ID, for replay protection |
| Audit anchor | head hash and count of the off-chain verification log |
| Holder entries (private data) | `holder~<holderRef>` to the active diploma ID, and `byDiploma~<id>` to `holderRef`, in the collection `holders_<issuerMSP>` |

`diplomaId` is derived by the backend from the printed certificate number (`ITB/2024/IJZ/000101` becomes `ITB-2024-IJZ-000101`; a replacement adds `-v2`). It is never the student number, but sequential numbers can be guessed. `documentHash` is a lowercase 64-character hexadecimal SHA-256 digest of the **final delivered PDF bytes**. Hash after adding QR codes and signatures; do not modify the PDF afterward. Identical-looking regenerated PDFs may have different bytes and fail this exact-file comparison.

`holderRef` is an HMAC of the student number computed by the oracle with a key the registrar does not hold. It exists only in the attestation (sent in the transient map) and in private data, never in a public key, transaction argument, event or record. Only the issuer and the Regulator hold the collection; other issuers see hashes and IDs only. `PurgeHolder` removes the entries along the whole replacement chain.

Do not put names, student IDs, dates of birth, grades, PDF URLs or free-text revocation reasons in ledger keys, transaction arguments, events or records. Ordinary transaction arguments may remain in blockchain history even when omitted from world state. Hashes and identifiers can still permit correlation, and the Regulator can link a holder across issuers through `holderRef`; this design does not claim anonymity. A hash alone is inadequate protection for predictable structured personal data; Fabric documents client-generated salt and transient input for private data [4].

Dates come from the transaction timestamp, serialized in UTC. A transaction timestamp is client-supplied proposal metadata, not an independent trusted time authority; it also bounds how strictly attestation freshness can be enforced. An academic award date belongs in the off-chain document.

## 4. Identity and authorization

Derive the caller's MSP ID and role from its authenticated Fabric identity. Never authorize using a caller-supplied `issuerMSP` or `role` string. Roles (`governanceAdmin`, `registrar`, `issuerAdmin`, `reader`) are custom CA-issued certificate attributes [5], separate from Fabric's infrastructure admin role.

| Actor | Allowed operations |
|---|---|
| Regulator identity with `governanceAdmin` | Register and enable/disable issuers; register and revoke oracle keys; anchor the audit log; purge holder entries |
| Issuer identity with `registrar` | Issue diplomas for its own enabled MSP |
| Issuer identity with `issuerAdmin` | Revoke or replace its own diplomas (revocation stays possible when issuance is disabled); purge its own holder entries |
| Authorized reader / backend | Read minimal diploma status, compare hashes, read oracle keys and history |
| Student, employer | Use the backend verification service; no write authority |

Bootstrap governance by configuring the Regulator MSP ID in reviewed chaincode code. Never expose a “first caller becomes admin” initializer. Registration is create-only; a separate operation changes issuer status.

Endorsement:

```text
Chaincode:   AND('RegulatorMSP.peer', OR('ITBMSP.peer', 'UnivBMSP.peer'))
Diploma key: AND(<issuer>.peer, 'RegulatorMSP.peer')   (state-based, set when the key is created)
Collection:  AND(<issuer>.peer, 'RegulatorMSP.peer')   (per holders_<MSP> collection)
```

The Regulator must endorse every write, so it can prevent a bad transaction rather than only detect it later [6]. The cost is write availability: if the Regulator's peer is down, no write commits, while reads continue. Raft with three orderers protects ordering availability only. Before a diploma key exists the chaincode-level policy applies, which is why the chaincode itself checks that the caller's MSP is the issuer. Governance transactions are endorsed by the Regulator plus one issuer peer. Peer endorsement validates execution of contract rules; it is not a human academic approval. Human approval must be enforced by a separate workflow if required.

A new issuer needs a `holders_<MSP>` collection and an updated chaincode definition in addition to registry entries. Setting a key-level policy alone does not enforce issuer participation at initial creation [6].

## 5. Contract interface

Arguments, transient fields, events and error codes are listed in [README.md](../README.md#transaksi-smart-contract). Summary:

| Operation | Rules and effect |
|---|---|
| `RegisterIssuer`, `SetIssuerEnabled` | Regulator governance only. Disabling affects future issuance and replacement, not historical status |
| `RegisterOracleKey`, `RevokeOracleKey`, `ReadOracleKeys` | Regulator governance for writes. A revoked key never verifies |
| `IssueDiploma(diplomaId, documentHash)` + transient `attestation` | Registrar of an enabled issuer. Verifies an `ISSUE` attestation (see section 6), rejects a holder who already has an active diploma, creates `ACTIVE` version 1 |
| `RevokeDiploma(diplomaId, reasonCode)` | Issuer admin, own diplomas. Requires `ACTIVE`, sets `REVOKED`, frees the holder slot |
| `ReplaceDiploma(oldId, newId, newHash, reasonCode)` + transient `attestation` | Issuer admin of an enabled issuer. New attestation must name the same holder. Atomically creates the new `ACTIVE` record (version + 1) and marks the old one `SUPERSEDED`, linking both |
| `ReadDiploma`, `VerifyDiploma` | Any channel reader. `VerifyDiploma` returns separate facts (found, document match, status, issuer registered and enabled, `replacedBy`, version) and deliberately no combined “valid” flag |
| `GetDiplomaHistory`, `AnchorAuditLog`, `ReadAuditAnchors`, `PurgeHolder` | History for audit; anchors tie the off-chain verification log to the ledger; purge supports erasure |

Reason codes: `ADMIN_ERROR`, `FRAUD_CONFIRMED`, `DOCUMENT_REISSUED`. Keep explanations off-chain. Repeated revoke or replace requests return an explicit invalid-state error. Errors carry stable `E_*` prefixes so the backend can map them. For uncertain submission outcomes, query the record and transaction status before retrying.

```text
Absent --IssueDiploma--> ACTIVE
ACTIVE --RevokeDiploma--> REVOKED
ACTIVE --ReplaceDiploma--> SUPERSEDED + a new ACTIVE record (version + 1)
```

No deletion, unrevocation or arbitrary edit of the issued hash. Correct a revoked diploma by issuing a fresh record; replacement accepts only active originals. Disabling an issuer does not revoke its old diplomas. Display issuer and diploma status separately.

Each transaction emits at most one event, with opaque IDs, MSP IDs and status only. Consumers process committed valid transactions and deduplicate by transaction ID; event delivery is not an exactly-once guarantee.

The chaincode must stay deterministic: no wall clock, randomness, external calls or map-order dependence. Time is the transaction timestamp.

## 6. Attestation and verification flow

An attestation is an Ed25519 signature (context string `diploma-attestation-v2`) over a payload naming the issuer, diploma ID, document digest, academic status (`GRADUATED`, `NOT_GRADUATED`, `NO_RECORD`), purpose (`ISSUE` or `VERIFY`), a requester-chosen challenge, validity times and the signing key ID. `ISSUE` payloads also carry `holderRef` and `claimsDigest`. Details: [README.md](../README.md#format-atestasi-v2).

**Issuance**

1. The backend derives the diploma ID from the certificate number, builds the final PDF with a QR code (ID and issuer only, no hash) and hashes its bytes.
2. It asks the oracle for an `ISSUE` attestation, sending the printed claims. The oracle compares every claim with SIAKAD and signs `GRADUATED` only if all match, which stops a registrar from reusing a real graduate's record for a different printed name.
3. The backend submits `IssueDiploma` with the attestation in the transient map.
4. The chaincode checks the caller, the issuer state, the signature with a key from the ledger, the binding to caller, diploma and hash, the status, freshness against the transaction timestamp, and that the challenge was never used. It then checks holder uniqueness in private data and writes the record.
5. The backend marks the diploma issued and releases the PDF only after a valid commit. Database and ledger writes are not atomic, so the backend keeps an outbox and a reconciler.

**Verification**

1. The verifier's browser hashes the PDF and sends only the digest with the issuer and diploma ID. A QR lookup alone checks a record; it does not prove the presented PDF matches it.
2. The backend evaluates `VerifyDiploma`, requests a fresh `VERIFY` attestation, verifies it with the ledger's oracle keys and combines both into one of: `VALID`, `INVALID`, `REVOKED`, `SUPERSEDED`, `NOT_FOUND`, `INCONCLUSIVE`. The detailed checks are shown next to the verdict.
3. An unreachable, expired, stale or invalid attestation gives `INCONCLUSIVE`, never “not graduated”. The oracle's verification re-checks graduation status only, not the printed claims, because it never sees the PDF.
4. Every verification is logged off-chain in an append-only, hash-chained table whose head hash is periodically anchored on the ledger. Verification is a query, not a transaction, so it adds no ledger writes and no per-verifier history on-chain.

Describe a matching active record as “file matches the issuer's active registry record and the issuer's academic system confirms graduation,” not as proof of the presenter's identity. A disabled issuer triggers a distinct notice. The read result reflects the queried peer's committed view and can become outdated; record the verification time and network, and do not treat an old result as permanently current.

Trust boundary: if one party controls both the registrar and the oracle signing key, the system cannot tell a forged diploma from a genuine one. The claim of catching diplomas for people who never graduated holds only with separation of duties: the oracle key belongs to the academic unit, not to the registrar.

## 7. Implementation milestones

1. **Contract skeleton and lifecycle:** done in code. Models, composite keys, identity checks, validation, issuer registry, issue, revoke, replace, read and verify.
2. **Attestation and oracle:** done in code. v2 module, on-chain verification, oracle key registry, oracle service and mock SIAKAD.
3. **Backend, frontend, identity and data:** done in code. The backend has been driven against the native Fabric network; PostgreSQL and Keycloak are not part of that run.
4. **Local network:** done on the native network: bring-up, chaincode deployment, smoke test and failure drill. The Docker network came up once but chaincode deployment has not run there. Test direct chaincode calls to confirm backend authorization cannot be bypassed.
5. **Integration:** run the backend against the real network, register issuers and the oracle key, and exercise every verdict.
6. **Evaluation:** correctness and security scenarios, then controlled performance experiments (section 8). Record versions, hardware, topology, endorsement policy, dataset, concurrency, payload sizes and repetitions.

## 8. Acceptance and paper evaluation

- Enabled issuer can issue; disabled issuer cannot issue or replace. An issuer can revoke its own active diploma while disabled.
- Duplicate IDs within an issuer fail; the same opaque ID under another issuer is a separate key. A second active diploma for the same holder is rejected.
- Non-registrars and unregistered organizations cannot issue. A university cannot revoke or replace another's records, even by invoking chaincode directly.
- A forged, expired, wrong-purpose, wrong-binding or replayed attestation is rejected; so is an attestation from an unknown or revoked key and one whose status is not `GRADUATED`.
- A diploma printed with a name or number that differs from SIAKAD is refused by the oracle and never reaches the ledger.
- Exact PDF bytes match; modified bytes fail. Unknown, revoked and superseded records produce distinct verdicts. An unavailable oracle gives `INCONCLUSIVE`.
- Replacement updates both records in one valid transaction. Concurrent revoke, replace or duplicate issuance attempts cannot both commit conflicting changes. Handle invalid commit status and retry only after re-reading state.
- Issuer disablement racing with issuance produces a valid serial outcome or a conflict, because issuance reads the issuer record.
- Missing required endorsement prevents a valid write. Test both rejected proposals and invalid committed transactions.
- Validation rejects malformed hashes, invalid IDs, unknown reason codes and invalid state transitions.
- Inspect sample block payloads, events and public state to confirm no name, student number or `holderRef` appears. Erasure removes private entries along the replacement chain and the oracle's stored binding.
- Measure write latency **through valid commit**, read latency separately, p50/p95, valid committed throughput, and failure and conflict rates at increasing concurrency. Gateway submission acceptance alone is not successful issuance.
- Stop one orderer (writes should continue) and the Regulator peer (writes fail, reads continue) and report the result. A local test network cannot establish production fault tolerance.
- Compare functionality and operational cost with a signed-document and database baseline. Attribute benefits to shared governance, auditability and the independent academic check, not to blockchain preventing false statements from authorized parties.

## 9. Official references

1. [Writing Your First Chaincode](https://hyperledger-fabric.readthedocs.io/en/latest/chaincode4ade.html)
2. [Fabric Gateway](https://hyperledger-fabric.readthedocs.io/en/latest/gateway.html)
3. [Using the Fabric test network](https://hyperledger-fabric.readthedocs.io/en/latest/test_network.html)
4. [Private Data: protecting private data content](https://hyperledger-fabric.readthedocs.io/en/latest/private-data-arch.html)
5. [Fabric CA User's Guide](https://hyperledger-fabric-ca.readthedocs.io/en/latest/users-guide.html)
6. [Endorsement policies](https://hyperledger-fabric.readthedocs.io/en/latest/endorsement-policies.html)
