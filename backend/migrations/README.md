# backend/migrations

Plain SQL migrations for PostgreSQL 16, golang-migrate naming (`NNNN_name.up.sql` / `.down.sql`). Owned by WS6; the Go code in `backend/` (WS4) consumes these names, so treat table/column/function names as a stable interface (change only via a NEW numbered migration).

```sh
# golang-migrate CLI (what infra/docker-compose.app.yml runs in the one-shot `migrate` container)
migrate -path backend/migrations -database "$DATABASE_URL" up
migrate -path backend/migrations -database "$DATABASE_URL" down 1
# dev data (NOT a migration, idempotent)
psql "$DATABASE_URL" -f backend/migrations/seed/dev_seed.sql
# schema assertions, on a THROWAWAY database only (run in one rolled-back transaction)
psql -q -o /dev/null -v ON_ERROR_STOP=1 -f backend/migrations/tests/schema_assertions.sql "$THROWAWAY_DATABASE_URL"
```

`DATABASE_URL` example (dev): `postgres://ijazah:ijazah-dev-password@localhost:5432/ijazah?sslmode=disable`.

## Where personal data lives

Only `graduates` (name, NIM, program, ...) and `pdf_blobs.bytes` (the PDF). `verification_audit`, `audit_anchors`, `issuance_outbox`, `erasure_requests` hold none. Nothing in this schema is written to the ledger by itself.

## Tables

| Table | Key | Purpose |
|---|---|---|
| `graduates` | `id`, UNIQUE `nim` | Holder data. `keycloak_sub` nullable (students are matched by the `nim` claim). UNIQUE `(issuer_msp, certificate_number)`, UNIQUE partial `keycloak_sub`. |
| `diplomas_offchain` | `diploma_id` | Off-chain index of on-chain records. `nim` FK -> `graduates(nim)` `ON DELETE SET NULL` (erasure). `status` in `PENDING, ACTIVE, REVOKED, SUPERSEDED`. `replaces` / `replaced_by` self FKs. UNIQUE `(issuer_msp, certificate_number, version)`. |
| `pdf_blobs` | `diploma_id` (FK, cascade) | `bytes bytea`, `sha256` lowercase hex (CHECK: equals `sha256(bytes)`), `size_bytes` generated. |
| `issuance_outbox` | `id` | Issue/replace state machine. `state` CHECK `DRAFT, ATTESTED, SUBMITTED, COMMITTED, FAILED`. `operation` `ISSUE` or `REPLACE`. `attestation jsonb` is NOT NULL from ATTESTED on; `tx_id` NOT NULL for COMMITTED. UNIQUE `challenge`. At most one in-flight (`DRAFT/ATTESTED/SUBMITTED`) row per diploma. |
| `share_tokens` | `id`, UNIQUE `token_hash` | `token_hash bytea` = SHA-256(raw token), 32 bytes. `expires_at` must be after `created_at` and at most 720 h later. Valid = `revoked_at IS NULL AND expires_at > now()`. |
| `verification_audit` | `seq` bigserial | Append-only hash chain (trigger rejects UPDATE/DELETE/TRUNCATE). |
| `audit_anchors` | `seq` (FK -> `verification_audit`) | `head_hash`, `count`, `tx_id` of the `AnchorAuditLog` tx. Append-only too. |
| `erasure_requests` | `id` | Erasure workflow, no personal data. States `REQUESTED, CHAIN_PURGED, COMPLETED, REJECTED, FAILED`. One open request per diploma. |

### Conventions WS4 must follow

