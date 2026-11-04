# First diploma smart contract

The smart contract is [`registry/contract.go`](registry/contract.go). [`main.go`](main.go) registers it with the Fabric Go Contract API and starts the chaincode process. Dependencies are pinned in `go.mod`, with checksums in `go.sum`.

| Transaction | Arguments | Behavior |
| --- | --- | --- |
| `IssueDiploma` | `diplomaId, documentHash` | Create an active record; reject duplicate IDs for the issuer |
| `ReadDiploma` | `issuerMSP, diplomaId` | Return a record, or an error if missing |
| `VerifyDiploma` | `issuerMSP, diplomaId, candidateHash` | True for a matching active record; false for a different hash; error for missing records or invalid input |

Issuance requires a Fabric identity belonging to `UniversityMSP` with the CA-issued certificate attribute `role=registrar`. The issuer is derived from that identity. The fixed MSP must match your network; Fabric's default sample uses `Org1MSP` and will not be authorized without an explicit code/network change. There is no unrestricted initializer or issuer registration function in this version.

Reads rely on channel access policies. Public employers will need a backend Fabric identity. This first version does not enforce a separate verifier certificate attribute for reads.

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

Tests cover contract registration, issuance/readback, duplicate protection, matching/mismatching hashes, unknown records, invalid input, and rejected issuer identities. They use an in-memory stub and do not exercise Fabric endorsement, commit validation, or concurrency.

## Call after network deployment

These are transaction payload examples, not a running local demo. First deploy the chaincode, configure peer/TLS/channel settings, and enroll the registrar identity. Replace the illustrative digest with the hash of your finalized PDF:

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

Revocation, replacement, issuer enablement, and events remain future work. Additional model fields and [the full plan](../SMART_CONTRACT_PLAN.md) describe those extensions. A match checks integrity against an issuer record; it does not independently prove graduation or identify the presenter.
