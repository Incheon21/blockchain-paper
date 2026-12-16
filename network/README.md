# Fabric development network

Docker Compose network for the diploma registry: three organizations, one
`diplomas` channel, chaincode `diploma-registry` deployed as Chaincode-as-a-Service.
Topology, ports and identities follow `contracts/identities.md` (frozen).

| Org | MSP | Peer | Orderer (Raft) | CA | Chaincode container |
|---|---|---|---|---|---|
| ITB | `ITBMSP` | `peer0.itb.local:7051` | `orderer0.itb.local:7050` (admin 7053) | `ca.itb.local:7054` | `cc-diploma-registry-itb.local:9999` |
| Regulator | `RegulatorMSP` | `peer0.regulator.local:8051` | `orderer0.regulator.local:8050` (admin 8053) | `ca.regulator.local:8054` | `cc-diploma-registry-regulator.local:9999` |
| UnivB | `UnivBMSP` | `peer0.univb.local:9051` | `orderer0.univb.local:9050` (admin 9053) | `ca.univb.local:9054` | `cc-diploma-registry-univb.local:9999` |

Each peer has its own CouchDB (not published on the host). All ports above are
published on `localhost`; a client on the host connects to `localhost:<port>` and
sets the TLS server name to the hostname in the table.

## Versions (pinned in `network/.env`)

Fabric 2.5.9 (LTS line), Fabric CA 1.5.12, CouchDB 3.3.3. Bump them in `.env`
only. The scripts run all Fabric tools (`peer`, `osnadmin`, `configtxgen`,
`fabric-ca-client`) inside the matching images, so nothing but Docker is needed
on the host (plus Go for the smoke test helper). The repo `.gitignore` ignores
`.env`; add `!network/.env` so the pins are tracked (the file holds only dev
values).

## Usage

```sh
network/network.sh up          # CAs, enrollment, genesis block, orderers, peers, channel join
network/network.sh deploy-cc   # build image, package/install/approve/commit diploma-registry
scripts/smoke.sh               # end-to-end check + failure drill (--no-drill to skip the drill)
network/network.sh status
network/network.sh down        # removes containers, volumes AND generated crypto
```

All commands are idempotent. After `down` everything starts from scratch.
Needs Docker with Compose v2 (`sh scripts/doctor.sh`).

### Resource needs

About 16 containers once chaincode runs (3 CA, 3 orderer, 3 peer, 3 CouchDB,
3 chaincode, 1 cli). Plan for 4 CPUs and 4 GiB RAM available to Docker, and a
few GiB of disk for images (golang build image for the chaincode included). On a
2 CPU / 3 GiB VM that also runs other services, `up` took about 4 minutes
(enrollment is CPU bound) and the first chaincode image build several more.

## How it works

1. **CAs.** One Fabric CA per org (TLS on). One CA issues both enrollment and TLS
   certificates, so each org root CA is also its TLS root. No cryptogen.
2. **Enrollment** (`scripts/enroll-org.sh`, run inside a `fabric-ca-client` container, orgs in parallel). Node OUs are enabled
   (`client`, `peer`, `admin`, `orderer`), which the endorsement policy needs
   (`'RegulatorMSP.peer'`). Dev passwords are `<name>pw`; nothing is a real secret.
3. **Channel.** `configtxgen` builds the `diplomas` genesis block from
   `configtx.yaml` (etcdraft, 3 consenters, capabilities Channel/Orderer V2_0,
   Application V2_5 so `PurgePrivateData` works). There is no system channel:
   each orderer joins with `osnadmin` (channel participation API, admin TLS with
   client certificates). Anchor peers are declared in `configtx.yaml`
   (`AnchorPeers`) and therefore set at channel creation rather than by a later
   config update.