- `diplomas_offchain.document_hash`, `pdf_blobs.sha256`: lowercase hex SHA-256 (64 chars). `diploma_id`: 8..128 chars of `[A-Za-z0-9._-]`. `issuer_msp` like `ITBMSP`.
- Issue flow in one DB tx: insert `diplomas_offchain` (`PENDING`), `pdf_blobs`, `issuance_outbox` (`DRAFT`, with its `challenge`). After Fabric commit: outbox `COMMITTED` + `tx_id`, diploma `ACTIVE` + `issued_tx_id` + `issued_at`. `ACTIVE/REVOKED/SUPERSEDED` require `issued_tx_id`.
- Replace: new row with `version = old.version + 1`, `replaces = old.diploma_id` (version 1 must have `replaces IS NULL`, version > 1 must not). On commit set the old row `status='SUPERSEDED', replaced_by=<new id>` and the new row `ACTIVE`.
- Revoke is a single ledger tx and does not use the outbox; just update `diplomas_offchain.status = 'REVOKED'`.
- Outbox does not store plaintext claims; the reconciler rebuilds them from `graduates` (via `diplomas_offchain.nim`). A replace with corrected claims therefore should `UPDATE graduates` (or insert the corrected row) in the same tx as the new `PENDING` diploma.
- `updated_at` is maintained by trigger on `graduates`, `diplomas_offchain`, `issuance_outbox`, `erasure_requests`.

### Verification audit hash chain

Always append through the function (it takes an advisory lock, so concurrent verifications cannot fork the chain):

```sql
SELECT * FROM append_verification_audit(actor_pseudonym, diploma_id, issuer_msp, verdict [, at]);
```

`actor_pseudonym` matches `[A-Za-z0-9_:-]{1,128}` (use `anonymous` or a hex HMAC of the Keycloak `sub`; e-mails/names are rejected by CHECK). `diploma_id` must match `[A-Za-z0-9._-]{1,128}` (validate user input before logging a `NOT_FOUND`). `verdict` in `VALID, INVALID, REVOKED, SUPERSEDED, NOT_FOUND, INCONCLUSIVE`.

Hash definition (so the Go `verify-chain` can recompute without SQL; verified against a Python reimplementation):

```
hash = SHA-256( prev_hash || utf8( lp(seq) || lp(actor_pseudonym) || lp(diploma_id) || lp(issuer_msp) || lp(verdict) || lp(at_micros) ) )
lp(x) = <decimal UTF-8 byte length of x> ":" x       seq, at_micros are decimal strings
at_micros = microseconds since Unix epoch (UTC); prev_hash of the first row = 32 zero bytes
```

`SELECT verify_audit_chain();` returns NULL if intact, else the first bad `seq`. `seq` may have gaps (rolled-back transactions burn sequence values); order and linkage are by `seq` / `prev_hash`.

Anchoring: after `AnchorAuditLog(headHash, count)` commits, `INSERT INTO audit_anchors (seq, head_hash, count, tx_id)` with `seq = max(seq)` covered, `head_hash = hash` at that seq, `count = count(*) WHERE seq <= that`.

Triggers stop UPDATE/DELETE/TRUNCATE by anyone, but the table owner can disable triggers. In production run the backend with a role that is NOT the owner and only has `SELECT` on the audit tables plus `EXECUTE` on `append_verification_audit` (and `INSERT` on `audit_anchors`).

### Erasure

`SELECT erase_holder_offchain(diploma_id);` (after on-chain `PurgeHolder`): deletes `pdf_blobs`, `share_tokens`, outbox rows and the `graduates` row of the diploma's holder (all that holder's diplomas), stamps `diplomas_offchain.erased_at`, and `diplomas_offchain.nim` becomes NULL through the FK. Diploma records (hash, status, tx ids, versions) stay so verification still works. Raises `object_in_use` if an issuance for that holder is in flight; idempotent for an already erased diploma. The `verification_audit` rows are not touched (they hold only pseudonyms and opaque ids). Keycloak user deletion is the backend's job.

## Dev seed

`seed/dev_seed.sql` inserts synthetic graduates (NIMs `13521001..13521003`, `13520010`, `18221001`) matching the siakad-mock GRADUATED set. `keycloak_sub` stays NULL: students are linked by NIM (`nim` claim of the Keycloak user `student-2001` = `13521001`, `student-2002` = `13521002`).

## Verified

All 7 up and down migrations apply cleanly on PostgreSQL 16.10 (up, down, up again), the seed is idempotent, and `tests/schema_assertions.sql` passes.
