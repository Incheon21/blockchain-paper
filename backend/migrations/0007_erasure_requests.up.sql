-- permintaan hapus data (uu pdp), ga nyimpen nim atau nama
--   REQUESTED -> CHAIN_PURGED -> COMPLETED   (bisa juga REJECTED / FAILED, yang FAILED boleh diulang)

CREATE TABLE erasure_requests (
    id                bigserial   PRIMARY KEY,
    diploma_id        text        NOT NULL REFERENCES diplomas_offchain (diploma_id),
    requested_by_sub  text        NOT NULL,   -- sub keycloak admin regulator/institusi
    requested_by_role text        NOT NULL,
    reason            text,                    -- jangan diisi data pribadi
    state             text        NOT NULL DEFAULT 'REQUESTED',
    purge_tx_id       text,                    -- tx id PurgeHolder
    reject_reason     text,                    -- misalnya kewajiban nyimpen arsip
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

-- hapus semua data off-chain satu pemegang, panggil ABIS PurgeHolder commit.
-- pdf, link berbagi, outbox, sama data lulusannya dihapus. catatan ijazahnya tetep ada biar masih bisa diverifikasi.
-- balikin jumlah ijazah yang kena, error kalo masih ada penerbitan yang jalan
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
        -- udah pernah dihapus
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
    DELETE FROM graduates WHERE nim = v_nim;   -- fk bikin diplomas_offchain.nim jadi NULL
    RETURN COALESCE(array_length(v_ids, 1), 0);
END;
$$;
