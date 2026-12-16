# Native Fabric network (no Docker)

A REAL Hyperledger Fabric network that runs as plain macOS processes: three Fabric CAs, a Raft orderer, three peers and the real `diploma-registry` chaincode (as a native Chaincode-as-a-Service process per org). Nothing here is mocked: the peers validate endorsement policies, order and commit blocks, keep a LevelDB world state and private data stores, and you can read every block, transaction, endorsement and validation code afterwards. It exists so the diploma registry can be demonstrated, and its ledger inspected, on a laptop where Docker is not an option.

Everything lives in `native-fabric/`. Runtime state is in `native-fabric/run/` and the downloaded binaries in `native-fabric/bin/`; both are git-ignored.

## Requirements

- macOS on Apple silicon (arm64). The pinned release assets are `darwin-arm64`; for another platform change the URLs and checksums in `versions.env`.
- Go (the version in `chaincode/go.mod`, 1.26) to build the chaincode and the helper tools. No Docker, colima or containers are used at any point.
- `bash`, `curl`, `openssl`, `shasum`, `lsof`, `tar` (all stock macOS). `jq` is NOT needed.
- About 330 MB of RAM for the whole stack (measured, see below) and about 130 MB of disk for the downloads.

## Versions

| Component | Version | Source |
|---|---|---|
| Fabric (`peer`, `orderer`, `configtxgen`, `configtxlator`, `osnadmin`, `ccaas` builder) | 2.5.9 | GitHub release `hyperledger-fabric-darwin-arm64-2.5.9.tar.gz` |
| Fabric CA (`fabric-ca-server`, `fabric-ca-client`) | 1.5.12 | GitHub release `hyperledger-fabric-ca-darwin-arm64-1.5.12.tar.gz` |

The same versions as `network/.env`. The upstream releases publish no checksum file, so `versions.env` pins the SHA-256 of the two tarballs (taken from a verified download) and `fabric.sh setup` refuses a download that does not match. The official `ccaas` external builder (`detect`, `build`, `release`) ships inside the Fabric release tarball and is used as is; nothing had to be built or re-implemented.

## One-command usage

```sh
make native-fabric-up        # download binaries (first time), CAs, enrollment, orderer, peers, channel 'diplomas'
make native-fabric-deploy    # build the chaincode, package, install, approve x3, commit, start the chaincode processes
make native-fabric-smoke     # real transactions end to end (SMOKE_ARGS="--no-drill --no-anchor" to trim)
make native-fabric-inspect ARGS=blocks      # look at the real ledger (see below)
make native-fabric-status    # processes, memory, channels, committed chaincode
make native-fabric-down      # stop exactly the processes this directory started (data is kept)
make native-fabric-reset     # down + delete native-fabric/run (ledgers, crypto, logs): clean slate
```

Measured on the 8 GB / 8 core development Mac: `up` about 10 s once the binaries exist (about 1 to 2 minutes more for the first download), `deploy` 20 to 30 s, `smoke` about 50 s including the failure drill. After `down` a plain `up` restarts the same ledger and chaincode in about 5 s.

`make native-fabric-up` ends with a summary of ports and next commands:

```
==> native Fabric network is up (no Docker); everything listens on localhost
    Channel     diplomas (1 orderer, LevelDB state, TLS on)
    Peers       ITB localhost:7051   Regulator localhost:8051   UnivB localhost:9051
    Orderer(s)  itb=localhost:7050(admin 7053)
    CAs         ITB localhost:7054   Regulator localhost:8054   UnivB localhost:9054
    Chaincode   diploma-registry running as native processes (CCaaS, localhost:9991 9992 9993)
    Identities  .../native-fabric/run/organizations/peerOrganizations/<domain>/users/<user>/{msp,tls}
  Next:
    make native-fabric-deploy ... smoke ... inspect ARGS=follow ... status ... down
```

## What is real, and how it differs from the Docker topology

