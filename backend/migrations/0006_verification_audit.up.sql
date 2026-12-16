-- 0006_verification_audit: append-only, hash-chained log of verification requests + periodic on-chain anchors.
-- NO personal data: only a pseudonymous actor, the opaque diploma id, the issuer MSP and the verdict.

CREATE TABLE verification_audit (
    seq             bigserial   PRIMARY KEY,
    prev_hash       bytea       NOT NULL,  -- hash of the previous row; 32 zero bytes for the first row
    hash            bytea       NOT NULL,  -- see audit_entry_hash()
    actor_pseudonym text        NOT NULL,  -- 'anonymous' or an HMAC of the Keycloak sub; never a name/email
    diploma_id      text        NOT NULL,  -- opaque id; deliberately NOT a foreign key (log must outlive erasure)
    issuer_msp      text        NOT NULL,
    verdict         text        NOT NULL,
    at              timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT verification_audit_prev_len CHECK (octet_length(prev_hash) = 32),
    CONSTRAINT verification_audit_hash_len CHECK (octet_length(hash) = 32),
    CONSTRAINT verification_audit_hash_key UNIQUE (hash),
    -- two rows can never claim the same predecessor, so the chain cannot fork
    CONSTRAINT verification_audit_prev_key UNIQUE (prev_hash),
    CONSTRAINT verification_audit_verdict_chk CHECK (verdict IN ('VALID', 'INVALID', 'REVOKED', 'SUPERSEDED', 'NOT_FOUND', 'INCONCLUSIVE')),
    -- character allow-lists keep free text (names, e-mails, NIMs with spaces/@) out of the log
    CONSTRAINT verification_audit_actor_chk CHECK (actor_pseudonym ~ '^[A-Za-z0-9_:-]{1,128}$'),
    CONSTRAINT verification_audit_diploma_chk CHECK (diploma_id ~ '^[A-Za-z0-9._-]{1,128}$'),
    CONSTRAINT verification_audit_msp_chk CHECK (issuer_msp ~ '^[A-Za-z0-9]{1,64}$')
);

CREATE INDEX verification_audit_diploma_idx ON verification_audit (diploma_id, seq);
CREATE INDEX verification_audit_at_idx ON verification_audit (at);

CREATE TABLE audit_anchors (
    seq       bigint      PRIMARY KEY REFERENCES verification_audit (seq),  -- last audit seq covered by this anchor
    head_hash bytea       NOT NULL,                                          -- verification_audit.hash at that seq
    count     bigint      NOT NULL,                                          -- number of audit rows with seq <= this seq
    tx_id     text        NOT NULL,                                          -- AnchorAuditLog transaction id
    at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT audit_anchors_head_len CHECK (octet_length(head_hash) = 32),
    CONSTRAINT audit_anchors_count_pos CHECK (count >= 1)
);

-- Append-only enforcement ---------------------------------------------------------------
CREATE OR REPLACE FUNCTION reject_modification() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% on % is not allowed: table is append-only', TG_OP, TG_TABLE_NAME
        USING ERRCODE = 'restrict_violation';
END;
$$;

CREATE TRIGGER verification_audit_append_only
    BEFORE UPDATE OR DELETE ON verification_audit
    FOR EACH ROW EXECUTE FUNCTION reject_modification();
CREATE TRIGGER verification_audit_no_truncate
    BEFORE TRUNCATE ON verification_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_modification();
CREATE TRIGGER audit_anchors_append_only
    BEFORE UPDATE OR DELETE ON audit_anchors
    FOR EACH ROW EXECUTE FUNCTION reject_modification();
CREATE TRIGGER audit_anchors_no_truncate
    BEFORE TRUNCATE ON audit_anchors
    FOR EACH STATEMENT EXECUTE FUNCTION reject_modification();

-- Hash chain -----------------------------------------------------------------------------
-- hash = SHA-256( prev_hash || lp(seq) || lp(actor_pseudonym) || lp(diploma_id) || lp(issuer_msp) || lp(verdict) || lp(at_micros) )
-- where lp(x) = decimal(byte length of UTF-8 x) || ':' || x, seq is decimal, at_micros is decimal
-- microseconds since the Unix epoch (UTC). Length prefixes make the encoding unambiguous.
-- Go reimplementation for verify-chain: see backend/migrations/README.md.
CREATE OR REPLACE FUNCTION audit_lp(p text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT octet_length(convert_to(p, 'UTF8'))::text || ':' || p
$$;

CREATE OR REPLACE FUNCTION audit_entry_hash(
    p_prev bytea, p_seq bigint, p_actor text, p_diploma text, p_msp text, p_verdict text, p_at timestamptz
) RETURNS bytea
LANGUAGE sql IMMUTABLE AS $$
    SELECT sha256(
        p_prev || convert_to(
            audit_lp(p_seq::text) || audit_lp(p_actor) || audit_lp(p_diploma) || audit_lp(p_msp) ||
            audit_lp(p_verdict) || audit_lp((floor(extract(epoch FROM p_at) * 1000000))::bigint::text),
            'UTF8')
    )
$$;

-- Serialised append: takes a transaction-level advisory lock so concurrent verifications cannot fork the chain.
-- Backend should call this instead of INSERTing directly. Returns the inserted row.
CREATE OR REPLACE FUNCTION append_verification_audit(
    p_actor text, p_diploma text, p_msp text, p_verdict text, p_at timestamptz DEFAULT clock_timestamp()
) RETURNS verification_audit
LANGUAGE plpgsql AS $$
DECLARE
    v_prev bytea;
    v_seq  bigint;
    v_at   timestamptz := date_trunc('microseconds', p_at);
    v_row  verification_audit;
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('verification_audit'));
    SELECT hash INTO v_prev FROM verification_audit ORDER BY seq DESC LIMIT 1;
    IF v_prev IS NULL THEN
        v_prev := decode(repeat('00', 32), 'hex');
    END IF;
    v_seq := nextval(pg_get_serial_sequence('verification_audit', 'seq'));
    INSERT INTO verification_audit (seq, prev_hash, hash, actor_pseudonym, diploma_id, issuer_msp, verdict, at)
    VALUES (v_seq, v_prev,
            audit_entry_hash(v_prev, v_seq, p_actor, p_diploma, p_msp, p_verdict, v_at),
            p_actor, p_diploma, p_msp, p_verdict, v_at)
    RETURNING * INTO v_row;
    RETURN v_row;
END;
$$;

-- Returns NULL if the whole chain is intact, otherwise the first seq whose link or hash is wrong.
-- Note: seq values may have gaps (rolled-back transactions consume sequence numbers); the chain is defined by prev_hash links.
CREATE OR REPLACE FUNCTION verify_audit_chain() RETURNS bigint
LANGUAGE sql STABLE AS $$
    SELECT min(seq) FROM (
        SELECT seq, prev_hash, hash, actor_pseudonym, diploma_id, issuer_msp, verdict, at,
               COALESCE(lag(hash) OVER (ORDER BY seq), decode(repeat('00', 32), 'hex')) AS expected_prev
        FROM verification_audit
    ) t
    WHERE prev_hash <> expected_prev
       OR hash <> audit_entry_hash(prev_hash, seq, actor_pseudonym, diploma_id, issuer_msp, verdict, at)
$$;
