-- outbox terbit/ganti biar crash di tengah jalan masih bisa dilanjut
--   DRAFT -> ATTESTED -> SUBMITTED -> COMMITTED | FAILED
-- reconciler ngambil baris yang masih DRAFT, ATTESTED, atau SUBMITTED

CREATE TABLE issuance_outbox (
    id          bigserial   PRIMARY KEY,
    diploma_id  text        NOT NULL REFERENCES diplomas_offchain (diploma_id) ON DELETE CASCADE,
    operation   text        NOT NULL DEFAULT 'ISSUE',
    reason_code text,                       -- reasonCode buat ReplaceDiploma
    state       text        NOT NULL DEFAULT 'DRAFT',
    -- challenge sekali pake, dicek juga di chaincode
    challenge   text        NOT NULL,
    -- envelope {keyId,payload,signature}, klaimnya cuma digest
    attestation jsonb,
    tx_id       text,
    last_error  text,
    attempts    integer     NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT issuance_outbox_state_chk CHECK (state IN ('DRAFT', 'ATTESTED', 'SUBMITTED', 'COMMITTED', 'FAILED')),
    CONSTRAINT issuance_outbox_operation_chk CHECK (operation IN ('ISSUE', 'REPLACE')),
    CONSTRAINT issuance_outbox_attempts_chk CHECK (attempts >= 0),
    CONSTRAINT issuance_outbox_challenge_key UNIQUE (challenge),
    CONSTRAINT issuance_outbox_attestation_obj CHECK (attestation IS NULL OR jsonb_typeof(attestation) = 'object'),
    CONSTRAINT issuance_outbox_attested_has_attestation CHECK (state NOT IN ('ATTESTED', 'SUBMITTED', 'COMMITTED') OR attestation IS NOT NULL),
    CONSTRAINT issuance_outbox_committed_has_tx CHECK (state <> 'COMMITTED' OR tx_id IS NOT NULL)
);

-- satu ijazah maksimal satu operasi yang lagi jalan
CREATE UNIQUE INDEX issuance_outbox_inflight_key ON issuance_outbox (diploma_id) WHERE state IN ('DRAFT', 'ATTESTED', 'SUBMITTED');
CREATE INDEX issuance_outbox_reconcile_idx ON issuance_outbox (state, updated_at) WHERE state IN ('DRAFT', 'ATTESTED', 'SUBMITTED');
CREATE INDEX issuance_outbox_diploma_idx ON issuance_outbox (diploma_id);
CREATE INDEX issuance_outbox_tx_idx ON issuance_outbox (tx_id) WHERE tx_id IS NOT NULL;

CREATE TRIGGER issuance_outbox_set_updated_at BEFORE UPDATE ON issuance_outbox
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
