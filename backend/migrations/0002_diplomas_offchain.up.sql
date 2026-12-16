-- 0002_diplomas_offchain: off-chain mirror/index of on-chain diploma records.
-- Rows are created as PENDING at issuance start and flipped to ACTIVE once the Fabric tx is committed.
-- On-chain data is authoritative; this table is a query/ownership index.

CREATE TABLE diplomas_offchain (
    diploma_id         text        PRIMARY KEY,
    issuer_msp         text        NOT NULL,
    -- Nullable on purpose: right-to-erasure deletes the graduates row and the FK sets this to NULL,
    -- while the diploma record itself (hash, status, tx id) is kept.
    nim                text        REFERENCES graduates (nim) ON DELETE SET NULL ON UPDATE CASCADE,
    certificate_number text        NOT NULL,
    version            integer     NOT NULL DEFAULT 1,
    status             text        NOT NULL DEFAULT 'PENDING',
    -- lowercase hex SHA-256 of the final PDF bytes (equals pdf_blobs.sha256 for the same diploma)
    document_hash      text        NOT NULL,
    issued_tx_id       text,
    issued_at          timestamptz,
    replaces           text        REFERENCES diplomas_offchain (diploma_id),
    replaced_by        text        REFERENCES diplomas_offchain (diploma_id),
    backfill           boolean     NOT NULL DEFAULT false,
    erased_at          timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT diplomas_offchain_id_format CHECK (diploma_id ~ '^[A-Za-z0-9._-]{8,128}$'),
    CONSTRAINT diplomas_offchain_msp_format CHECK (issuer_msp ~ '^[A-Za-z0-9]+MSP$'),
    CONSTRAINT diplomas_offchain_version_pos CHECK (version >= 1),
    CONSTRAINT diplomas_offchain_status_chk CHECK (status IN ('PENDING', 'ACTIVE', 'REVOKED', 'SUPERSEDED')),
    CONSTRAINT diplomas_offchain_hash_hex CHECK (document_hash ~ '^[0-9a-f]{64}$'),
    CONSTRAINT diplomas_offchain_no_self_replace CHECK (replaces IS DISTINCT FROM diploma_id AND replaced_by IS DISTINCT FROM diploma_id),
    -- version 1 has no predecessor; version > 1 must point at its predecessor
    CONSTRAINT diplomas_offchain_version_chain CHECK ((version = 1) = (replaces IS NULL)),
    CONSTRAINT diplomas_offchain_superseded_has_successor CHECK (status <> 'SUPERSEDED' OR replaced_by IS NOT NULL),
    CONSTRAINT diplomas_offchain_committed_has_tx CHECK (status = 'PENDING' OR issued_tx_id IS NOT NULL)
);
-- backfill rows (D12) go through the normal issue flow, so they also carry issued_tx_id once committed.

CREATE UNIQUE INDEX diplomas_offchain_cert_version_key ON diplomas_offchain (issuer_msp, certificate_number, version);
CREATE INDEX diplomas_offchain_nim_idx ON diplomas_offchain (nim) WHERE nim IS NOT NULL;
CREATE INDEX diplomas_offchain_issuer_status_idx ON diplomas_offchain (issuer_msp, status, created_at DESC);
CREATE INDEX diplomas_offchain_replaces_idx ON diplomas_offchain (replaces) WHERE replaces IS NOT NULL;
CREATE INDEX diplomas_offchain_replaced_by_idx ON diplomas_offchain (replaced_by) WHERE replaced_by IS NOT NULL;
CREATE INDEX diplomas_offchain_hash_idx ON diplomas_offchain (document_hash);

CREATE TRIGGER diplomas_offchain_set_updated_at BEFORE UPDATE ON diplomas_offchain
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
