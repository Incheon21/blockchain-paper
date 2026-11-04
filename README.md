# Blockchain diploma certification

Research and prototype implementation of a university diploma registry using Hyperledger Fabric. The proposed consortium consists of a university and an independent education authority.

The registry will record diploma hashes and lifecycle status. PDFs and student information stay off-chain. Verification checks whether a presented file matches an issuer's registry record; it does not independently prove graduation or the presenter's identity.

## Current status

The first Go smart contract implements diploma issuance, reads, and hash verification, with unit tests. Fabric deployment, the backend, and the verification UI are not implemented yet. This initial contract uses a fixed university issuer; the dynamic issuer registry and remaining lifecycle operations are future work.

Read [the smart contract plan](SMART_CONTRACT_PLAN.md) for the proposed architecture, authorization rules, transaction interface, and evaluation criteria.

## Repository layout

```text
chaincode/                 Go module and registry domain models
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

`doctor` checks tool availability and Docker daemon access. `check` checks Go formatting, runs the contract unit tests, and runs `go vet`. Its first run may download Go dependencies. Neither command starts a Fabric network.

## Development

```sh
make fmt       # Format Go source
make check     # Check the current Go module
```

Next: deploy and exercise the first contract on a local Fabric network, then add issuer registration, revocation, and replacement. See [chaincode](chaincode/README.md) for the contract and invocation examples, and [backend](backend/README.md) and [network](network/README.md) for setup tasks.

Use synthetic student data during development. Keep private keys, enrollment credentials, wallets, real diploma files, and student records out of Git. Local storage and common generated credential paths are ignored, but review staged files before committing.
