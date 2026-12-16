-- 0004_issuance_outbox: durable state machine for issue/replace so a crash between oracle, submit and commit is recoverable.
--   DRAFT -> ATTESTED -> SUBMITTED -> COMMITTED | FAILED   (FAILED reachable from any non-terminal state)
-- The reconciler picks rows with state IN ('DRAFT','ATTESTED','SUBMITTED') by (state, updated_at).

CREATE TABLE issuance_outbox (
    id          bigserial   PRIMARY KEY,
    diploma_id  text        NOT NULL REFERENCES diplomas_offchain (diploma_id) ON DELETE CASCADE,
    operation   text        NOT NULL DEFAULT 'ISSUE',
    reason_code text,                       -- ReplaceDiploma reasonCode
    state       text        NOT NULL DEFAULT 'DRAFT',
    -- single-use oracle challenge; also the anti-replay key checked by the chaincode
    challenge   text        NOT NULL,
    -- signed envelope {keyId,payload,signature}; carries claimsDigest only, no plaintext claims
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

-- at most one in-flight operation per diploma
CREATE UNIQUE INDEX issuance_outbox_inflight_key ON issuance_outbox (diploma_id) WHERE state IN ('DRAFT', 'ATTESTED', 'SUBMITTED');
CREATE INDEX issuance_outbox_reconcile_idx ON issuance_outbox (state, updated_at) WHERE state IN ('DRAFT', 'ATTESTED', 'SUBMITTED');
CREATE INDEX issuance_outbox_diploma_idx ON issuance_outbox (diploma_id);
CREATE INDEX issuance_outbox_tx_idx ON issuance_outbox (tx_id) WHERE tx_id IS NOT NULL;

CREATE TRIGGER issuance_outbox_set_updated_at BEFORE UPDATE ON issuance_outbox
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
