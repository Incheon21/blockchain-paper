# Diploma registry smart contract

The smart contract is [`registry/contract.go`](registry/contract.go) (diplomas), [`registry/issuer.go`](registry/issuer.go) (issuers), and [`registry/models.go`](registry/models.go) (records). [`main.go`](main.go) registers it with the Fabric Go Contract API and starts the chaincode process. Dependencies are pinned in `go.mod`, with checksums in `go.sum`.

| Transaction | Arguments | Caller | Behavior |
| --- | --- | --- | --- |
| `RegisterIssuer` | `mspId` | `AuthorityMSP`, `role=governanceAdmin` | Create an enabled issuer; reject an existing one |
| `SetIssuerEnabled` | `mspId, enabled` | `AuthorityMSP`, `role=governanceAdmin` | Change whether the issuer may issue new diplomas; existing diplomas are untouched |
| `ReadIssuer` | `mspId` | any channel reader | Return the issuer record, or an error if missing |
| `IssueDiploma` | `diplomaId, documentHash` | registered, enabled issuer, `role=registrar` | Create an `ACTIVE` record; reject duplicate IDs for the issuer |
| `RevokeDiploma` | `diplomaId, reasonCode` | own issuer, `role=issuerAdmin` | `ACTIVE` to `REVOKED`; allowed while the issuer is disabled |
| `ReplaceDiploma` | `oldId, newId, newHash, reasonCode` | registered, enabled issuer, `role=issuerAdmin` | In one transaction: old `ACTIVE` to `SUPERSEDED` (with `replacedBy`), new `ACTIVE` (with `replaces`) |
| `ReadDiploma` | `issuerMSP, diplomaId` | any channel reader | Return a record, or an error if missing |
| `VerifyDiploma` | `issuerMSP, diplomaId, candidateHash` | any channel reader | Return a `RegistryVerification` (below); error only for malformed input |

Reason codes are `ADMIN_ERROR`, `FRAUD_CONFIRMED`, and `DOCUMENT_REISSUED`. Any other value is rejected. There is no unrevoke, deletion, or hash edit; repeating a revoke or replace returns an invalid-state error.

`VerifyDiploma` returns `found`, `documentMatch`, `status`, `issuerRegistered`, `issuerEnabled`, and `replacedBy` as separate fields. There is deliberately no combined "valid" field: the ledger records what an issuer registered, and it cannot tell whether the person graduated. An unknown diploma returns `found=false` rather than an error. Combine this result with a signed academic attestation using the [`attestation`](../attestation/README.md) module.

The caller's MSP ID and role are always taken from the authenticated Fabric identity, never from arguments. Roles are CA-issued certificate attributes named `role`, separate from Fabric's infrastructure admin role. `AuthorityMSP` is a bootstrap constant in the code and must match the authority organization on your network. There is no "first caller becomes admin" initializer, and an organization must be registered by the authority before it can issue.

Reads rely on channel access policies. Public employers will need a backend Fabric identity. This version does not enforce a separate verifier certificate attribute for reads.

Generate an opaque random ID outside chaincode. Hash the finalized PDF bytes with SHA-256 and pass its lowercase hex digest. Never pass student details or PDF bytes to these functions. On macOS:

```sh
shasum -a 256 /path/to/final-diploma.pdf
```

## Check locally

From the repository root:

```sh
make fmt
make check
```

Tests cover contract registration and schema, issuance and readback, duplicate protection, issuer registration and governance rejections, the revoke and replace transitions (valid, invalid, wrong role, cross-issuer), disabled-issuer behavior, the separated verification result, and that rejected calls write nothing. They use an in-memory stub and do not exercise Fabric endorsement, commit validation, or concurrency. In particular, the claim that a concurrent issuer disable and issuance cannot both commit relies on Fabric's read-set version check at commit (Androulaki et al., EuroSys 2018, Sec. 3.4) and is not tested here.

## Call after network deployment

These are transaction payload examples, not a running local demo. First deploy the chaincode, configure peer/TLS/channel settings, enroll the registrar identity, and register the issuer organization with `RegisterIssuer`. Replace the illustrative digest with the hash of your finalized PDF:

```json
{"function":"IssueDiploma","Args":["diploma-001","aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]}
```

Submit issuance as a transaction and wait for valid commit. Read and verify may be evaluated as queries:

```json
{"function":"ReadDiploma","Args":["UniversityMSP","diploma-001"]}
```

```json
{"function":"VerifyDiploma","Args":["UniversityMSP","diploma-001","aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]}
```

Further examples (after deployment, submitted by identities with the roles above):

```json
{"function":"RegisterIssuer","Args":["UniversityMSP"]}
{"function":"RevokeDiploma","Args":["diploma-001","ADMIN_ERROR"]}
{"function":"ReplaceDiploma","Args":["diploma-001","diploma-002","bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","DOCUMENT_REISSUED"]}
```

Events are not implemented. A match checks integrity against an issuer record; it does not independently prove graduation or identify the presenter. See [the full plan](../SMART_CONTRACT_PLAN.md).
