# Blockchain diploma certification

Research and prototype implementation of a university diploma registry on Hyperledger Fabric. A consortium of issuing universities and an independent regulator share one ledger of diploma hashes and lifecycle status. The registry answers two questions at verification time: does the presented file match what the issuer recorded, and does the issuer's academic system still say the holder graduated. Student data and PDFs stay off-chain.

**Real ledger, no Docker:** `make demo-native-fabric` starts a real Fabric network (3 organizations, Raft orderer, chaincode), the application and sample data in about one minute; `make demo-native-fabric-follow` prints every block live. Details in `native-fabric/README.md`.

**Demo for testers and presenters:** `make demo` starts the whole application in Docker with a simulated ledger (no Fabric network) and seeded sample diplomas; the tester guide (`DEMO.md`, Indonesian) is kept locally and is not part of the repository. Without Docker: `make demo-native` runs the real SIAKAD mock, oracle and backend (simulated ledger, passwordless dev login) plus the Vite dev server as plain processes; it needs only Go and Node (`make demo-native-stop` stops it).

## Current status

Prototype. Every component is unit-tested in isolation. The chaincode, the backend's Fabric Gateway client and the three-organization network have run end to end on a real Fabric 2.5.9 network started as plain native processes (no Docker): `make demo-native-fabric` (see `native-fabric/README.md`). The Docker network under `network/` has not completed a run, and the frontend has not been click-tested against the real ledger.

| Component | Directory | State |
|---|---|---|
| Interface specs (frozen) | `contracts/` | Chaincode API, attestation v2, oracle, SIAKAD and backend OpenAPI, identities and ports |
| Chaincode (Go) | `chaincode/` | Issuer and oracle-key registries, on-chain attestation verification, issue/revoke/replace, private-data holder uniqueness, events, history, audit anchors, erasure. Unit-tested on an in-memory stub |
| Attestation module (Go) | `attestation/` | Signed academic-status attestations v2 (Ed25519ctx), verifier with freshness policy, simulated oracle |
| Oracle (Go) | `oracle/` | Compares printed claims with SIAKAD, then signs ISSUE and VERIFY attestations |
| Mock SIAKAD (Go) | `siakad-mock/` | REST graduation lookup over synthetic data |
| Backend (Go) | `backend/` | REST API, Keycloak JWT, Fabric Gateway client, issuance outbox, verdicts, share tokens, audit hash chain, erasure |
| Frontend (React + TypeScript) | `frontend/` | Public verification, institution, student and regulator dashboards. Runs against a mock API |
| Fabric network | `network/` | Three orgs (ITB, Regulator, UnivB), three Raft orderers, CouchDB, Fabric CA, chaincode-as-a-service |
| Identity and data | `infra/`, `backend/migrations/` | Keycloak realm, PostgreSQL schema, app compose |

Not yet verified or not built:

- On the native network (`native-fabric/`): chaincode deployment, the 26-check smoke test (issue, refusals, verify, replace, revoke, history, anchor, purge, and a failure drill with the Regulator peer stopped) and the privacy check passed. On the Docker network (`network/`) the network came up once up to channel join; deployment and smoke have not run there.
- The unit tests use an in-memory stub. Endorsement-policy failure, MVCC conflict and private-data dissemination were observed on the native network but are not covered by an automated test suite.
- The backend's Fabric Gateway client has been driven by curl against the native network (issue, verify, revoke, replace, error mappings). No Docker image has been built.
- No end-to-end scenarios, no Caliper benchmark, no baseline comparison.
- The attestation protocol follows the paper draft and has no formal security analysis. The oracle talks to a mock SIAKAD only.

## How it works

1. **Issue.** The registrar enters the graduate's data. The backend builds the final PDF with a QR code and hashes it. The oracle compares the printed claims with SIAKAD and signs an `ISSUE` attestation. The chaincode verifies that attestation (key from the ledger, binding to caller, document and diploma ID, freshness against the transaction timestamp, single-use challenge) and rejects a second active diploma for the same holder before recording the hash.
2. **Verify.** The verifier's browser hashes the PDF and sends only the digest. The backend queries the ledger, obtains a fresh `VERIFY` attestation, and returns one verdict: `VALID`, `INVALID`, `REVOKED`, `SUPERSEDED`, `NOT_FOUND` or `INCONCLUSIVE`, with each check shown separately. An unreachable or stale oracle gives `INCONCLUSIVE`, never `INVALID`.
3. **Revoke and correct.** Revocation and replacement are new transactions; the old record is kept and marked.
4. **Privacy.** The ledger holds hashes, opaque IDs and status. Holder pseudonyms live only in per-issuer private data collections. Erasure purges them, deletes the oracle's stored binding and removes the off-chain rows. The diploma record on the ledger stays by design.

Read [the smart contract plan](SMART_CONTRACT_PLAN.md) for the architecture, authorization rules and evaluation criteria, and [contracts/](contracts/) for the exact interfaces.

## Repository layout

```text
contracts/                 Frozen interface specs between components
chaincode/                 Go module: registry contract, models, CCaaS packaging
attestation/               Go module: signed academic attestations v2
oracle/                    Go module: attestation service backed by SIAKAD
siakad-mock/               Go module: mock institution academic system
backend/                   Go module: REST API and Fabric Gateway client; migrations/ holds the SQL schema
frontend/                  React + TypeScript (Vite) web app
network/                   Fabric network (Docker Compose), scripts, attestation signing helper
infra/                     Keycloak realm and app compose (PostgreSQL, Keycloak, services)
scripts/                   Local checks and the network smoke test
SMART_CONTRACT_PLAN.md     Design, authorization rules and evaluation plan
```

## Local setup

Install Go matching `chaincode/go.mod`, Node.js 20.19 or newer for the frontend, and Git. Docker with Compose is needed only for the Fabric network and the app compose.

```sh
make doctor
make check
```

`doctor` checks tool availability and Docker daemon access. `check` checks formatting, runs the unit tests and runs `go vet` in every Go module. It starts no containers and its first run may download Go dependencies.

## Development

```sh
make fmt                       # Format Go source
make check                     # Check every Go module

cd frontend && npm install && npm run dev:mock    # UI against a mock API, no backend needed
```

Targets that need Docker and a capable machine (the full network runs about twenty containers):

```sh
make network-up                # CAs, orderers, peers, channel
make cc-deploy                 # package and commit the chaincode
make smoke                     # register, issue, verify, revoke, failure drill
make app-up                    # PostgreSQL, Keycloak and the app services
```

See each directory's README for details: [chaincode](chaincode/README.md), [attestation](attestation/README.md), [oracle](oracle/README.md), [siakad-mock](siakad-mock/README.md), [backend](backend/README.md), [frontend](frontend/README.md), [network](network/README.md), [infra](infra/README.md).

Use synthetic student data during development. Keep private keys, enrollment credentials, wallets, real diploma files and student records out of Git. Local storage and common generated credential paths are ignored, but review staged files before committing.