| | Docker network (`network/`) | Native (`native-fabric/`) |
|---|---|---|
| Peers | 3, CouchDB state | 3, **LevelDB** state (no CouchDB; the chaincode uses no rich queries) |
| Orderers | 3 Raft nodes | **1** Raft node (ITB) by default. `ORDERERS=3 make native-fabric-up` runs the 3-node cluster as in Docker (tested: all three join, a write still commits with one orderer stopped). Changing it needs `make native-fabric-reset` first |
| CAs | 3 | 3 (one per org, which issues enrollment and TLS certificates, node OUs on) |
| TLS | on everywhere | on for peers, orderers, CAs and the orderer admin API (mutual TLS). **Chaincode connections are plain TCP on localhost** (`tls_required: false`, `CHAINCODE_TLS_DISABLED=true`), as already documented for the Docker setup |
| Chaincode | one container per org | one native process per org (`cc-itb` 9991, `cc-regulator` 9992, `cc-univb` 9993), package ID bound to that org's own connection address |
| Hostnames | `peer0.itb.local` ... | everything dials `localhost`; the TLS certificates carry both `peer0.<domain>` and `localhost` as SANs, so no `/etc/hosts` edit is needed. The Gateway/TLS server name `peer0.itb.local` also works |
| Policies, collections, lifecycle | channel policies, `AND('RegulatorMSP.peer',OR('ITBMSP.peer','UnivBMSP.peer'))`, `holders_*` collections with their own endorsement policies, MAJORITY lifecycle | identical (same `chaincode/collections_config.json`, same policy string, same `configtx` design generated by `fabric.sh`) |
| Capabilities | Application V2_5 | Application V2_5 (so `PurgePrivateData` works) |

Tuned for 8 GB: `GOMEMLIMIT` 384 MiB per peer, 192 MiB per orderer, 128 MiB for CAs and chaincode, loopback-only listeners, `FABRIC_LOGGING_SPEC=info` (set `FABRIC_LOG=debug` before `up` for more), leader election off (one peer per org is its own gossip leader), `pvtdataStore.purgeInterval` 3 so erasures show up in the logs within a few blocks.

### Ports

| What | ITB | Regulator | UnivB |
|---|---|---|---|
| peer | 7051 | 8051 | 9051 |
| CA | 7054 | 8054 | 9054 |
| orderer (admin) | 7050 (7053) | 8050 (8053) with `ORDERERS=3` | 9050 (9053) with `ORDERERS=3` |
| chaincode (CCaaS) | 9991 | 9992 | 9993 |
| operations (health) | peer 7455, CA 7454, orderer 7456 | 8455 / 8454 / 8456 | 9455 / 9454 / 9456 |
| peer chaincode listener (unused by CCaaS) | 7052 | 8052 | 9052 |

`up` refuses to start a process whose port is already taken by another program.

### Memory (measured)

`make native-fabric-status` prints resident memory and `phys_footprint` (`footprint -p`, which also counts memory macOS has compressed; plain `ps` RSS under-reports on a busy 8 GB machine). Measured with the full stack running (3 CAs, orderer, 3 peers, 3 chaincodes) and the app services (siakad-mock, oracle, token helper, backend) after about 25 transactions:

```
PROCESS              RSS(MB) FOOTPRINT(MB)
backend                    4            12
ca-itb / -regulator / -univb   2 / 1 / 1      14 / 14 / 13
cc-itb / -regulator / -univb  11 / 1 / 2       14 / 14 / 12
oracle                     4             6
orderer-itb                4            20
peer-itb / -regulator / -univb 32 / 18 / 18    71 / 54 / 70
siakad                     4             5
tokens                     4             4
TOTAL                    106           323
```

So the Fabric network alone (without the four app processes) is about 295 MB; with `ORDERERS=3` the orderers add about 40 MB. The one-off `go build` of the chaincode and backend uses more (about 0.5 to 1 GB for a minute); do not run a build while the machine is under pressure.

## How it works (`fabric.sh`)

