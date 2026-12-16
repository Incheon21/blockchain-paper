# Chaincode API (FROZEN, change only via coordinator)

Chaincode `diploma-registry`, Go, `fabric-contract-api-go`, CCaaS. Existing transactions keep their behavior unless noted. Roles come from the CA attribute `role`; MSP ID from the caller identity, never from arguments. Bootstrap governance MSP constant becomes `RegulatorMSP`.

## Endorsement (D2)

Chaincode-level: `AND('RegulatorMSP.peer', OR('ITBMSP.peer','UnivBMSP.peer'))`. Diploma keys additionally get a state-based policy `AND(<issuerMSP>.peer, RegulatorMSP.peer)` set at creation (applies to later revoke/replace). Governance transactions are therefore endorsed by Regulator plus one issuer peer; document this.

## Data model changes

`Diploma` gains `version` (int, 1 for new, old.version+1 for a replacement) and `attestationDigest` (hex SHA-256 of the attestation payload bytes used at issuance). `SchemaVersion` becomes 2. New record `OracleKey {issuerMSP, keyId, publicKey(base64), registeredAt, revokedAt?}`.

## Transactions

| Tx | Args | Transient | Caller | Effect |
|---|---|---|---|---|
| `RegisterIssuer` | `mspId` | | Regulator `governanceAdmin` | unchanged |
| `SetIssuerEnabled` | `mspId, enabled` | | Regulator `governanceAdmin` | unchanged |
| `ReadIssuer` | `mspId` | | any | unchanged |
| `RegisterOracleKey` | `issuerMSP, keyId, publicKeyB64` | | Regulator `governanceAdmin` | issuer must exist; Ed25519 32-byte key; keyId unique per issuer; event `OracleKeyChanged` |
| `RevokeOracleKey` | `issuerMSP, keyId` | | Regulator `governanceAdmin` | sets `revokedAt` (tx timestamp); a revoked key never verifies |
| `ReadOracleKeys` | `issuerMSP` | | any | list of OracleKey |
| `IssueDiploma` | `diplomaId, documentHash` | `attestation` (envelope JSON) | `registrar`, enabled issuer | verify ISSUE attestation (binding to caller MSP, diplomaId, documentHash; status `GRADUATED`; freshness vs tx timestamp; keys from ledger; challenge unused, then stored); holder uniqueness via PDC (below); create ACTIVE `version=1`; set SBE; event `DiplomaIssued` |
| `RevokeDiploma` | `diplomaId, reasonCode` | | `issuerAdmin`, own | unchanged, plus frees the holder slot in PDC; event `DiplomaRevoked` |
| `ReplaceDiploma` | `oldId, newId, newHash, reasonCode` | `attestation` | `issuerAdmin`, enabled | as before; new attestation must be an ISSUE attestation for `newId/newHash` whose `holderRef` equals the old record's holder; new `version = old+1`; event `DiplomaReplaced` |
| `ReadDiploma` | `issuerMSP, diplomaId` | | any | unchanged |
| `VerifyDiploma` | `issuerMSP, diplomaId, candidateHash` | | any | unchanged (separate facts, no combined "valid"); response adds `version` |
| `GetDiplomaHistory` | `issuerMSP, diplomaId` | | any | `GetHistoryForKey` mapped to `[{txId, timestamp, status, version, isDelete}]` (no personal data exists to leak) |
| `AnchorAuditLog` | `headHash, count` | | Regulator `governanceAdmin` | append-only record `anchor~<seq>`; event `AuditAnchored` |
| `ReadAuditAnchors` | | | any | list |
| `PurgeHolder` | `diplomaId` | | Regulator `governanceAdmin` OR own `issuerAdmin` | `PurgePrivateData` for the holder entries tied to that diploma (right to erasure); diploma record untouched |

## Private data (D7)

Per-issuer collections `holders_ITBMSP` (members ITB + Regulator) and `holders_UnivBMSP` (UnivB + Regulator); `collections_config.json` in `chaincode/`. Entries: `holder~<holderRef>` -> active diplomaId; `byDiploma~<diplomaId>` -> holderRef. `IssueDiploma` rejects when `holder~<holderRef>` already maps to an ACTIVE diploma. Replace updates the mapping; revoke deletes the `holder~` entry but keeps `byDiploma~`. Unit tests must show the NIM-derived data never appears in the public write set.

## Errors

Return plain errors whose message starts with a stable code, so the backend can map them: `E_UNAUTHORIZED`, `E_ISSUER_DISABLED`, `E_ISSUER_UNKNOWN`, `E_BAD_ARGUMENT`, `E_EXISTS`, `E_NOT_FOUND`, `E_INVALID_STATE`, `E_ATTESTATION_<OUTCOME>` (e.g. `E_ATTESTATION_BAD_SIGNATURE`, `E_ATTESTATION_NOT_GRADUATED`, `E_ATTESTATION_CHALLENGE_REUSED`), `E_HOLDER_HAS_ACTIVE`.

## Events (payload JSON, no personal data)

`IssuerChanged{mspId,enabled}`, `OracleKeyChanged{issuerMSP,keyId,revoked}`, `DiplomaIssued{issuerMSP,diplomaId,version}`, `DiplomaRevoked{issuerMSP,diplomaId,reasonCode}`, `DiplomaReplaced{issuerMSP,oldId,newId,version}`, `AuditAnchored{seq,headHash,count}`. Chaincode allows one event per transaction; replacement emits only `DiplomaReplaced`.

## Determinism

No `time.Now`, randomness, network, filesystem, or map-iteration-order dependence in chaincode. Time = `GetTxTimestamp`.
