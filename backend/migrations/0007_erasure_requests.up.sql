-- 0007_erasure_requests: right-to-erasure workflow (UU PDP). Holds NO personal data (no NIM, no name).
--   REQUESTED -> CHAIN_PURGED -> COMPLETED      (REJECTED / FAILED are terminal-ish; FAILED may be retried by the backend)

CREATE TABLE erasure_requests (
    id                bigserial   PRIMARY KEY,
    diploma_id        text        NOT NULL REFERENCES diplomas_offchain (diploma_id),
    requested_by_sub  text        NOT NULL,   -- Keycloak sub of the regulator/institution admin
    requested_by_role text        NOT NULL,
    reason            text,                    -- free text must not contain personal data; UI should warn
    state             text        NOT NULL DEFAULT 'REQUESTED',
    purge_tx_id       text,                    -- PurgeHolder transaction id
    reject_reason     text,                    -- e.g. legal retention obligation
    last_error        text,
    requested_at      timestamptz NOT NULL DEFAULT now(),
    completed_at      timestamptz,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT erasure_requests_state_chk CHECK (state IN ('REQUESTED', 'CHAIN_PURGED', 'COMPLETED', 'REJECTED', 'FAILED')),
    CONSTRAINT erasure_requests_role_chk CHECK (requested_by_role IN ('regulator-admin', 'institution-admin')),
    CONSTRAINT erasure_requests_completed_chk CHECK ((state = 'COMPLETED') = (completed_at IS NOT NULL)),
    CONSTRAINT erasure_requests_rejected_chk CHECK (state <> 'REJECTED' OR reject_reason IS NOT NULL)
);

CREATE UNIQUE INDEX erasure_requests_open_key ON erasure_requests (diploma_id) WHERE state IN ('REQUESTED', 'CHAIN_PURGED');
CREATE INDEX erasure_requests_state_idx ON erasure_requests (state, requested_at);

CREATE TRIGGER erasure_requests_set_updated_at BEFORE UPDATE ON erasure_requests
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Atomic off-chain erasure for the holder of a diploma. Call AFTER the on-chain PurgeHolder committed
-- (or in the same unit of work as the state change to CHAIN_PURGED/COMPLETED).
-- Effects: delete PDFs and share tokens of every diploma of that holder, delete finished outbox rows,
-- delete the graduates row (diplomas_offchain.nim becomes NULL via FK), stamp erased_at.
-- Diploma records themselves (hash, status, tx ids, versions) are kept so verification keeps working.
-- Returns the number of diplomas affected. Raises if an issuance is still in flight.
CREATE OR REPLACE FUNCTION erase_holder_offchain(p_diploma_id text) RETURNS integer
LANGUAGE plpgsql AS $$
DECLARE
    v_nim text;
    v_ids text[];
BEGIN
    SELECT nim INTO v_nim FROM diplomas_offchain WHERE diploma_id = p_diploma_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'diploma % not found', p_diploma_id USING ERRCODE = 'no_data_found';
    END IF;
    IF v_nim IS NULL THEN
        -- already erased: idempotent
        UPDATE diplomas_offchain SET erased_at = COALESCE(erased_at, now()) WHERE diploma_id = p_diploma_id;
        RETURN 0;
    END IF;
    SELECT array_agg(diploma_id) INTO v_ids FROM diplomas_offchain WHERE nim = v_nim;
    IF EXISTS (SELECT 1 FROM issuance_outbox WHERE diploma_id = ANY (v_ids) AND state IN ('DRAFT', 'ATTESTED', 'SUBMITTED')) THEN
        RAISE EXCEPTION 'issuance still in flight for holder of %', p_diploma_id USING ERRCODE = 'object_in_use';
    END IF;
    DELETE FROM pdf_blobs WHERE diploma_id = ANY (v_ids);
    DELETE FROM share_tokens WHERE diploma_id = ANY (v_ids);
    DELETE FROM issuance_outbox WHERE diploma_id = ANY (v_ids);
    UPDATE diplomas_offchain SET erased_at = now() WHERE diploma_id = ANY (v_ids);
    DELETE FROM graduates WHERE nim = v_nim;   -- FK sets diplomas_offchain.nim to NULL
    RETURN COALESCE(array_length(v_ids, 1), 0);
END;
$$;
