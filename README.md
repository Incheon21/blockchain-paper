# Blockchain diploma certification

Research and prototype implementation of a university diploma registry using Hyperledger Fabric. The proposed consortium consists of a university and an independent education authority.

The registry will record diploma hashes and lifecycle status. PDFs and student information stay off-chain. Verification checks whether a presented file matches an issuer's registry record; it does not independently prove graduation or the presenter's identity.

## Current status

Two Go modules are implemented and unit-tested; nothing is deployed.

- `chaincode/`: issuer registry and governance, issuance, revocation, replacement (one transaction), reads, and a registry verification result that reports file match, record status and issuer state as separate facts.
- `attestation/`: signed academic-status attestations (Ed25519), a verifier with a freshness policy, a simulated oracle, and a report that keeps registry and academic findings separate.

Not implemented: a Fabric network, the TypeScript backend, the verification UI, any real institutional integration, endorsement and concurrency tests, and the baseline and performance experiments. The unit tests use an in-memory stub, so they do not show that Fabric enforces endorsement policies, validates commits, or resolves concurrent transactions. The attestation protocol follows the paper draft's specification and has no formal security analysis.

Read [the smart contract plan](SMART_CONTRACT_PLAN.md) for the proposed architecture, authorization rules, transaction interface, and evaluation criteria.

## Repository layout

```text
chaincode/                 Go module: registry contract and domain models
attestation/               Go module: signed academic attestations (stdlib only)
backend/                   Gateway API implementation notes
network/                   Fabric development network setup notes
scripts/                   Local development checks
SMART_CONTRACT_PLAN.md     Contract design and implementation milestones
```

## Local setup

Install Go matching `chaincode/go.mod`, Node.js for the planned TypeScript backend, Docker with Compose for the future Fabric network, and Git.

```sh
make doctor
make check
```

`doctor` checks tool availability and Docker daemon access. `check` checks Go formatting, runs the unit tests, and runs `go vet` in both Go modules. Its first run may download Go dependencies. Neither command starts a Fabric network.

## Development

```sh
make fmt       # Format Go source
make check     # Check both Go modules
```

Next: deploy and exercise the contract on a local Fabric network, test endorsement and concurrency there, and build the backend that connects the contract and the attestation module. See [chaincode](chaincode/README.md) for the contract and invocation examples, and [backend](backend/README.md) and [network](network/README.md) for setup tasks.

Use synthetic student data during development. Keep private keys, enrollment credentials, wallets, real diploma files, and student records out of Git. Local storage and common generated credential paths are ignored, but review staged files before committing.