1. `setup` downloads and verifies the binaries into `bin/`, copies `core.yaml` / `orderer.yaml` into `run/config/` and changes exactly two things in `core.yaml`: the external builder points at `bin/builders/ccaas`, and `vm.endpoint` is cleared (otherwise the peer's health check pings a Docker socket that does not exist).
2. `up` starts the three CAs (`fabric-ca-server`, TLS on, distinct ports), then enrolls everything with the existing `network/scripts/enroll-org.sh` (reused; it only gained `ORG_BASE`, `CA_HOST` and a per-org temp log so it runs on the host). That produces the layout of `contracts/identities.md` under `run/organizations/` (node MSPs, admins, and the application identities with the CA attribute `role`). `configtxgen` builds the `diplomas` genesis block (etcdraft, anchor peers declared in the block), the orderer joins through the channel participation API (`osnadmin`), the peers join with `peer channel join`.
3. `deploy` runs `go build` for the chaincode, creates one CCaaS package per org with `chaincode/ccaas/package.sh` (address `localhost:999x`), installs it, writes the package IDs to `run/cc.env`, starts the chaincode processes with `CHAINCODE_ID`/`CHAINCODE_SERVER_ADDRESS`, approves for all three orgs with `chaincode/collections_config.json` and the endorsement policy, and commits.
4. Processes run with `nohup`, one pid file each in `run/pids/`, logs in `run/logs/<name>.log`. `down` and `reset` only signal pids recorded there, and only after checking that the process command line is one of this directory's binaries.

Single-node commands for drills: `bash native-fabric/fabric.sh peer-stop regulator`, `peer-start`, `orderer-stop univb`, `orderer-start`.

## Smoke test (`smoke.sh`)

Real `peer` CLI calls with the real identities, endorsed by the peers the policy needs, waiting for the commit of every write (`--waitForEvent`; without it the CLI returns before commit and an invalid transaction looks successful). The Go helper `network/tools/attest` signs the attestations with a throwaway oracle key that the Regulator registers first.

Checks: `RegisterIssuer` (ITBMSP, UnivBMSP), `RegisterOracleKey`, `ReadOracleKeys`; `IssueDiploma` with the attestation in the transient map; refusals with their `E_*` code (NOT_GRADUATED, role=reader, replayed challenge, second ACTIVE diploma for one holder); `IssueDiploma` at UnivB (collection `holders_UnivBMSP`); `VerifyDiploma` (match, tampered); `ReplaceDiploma`; `RevokeDiploma` and a repeated revoke; a cross-issuer revoke; `GetDiplomaHistory`; `AnchorAuditLog` + `ReadAuditAnchors`; `PurgeHolder`; and the failure drill (Regulator peer stopped: the write fails with `ENDORSEMENT_POLICY_FAILURE`, a read still works, restart, write works again; with `ORDERERS=3` also a write with one orderer stopped).

```
=== native smoke summary: 26 passed, 0 failed, 0 skipped ===
PASS  1. RegisterIssuer ITBMSP  (endorsed by Regulator + itb peers)
PASS  3a. NOT_GRADUATED attestation refused  (E_ATTESTATION_NOT_GRADUATED)
PASS  3b. IssueDiploma by role=reader refused  (E_UNAUTHORIZED)
PASS  3. IssueDiploma smk-1797413957-a (ITBMSP)  (attestation verified on-chain)
PASS  3c. replayed attestation challenge refused  (E_ATTESTATION_CHALLENGE_REUSED)
PASS  3d. second ACTIVE diploma for the same holder refused  (E_HOLDER_HAS_ACTIVE)
PASS  3f. IssueDiploma smk-1797413957-c (UnivBMSP)  (endorsed by Regulator + UnivB, collection holders_UnivBMSP)
PASS  5. ReplaceDiploma smk-1797413957-a -> smk-1797413957-a2  (old SUPERSEDED, new ACTIVE version 2)
PASS  6b. repeated RevokeDiploma refused  (E_INVALID_STATE)
PASS  6c. UnivB cannot revoke an ITB diploma  (E_NOT_FOUND)
PASS  7. GetDiplomaHistory smk-1797413957-a  (2 history entries (issue, supersede))
PASS  8. AnchorAuditLog + ReadAuditAnchors  (anchor 63dcb54895d4... stored)
PASS  9. PurgeHolder smk-1797413957-a2  (private holder entries of the replacement chain erased)
PASS  10a. write with the Regulator peer stopped fails  (ENDORSEMENT_POLICY_FAILURE)
PASS  10b. read with the Regulator peer stopped  (served by peer0.itb.local)
PASS  10c. write after restarting the Regulator peer
```

The smoke test uses synthetic NIMs unique to each run (a holder may have only one ACTIVE diploma) and writes `run/smoke-sensitive.txt` for the privacy check. `AnchorAuditLog` uses a fake head hash; if you will also run the backend on the same ledger, use `SMOKE_ARGS=--no-anchor` or reset first, otherwise the backend's `POST /admin/audit/verify-chain` reports that an on-chain anchor covers more entries than its own log.

## The ledger inspector (`inspect.sh`)

`make native-fabric-inspect ARGS="<subcommand>"`, or call `bash native-fabric/inspect.sh <subcommand>` directly. It reads the real ledger of the ITB peer as `itb-reader` (set `INSPECT_PEER_ORG=regulator` to use another peer). Blocks are pulled over the peer's Deliver service and decoded by `tools/ledger` (Go, own module, built on first use); `peer channel getinfo`, `peer channel fetch` and `configtxlator` are used where Fabric engineers would use them. No `jq`.

| Subcommand | What it shows |
|---|---|
| `info` | `peer channel getinfo`: height, current and previous block hash (base64 from the peer, hex from the decoder) |
| `blocks [N]` | last N blocks: tx id, time, caller MSP/identity/role, chaincode function with named args, endorsing MSPs, validation code (`VALID`, `MVCC_READ_CONFLICT`, `ENDORSEMENT_POLICY_FAILURE` ...), event, public writes, and for private collections only the hashed writes |
| `block N` | `peer channel fetch` + `configtxlator proto_decode`: the raw block as JSON |
| `tx <txid>` | one transaction: block, validation code, caller, invocation, endorsers, response, event, full read/write set |
| `follow [N]` | live view: prints every new block as it commits (compact, no colour without a TTY, `NO_COLOR=1` to force plain); replays the last N first |
| `events [N]` | chaincode events (`DiplomaIssued`, `DiplomaRevoked`, ...) of the last N blocks |
| `state <diplomaId> [MSP]` | current world-state record (a `ReadDiploma` evaluate) |
| `history <diplomaId> [MSP]` | key history from `GetDiplomaHistory` (each txId opens with `tx`) |
| `logs [peer\|orderer\|cc\|ca\|all] [org] [-n N] [-g PATTERN] [-f]` | tail the real component logs, optionally grep or follow |
| `commits [N]` | `Committed block [..]` lines of every peer plus endorsement lines |
| `privacy-check [--term STRING]...` | PASS/FAIL scan, see below |

### Sample output (from the run in this document)

```
$ inspect.sh info
== peer channel getinfo -c diplomas   (peer0.itb.local)
Blockchain info: {"height":22,"currentBlockHash":"1jS8CzZ7dHrpRsavPMJXGHj4E3eGW8ukA92hRHmiQeM=","previousBlockHash":"L2vaeQLg+..."}
height=22 currentBlockHash=d634bc0b367b747ae946c6af3cc2571878f81377865bcba403dda14479a241e3 previousBlockHash=2f6bda7902e0...

$ inspect.sh blocks 2
BLOCK #20  hash=2f6bda79 prev=98d4fd25 data=0f9a8304  txs=1
  VALID  09:40:28  tx 9b92903df52e...  by ITBMSP/itb-registrar (role=registrar)
         diploma-registry.IssueDiploma(diplomaId=9b833d1947f9875fd6ff51b77c68e8db, documentHash=80b9a9c602ac...)
         endorsed by ITBMSP + RegulatorMSP   event DiplomaIssued
         namespace diploma-registry: 3 reads, 2 public writes
           put |challenge|fa812f6e...| = 9b92903df52e...
           put |diploma|ITBMSP|9b833d1947f9875fd6ff51b77c68e8db| = {"schemaVersion":2,"diplomaId":"9b83...","issuerMSP":"ITBMSP","documentHash":"80b9a9c6...
           private collection holders_ITBMSP: 2 hashed write(s) only, key hashes [fce7b3f3... 816a8f40...] (the data itself is not in this block)
BLOCK #21  hash=d634bc0b prev=2f6bda79 data=9d4ee6a3  txs=1
  VALID  09:40:30  tx f3ef7e8e3d77...  by ITBMSP/itb-issuerAdmin (role=issuerAdmin)
         diploma-registry.RevokeDiploma(diplomaId=9b833d1947f9875fd6ff51b77c68e8db, reasonCode=ADMIN_ERROR)
         endorsed by ITBMSP + RegulatorMSP   event DiplomaRevoked
```

An invalid transaction stays on the ledger with its reason, here the failure-drill write endorsed by ITB only (the Regulator peer was stopped):

```
  ENDORSEMENT_POLICY_FAILURE  09:39:56  tx 8a1415512d2c...  by RegulatorMSP/regulator-governanceAdmin (role=governanceAdmin)
         diploma-registry.SetIssuerEnabled(mspId=UnivBMSP, enabled=true)
         endorsed by ITBMSP   event IssuerChanged
```

```
$ inspect.sh tx f3ef7e8e...ec23d
transaction f3ef7e8e3d77a0dc68324117de2e2a18753a2554d39c53574cc4f6283c9ec23d
  block          #21 (index 0), block hash d634bc0b367b747ae946c6af3cc2571878f81377865bcba403dda14479a241e3
  validation     VALID
  caller         ITBMSP/itb-issuerAdmin (role=issuerAdmin)
  invocation     diploma-registry.RevokeDiploma(diplomaId=9b833d19..., reasonCode=ADMIN_ERROR)
  endorsed by    ITBMSP + RegulatorMSP
  event          DiplomaRevoked {"issuerMSP":"ITBMSP","diplomaId":"9b833d1947f9875fd6ff51b77c68e8db","reasonCode":"ADMIN_ERROR"}
  read/write set
    namespace diploma-registry
      read   |diploma|ITBMSP|9b833d1947f9875fd6ff51b77c68e8db|
      write  |diploma|ITBMSP|9b833d1947f9875fd6ff51b77c68e8db| = {"schemaVersion":2,...
      private collection holders_ITBMSP: 1 hashed write(s), key hashes [816a8f40...], pvt rwset hash 4aae0425f1ed26ae......

$ inspect.sh events 4
block #20  09:40:28  VALID  DiplomaIssued  {"issuerMSP":"ITBMSP","diplomaId":"9b833d1947f9875fd6ff51b77c68e8db","version":1}  (tx 9b92903df52e..., IssueDiploma)
block #21  09:40:30  VALID  DiplomaRevoked {"issuerMSP":"ITBMSP","diplomaId":"9b833d1947f9875fd6ff51b77c68e8db","reasonCode":"ADMIN_ERROR"}  (tx f3ef7e8e3d77..., RevokeDiploma)

$ inspect.sh commits 1
== peer0.itb.local: committed blocks
2026-12-16 16:40:32.964 WIB [kvledger] commit -> INFO [diplomas] Committed block [21] with 1 transaction(s) in 60ms (...)
```

`follow` while the backend issues and revokes through the REST API (this is what to keep open in a terminal next to the browser):

```
LEDGER FOLLOW channel diplomas on localhost:7051, height 20. Waiting for new blocks (Ctrl-C to stop)...
BLOCK #20  hash=2f6bda79 prev=98d4fd25 data=0f9a8304  txs=1
  VALID  09:40:28  tx 9b92903df52e...  by ITBMSP/itb-registrar (role=registrar)
         diploma-registry.IssueDiploma(diplomaId=9b833d1947f9875fd6ff51b77c68e8db, documentHash=80b9a9c602ac...)
         endorsed by ITBMSP + RegulatorMSP   event DiplomaIssued
BLOCK #21  hash=d634bc0b prev=2f6bda79 data=9d4ee6a3  txs=1
  VALID  09:40:30  tx f3ef7e8e3d77...  by ITBMSP/itb-issuerAdmin (role=issuerAdmin)
         diploma-registry.RevokeDiploma(diplomaId=9b833d1947f9875fd6ff51b77c68e8db, reasonCode=ADMIN_ERROR)
         endorsed by ITBMSP + RegulatorMSP   event DiplomaRevoked
```

### Privacy check

`inspect.sh privacy-check` takes the sample NIMs, names and `holderRef` pseudonyms of the smoke test (`run/smoke-sensitive.txt`; add your own with `--term`, for example the SIAKAD names and NIMs used through the backend) and checks, with PASS or FAIL: (1) none appears anywhere in the raw bytes of every block on the channel, (2) none appears in the public world state (records, histories, oracle keys, anchors), (3) the blocks carry only hashed writes for the private collections, (4) on disk, the peers' block files hold none of the values, no peer's state or private-data store holds a NIM or name, and the `holderRef` pseudonyms exist only on the peers that are members of the collection (the UnivB peer holds nothing of `holders_ITBMSP`), and (5) the peer logs show the erasure (`Purging private data ... key=byDiploma~...`) after `PurgeHolder`.

```
== 1. every block on the channel (decoded from the peer's ledger)
scanned 22 blocks (185433 bytes of raw block data) for 18 sensitive strings
  absent  135139571 ... absent  Budi Santoso ... absent  Rizky Pratama
  private collection holders_ITBMSP    : 38 hashed write(s) in blocks, no plaintext keys or values
RESULT: no sensitive string appears in any block
PASS  blocks contain none of the 18 sample NIMs, names or holderRef values
== 2. public world state (queries as itb-reader)
PASS  world-state records, history, oracle keys and anchors contain none of the sample values
== 4. raw files on disk: block store, and where the holderRef values live
PASS  peer-univb state and private-data stores: no NIM or name (only pseudonymous holderRef in collection members)
      peer-itb        holders_UnivBMSP  (member=no ) holderRef of a active diploma: absent
      peer-regulator  holders_UnivBMSP  (member=yes) holderRef of a active diploma: PRESENT
      peer-univb      holders_ITBMSP    (member=no ) holderRef of a active diploma: absent
PRIVACY CHECK: PASS
```

LevelDB keeps old bytes in its log files until compaction, so a purged `holderRef` can still appear in a data file ("PRESENT" for the purged diploma) even though the peer no longer serves it; section 5 shows the purge itself.

## Running the application against it (backend, oracle, SIAKAD mock)

```sh
make native-app-up       # builds and starts siakad-mock :8091, oracle :8090, token helper :8180, Go backend :8080
make native-app-down
```

`app.sh up` registers the oracle's public key on the ledger (`register-oracle-key.sh`, see below) and starts the backend with the REAL Fabric Gateway client (`FABRIC_MOCK` unset) and an in-memory store (`ALLOW_MEMORY_STORE=1`, no PostgreSQL). There is no Keycloak here and the backend's authentication is not bypassed: `tools/tokens` (own module, throwaway) serves a JWKS and mints ES256 test tokens in the shape Keycloak would, and the backend validates them through its unmodified production path (`OIDC_ISSUER`, `OIDC_JWKS_URL`).

```sh
T=$(bash native-fabric/app.sh token institution-registrar ITBMSP)     # or institution-admin, regulator-admin, student "" <nim>
curl -s -X POST localhost:8080/api/v1/diplomas -H "Authorization: Bearer $T" -H 'Content-Type: application/json' \
  -d '{"claims":{"name":"Budi Santoso","nim":"13520001","program":"Teknik Informatika","graduationDate":"2024-07-20","certificateNumber":"ITB/2024/IJZ/000101"}}'
# -> 201 {"diplomaId":"9b83...","status":"ACTIVE","documentHash":"80b9...", ...}   and a new block in `inspect.sh follow`
```

Verified this way against the native network (see the report at the end): issue (ITB and UnivB), PDF download and public `POST /verify` (VALID, tampered digest INVALID, after revoke REVOKED), revoke, replace (version 2, old SUPERSEDED), student view, admin issuer and oracle-key lists, oracle refusing a claims mismatch (`E_ATTESTATION_NOT_GRADUATED`/`CLAIMS_MISMATCH`), chaincode errors mapped to HTTP (404 `E_NOT_FOUND`), and a Regulator-peer outage: the write answers `502 E_UPSTREAM_UNAVAILABLE` with a recoverable row, public verification keeps working, and after the peer is back the reconciler turns the stuck row `ACTIVE` by itself.

### Which Fabric identity the backend uses per REST role

| Caller (token) | REST | Fabric identity (MSP) | Chaincode call |
|---|---|---|---|
| `institution-registrar`, `msp=ITBMSP` / `UnivBMSP` | `POST /diplomas` | `itb-registrar` / `univb-registrar` | `IssueDiploma` |
| `institution-admin`, own `msp` | `POST /diplomas/{id}/revoke`, `/replace`, erasure | `itb-issuerAdmin` / `univb-issuerAdmin` | `RevokeDiploma`, `ReplaceDiploma`, `PurgeHolder` |
| `regulator-admin` | `/admin/issuers`, `/admin/oracle-keys`, `/admin/audit`, regulator erasure, periodic anchor job | `regulator-governanceAdmin` (RegulatorMSP) | `RegisterIssuer`, `SetIssuerEnabled`, `RegisterOracleKey`, `RevokeOracleKey`, `AnchorAuditLog`, `PurgeHolder` |
| anonymous, share links, students, all reads | `POST /verify`, `/share/...`, `GET /me/diplomas`, lists | `itb-reader` (ITBMSP, `FABRIC_READER_MSP`) | evaluate `VerifyDiploma`, `ReadDiploma`, `ReadOracleKeys`, `GetDiplomaHistory`, `ReadAuditAnchors` |

The gateway peer is the identity's own org peer; its discovery pulls in the other endorsers (Regulator plus issuer) that the policy needs.

### Registering the oracle key (Regulator step)

```sh
bash native-fabric/register-oracle-key.sh              # ITBMSP and UnivBMSP
bash native-fabric/register-oracle-key.sh ITBMSP       # one issuer
make native-fabric-register-oracle-key ISSUER=UnivBMSP
```

Reads the oracle's `GET $ORACLE_URL/keys` (default `http://localhost:8090`), registers the issuer if needed, then submits `RegisterOracleKey` as `regulator-governanceAdmin` endorsed by the Regulator and the issuer's peers. Idempotent. `app.sh up` runs it for you. (The backend can also do it through `POST /admin/oracle-keys` with a `regulator-admin` token.)

### Environment for the backend (`backend.env.example`)

Source it from bash: `set -a; . native-fabric/backend.env.example; set +a`. It sets (dev values only):

| Variable | Value |
|---|---|
| `FABRIC_MOCK` | unset (real Gateway client) |
| `FABRIC_CRYPTO_DIR` | `<repo>/native-fabric/run/organizations` |
| `FABRIC_CHANNEL`, `FABRIC_CHAINCODE` | `diplomas`, `diploma-registry` |
| `FABRIC_PEER_ENDPOINT_ITBMSP`, `_REGULATORMSP`, `_UNIVBMSP` | `localhost:7051`, `localhost:8051`, `localhost:9051` |
| `FABRIC_TLS_NAME_ITB`, `_REGULATOR`, `_UNIVB` | `peer0.itb.local`, `peer0.regulator.local`, `peer0.univb.local` |
| `FABRIC_READER_MSP`, `KNOWN_ISSUER_MSPS` | `ITBMSP`, `ITBMSP,UnivBMSP` |
| `ORACLE_URL`, `ORACLE_API_KEY`, `ORACLE_MOCK` | `http://localhost:8090`, `dev-oracle-api-key-change-me`, unset |
| `OIDC_ISSUER`, `OIDC_AUDIENCE`, `OIDC_JWKS_URL` | `http://localhost:8180/realms/ijazah`, `backend`, `http://localhost:8180/jwks` (replace with Keycloak's when you have it) |
| `DATABASE_URL`, `ALLOW_MEMORY_STORE` | empty, `1` (or point `DATABASE_URL` at a PostgreSQL you run natively) |
| `AUDIT_SALT`, `AUDIT_ANCHOR_INTERVAL` | dev salt, `2m` (the anchor job writes `AnchorAuditLog` blocks) |
| `LISTEN_ADDR`, `FRONTEND_URL`, `CORS_ORIGINS` | `:8080`, `http://localhost:5173` |

The oracle (`ORACLE_ADDR=127.0.0.1:8090`, `ORACLE_API_KEY` above, `ORACLE_HOLDER_KEY`, `ORACLE_CLAIMS_KEY`, `ORACLE_KEY_ID=oracle-key-1`, `SIAKAD_URL=http://127.0.0.1:8091`) and siakad-mock (`SIAKAD_API_KEY`, seed `siakad-mock/data/students.json`) are configured in `app.sh`.

## Suggested order for a recorded demo

1. `make native-fabric-reset && make native-fabric-up && make native-fabric-deploy` (a fresh ledger; skip `smoke`, or run it with `SMOKE_ARGS=--no-anchor`).
2. `make native-app-up`.
3. Terminal A: `make native-fabric-inspect ARGS=follow`. Terminal B: drive the UI or the curl commands above; each issue, revoke or replace appears as a block with caller, function, endorsers and validation code.
4. `make native-fabric-inspect ARGS="tx <txid>"`, `... ARGS="state <diplomaId>"`, `... ARGS="history <diplomaId>"`, `... ARGS=logs` for details; `... ARGS=privacy-check` to show no personal data on the ledger.
5. `make native-app-down && make native-fabric-down`.

## Troubleshooting

- `port NNNN is in use`: another program holds a port from the table above. Free it, or `make native-fabric-down` if it is a leftover of this stack. `lsof -nP -iTCP:7051 -sTCP:LISTEN` shows who.
- `up` fails at enrollment: `make native-fabric-reset` and retry. CA logs: `inspect.sh logs ca`.
- `peer-<org> did not become healthy`: `inspect.sh logs peer <org>`. A common first-run cause is a leftover half-initialized `run/data`: reset.
- Chaincode errors `connection refused` or timeouts on invoke: `status` must list `cc-itb`, `cc-regulator`, `cc-univb`; after a reboot run `up` (it restarts them from `run/cc.env`). The package ID in `run/cc.env` must be the one `peer lifecycle chaincode queryinstalled` shows.
- First write after a restart can take a few seconds (Raft leader election, the peer re-dialling the chaincode). The smoke test retries.
- `ENDORSEMENT_POLICY_FAILURE` or `MVCC_READ_CONFLICT` in `inspect.sh blocks` are real validation outcomes, not tool errors: the first means the endorsements did not satisfy the policy (a peer was down or the wrong peers were asked), the second means two transactions touched the same key in one block.
- `verify-chain` reports a mismatch: the backend's in-memory audit log is empty after a restart while the on-chain anchors persist. Reset the ledger for a clean demo or use PostgreSQL.
- Nothing is left running after `down`; check with `ps aux | grep native-fabric/bin` and `lsof -nP -iTCP -sTCP:LISTEN | grep -E ':(70|80|90)[0-9][0-9]'`.

## Known limits

- One orderer by default, so no ordering fault tolerance; `ORDERERS=3` gives the Raft quorum behaviour of the Docker topology.
- Chaincode connections are not TLS-protected (localhost only).
- One peer per org: if the Regulator peer is down, writes stop by design of the endorsement policy.
- The ports and identities are the dev ones from `contracts/identities.md`; dev passwords (`<name>pw`) are throwaway values.
- Binaries are darwin-arm64; checksums are pinned from a verified download, not from an upstream checksum file.