4. **Peers** join with `peer channel join` as each org's `Admin@<domain>`.
5. **Chaincode (CCaaS).** The peer image already registers the `ccaas_builder`
   external builder (`/opt/hyperledger/ccaas_builder`; `status` checks it). For
   each org the script builds a package (`metadata.json` type `ccaas`, label
   `diploma-registry_<version>`; `connection.json` pointing at that org's own chaincode container), installs it, reads the
   package ID with `queryinstalled`, writes `channel-artifacts/cc.env`
   (`CC_ID_ITB`, `CC_ID_REGULATOR`, `CC_ID_UNIVB`), and starts one container per
   org from `chaincode/Dockerfile` (build context = repo root; env
   `CHAINCODE_ID`, `CHAINCODE_SERVER_ADDRESS=0.0.0.0:9999`). Then every org approves and
   ITB commits, with:
   - policy `AND('RegulatorMSP.peer',OR('ITBMSP.peer','UnivBMSP.peer'))` (also in `chaincode/ccaas/endorsement-policy.txt`)
   - `chaincode/collections_config.json` (`holders_ITBMSP`, `holders_UnivBMSP`)
   - lifecycle policy: the channel default MAJORITY, so commit is endorsed by all three peers.

   One container per org (not one shared) so no org executes another's chaincode.
   To change chaincode: raise `CC_VERSION` and `CC_SEQUENCE` in `.env`, rerun `deploy-cc`.
6. **Mutual TLS between orderers.** Raft cluster traffic is mutually authenticated
   with the consenter TLS certificates in the channel config
   (`ORDERER_GENERAL_CLUSTER_*`). The client-facing listener does not require
   client certificates (peers do not present them); the orderer admin API does.

### Crypto layout (git-ignored, generated under `network/organizations/`)

```
organizations/tls-ca-bundle.pem                         all org roots (orderer/admin trust)
organizations/peerOrganizations/<domain>/msp            org MSP (+ NodeOU config.yaml)
.../peers/peer0.<domain>/{msp,tls}                      tls/{ca.crt,server.crt,server.key}
.../orderers/orderer0.<domain>/{msp,tls}
.../users/Admin@<domain>/{msp,tls}                      org admin (type admin)
.../users/<user>/{msp,tls}                              tls/{ca.crt,client.crt,client.key}
```

Application identities (CA attribute `role`, `ecert=true`): `regulator-governanceAdmin`
(governanceAdmin); `itb-registrar` (registrar), `itb-issuerAdmin` (issuerAdmin),
`itb-reader` (reader); `univb-registrar`, `univb-issuerAdmin`.

Backend settings: `FABRIC_CRYPTO_DIR=<repo>/network/organizations`, peer endpoints
`localhost:7051/8051/9051` with server-name override `peer0.<domain>`, peer TLS CA
`.../peers/peer0.<domain>/tls/ca.crt`, user cert `.../users/<user>/msp/signcerts/cert.pem`,
key `.../users/<user>/msp/keystore/*_sk`.

## Smoke test and failure drill (`scripts/smoke.sh`)

1. `RegisterIssuer ITBMSP` (and `UnivBMSP`) by `regulator-governanceAdmin`.
2. `RegisterOracleKey` with a throwaway Ed25519 key (`network/tools/attest genkey`).
3. `IssueDiploma` with a v2 attestation in the transient field `attestation`
   (signed by `network/tools/attest`, which imports `../../attestation`), plus
   negative checks: NOT_GRADUATED and a replayed challenge must be rejected.
4. `VerifyDiploma` (matching and tampered digest).
5. `RevokeDiploma`, then `VerifyDiploma` reports REVOKED.
6. Drill (NFR-06): (a) stop `orderer0.univb.local`, writes still commit (Raft
   2 of 3); (b) stop `peer0.regulator.local`: writes fail because the policy
   needs a Regulator endorsement, (c) an ITB-only endorsement is rejected at
   validation, (d) reads through the ITB peer still work; restart, writes work again.

Steps 2-5 are skipped with a message if the deployed chaincode has no
`RegisterOracleKey` (pre-v2) or the helper does not build. The script restores
stopped containers on exit.

## Troubleshooting

- `Docker daemon is not reachable`: start Docker (`colima start`) and check `docker info`.
- Enrollment errors or a half-finished `up`: `network/network.sh down`, then `up`.
- `status` shows `ccaas_builder=NO`: the peer image lacks the builder; use an official 2.5 image.
- Peer logs `no suitable orderer`/TLS errors: check hostnames resolve inside the
  compose network (`docker exec cli getent hosts orderer0.itb.local`) and that the cert was issued with that SAN.
- Chaincode container exits: `docker logs cc-diploma-registry-<org>.local`; `CHAINCODE_ID` must equal the
  package ID in `channel-artifacts/cc.env`. After rebuilding the image, rerun `deploy-cc`.
- First write after a restart can time out during a Raft leader election; retry.
- `E_UNAUTHORIZED` or `AuthorityMSP` errors: the deployed chaincode is older than `contracts/chaincode-api.md`.
- Docker build slow/large: the build context is the repo root; a root `.dockerignore`
  (`.git`, `**/node_modules`, `network/organizations`, `network/channel-artifacts`, `frontend/dist`) helps a lot.

## Known limits

- Peer to chaincode links use plain TCP inside the Docker network (`tls_required: false`, `CHAINCODE_TLS_DISABLED=true`).
  The chaincode image supports TLS and client auth; wiring certificates into `connection.json` is future work.
- Orgs use the Fabric `member` role for channel Readers/Writers; application authorization is in the chaincode (`role` attribute).
- Dev passwords and a single peer per org: if a peer is down, writes stop (by design of the endorsement policy).
- The official test network is not used; this is not a production template.
