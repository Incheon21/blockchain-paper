-- Schema assertions. Run on a THROWAWAY database after all up migrations (+ optionally the seed):
--   psql -v ON_ERROR_STOP=1 -f backend/migrations/tests/schema_assertions.sql <db>
-- Everything runs inside one transaction that is rolled back. Raises on the first failed assertion.
BEGIN;

CREATE OR REPLACE FUNCTION pg_temp.expect_fail(stmt text, expected_state text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    BEGIN
        EXECUTE stmt;
    EXCEPTION WHEN OTHERS THEN
        IF SQLSTATE = expected_state THEN RETURN; END IF;
        RAISE EXCEPTION 'statement failed with %, expected %: % [%]', SQLSTATE, expected_state, stmt, SQLERRM;
    END;
    RAISE EXCEPTION 'statement unexpectedly succeeded: %', stmt;
END $$;

INSERT INTO graduates (nim, name, program, graduation_date, certificate_number, issuer_msp)
VALUES ('T0000001', 'Test Holder', 'Test Program', DATE '2025-01-01', 'T/1', 'ITBMSP'),
       ('T0000002', 'Test Holder Two', 'Test Program', DATE '2025-01-01', 'T/2', 'ITBMSP');

-- nim unique
SELECT pg_temp.expect_fail($$INSERT INTO graduates (nim,name,program,graduation_date,certificate_number,issuer_msp) VALUES ('T0000001','x','x',now(),'T/9','ITBMSP')$$, '23505');

INSERT INTO diplomas_offchain (diploma_id, issuer_msp, nim, certificate_number, document_hash)
VALUES ('dip-aaaaaaaa', 'ITBMSP', 'T0000001', 'T/1', repeat('a', 64)),
       ('dip-bbbbbbbb', 'ITBMSP', 'T0000002', 'T/2', repeat('b', 64));

-- FK: unknown nim rejected; bad status rejected; bad hash rejected; version chain enforced
SELECT pg_temp.expect_fail($$INSERT INTO diplomas_offchain (diploma_id,issuer_msp,nim,certificate_number,document_hash) VALUES ('dip-cccccccc','ITBMSP','NOPE0001','T/3',repeat('c',64))$$, '23503');
SELECT pg_temp.expect_fail($$UPDATE diplomas_offchain SET status='WEIRD' WHERE diploma_id='dip-aaaaaaaa'$$, '23514');
SELECT pg_temp.expect_fail($$UPDATE diplomas_offchain SET document_hash='XYZ' WHERE diploma_id='dip-aaaaaaaa'$$, '23514');
SELECT pg_temp.expect_fail($$UPDATE diplomas_offchain SET version=2 WHERE diploma_id='dip-aaaaaaaa'$$, '23514');
SELECT pg_temp.expect_fail($$UPDATE diplomas_offchain SET status='ACTIVE' WHERE diploma_id='dip-aaaaaaaa'$$, '23514');  -- needs issued_tx_id
SELECT pg_temp.expect_fail($$UPDATE diplomas_offchain SET status='SUPERSEDED', issued_tx_id='tx' WHERE diploma_id='dip-aaaaaaaa'$$, '23514'); -- needs replaced_by

-- pdf_blobs: sha256 must match bytes
SELECT pg_temp.expect_fail($$INSERT INTO pdf_blobs (diploma_id, bytes, sha256) VALUES ('dip-aaaaaaaa', '\x25504446'::bytea, repeat('0',64))$$, '23514');
INSERT INTO pdf_blobs (diploma_id, bytes, sha256) VALUES ('dip-aaaaaaaa', '\x25504446'::bytea, encode(sha256('\x25504446'::bytea),'hex'));

-- outbox: state CHECK, attestation required, one in-flight per diploma, challenge unique
INSERT INTO issuance_outbox (diploma_id, challenge) VALUES ('dip-aaaaaaaa', 'ch-1');
SELECT pg_temp.expect_fail($$UPDATE issuance_outbox SET state='BOGUS'$$, '23514');
SELECT pg_temp.expect_fail($$UPDATE issuance_outbox SET state='ATTESTED'$$, '23514');
SELECT pg_temp.expect_fail($$INSERT INTO issuance_outbox (diploma_id, challenge) VALUES ('dip-aaaaaaaa', 'ch-2')$$, '23505');
SELECT pg_temp.expect_fail($$INSERT INTO issuance_outbox (diploma_id, challenge) VALUES ('dip-bbbbbbbb', 'ch-1')$$, '23505');
UPDATE issuance_outbox SET state='ATTESTED', attestation='{"keyId":"k","payload":"p","signature":"s"}';
SELECT pg_temp.expect_fail($$UPDATE issuance_outbox SET state='COMMITTED'$$, '23514'); -- needs tx_id
UPDATE issuance_outbox SET state='COMMITTED', tx_id='tx1';
-- after COMMITTED a new in-flight row is allowed again
INSERT INTO issuance_outbox (diploma_id, challenge, operation) VALUES ('dip-aaaaaaaa', 'ch-3', 'REPLACE');

-- share tokens
SELECT pg_temp.expect_fail($$INSERT INTO share_tokens (token_hash, diploma_id, created_by_sub, expires_at) VALUES (decode(repeat('11',32),'hex'),'dip-aaaaaaaa','sub', now() - interval '1 hour')$$, '23514');
SELECT pg_temp.expect_fail($$INSERT INTO share_tokens (token_hash, diploma_id, created_by_sub, expires_at) VALUES (decode(repeat('11',32),'hex'),'dip-aaaaaaaa','sub', now() + interval '800 hours')$$, '23514');
SELECT pg_temp.expect_fail($$INSERT INTO share_tokens (token_hash, diploma_id, created_by_sub, expires_at) VALUES (decode('11','hex'),'dip-aaaaaaaa','sub', now() + interval '1 hour')$$, '23514');
INSERT INTO share_tokens (token_hash, diploma_id, created_by_sub, expires_at) VALUES (decode(repeat('11',32),'hex'),'dip-aaaaaaaa','sub', now() + interval '1 hour');
SELECT pg_temp.expect_fail($$INSERT INTO share_tokens (token_hash, diploma_id, created_by_sub, expires_at) VALUES (decode(repeat('11',32),'hex'),'dip-bbbbbbbb','sub', now() + interval '1 hour')$$, '23505');

-- audit: append via function, chain verifies, append-only enforced
SELECT append_verification_audit('anonymous', 'dip-aaaaaaaa', 'ITBMSP', 'VALID');
SELECT append_verification_audit('a1b2c3d4e5f60718', 'dip-aaaaaaaa', 'ITBMSP', 'REVOKED');
SELECT append_verification_audit('anonymous', 'unknown-id-1', 'ITBMSP', 'NOT_FOUND');
DO $$ BEGIN
    IF (SELECT count(*) FROM verification_audit) <> 3 THEN RAISE EXCEPTION 'expected 3 audit rows'; END IF;
    IF verify_audit_chain() IS NOT NULL THEN RAISE EXCEPTION 'chain should be intact, bad seq %', verify_audit_chain(); END IF;
    IF (SELECT prev_hash FROM verification_audit ORDER BY seq LIMIT 1) <> decode(repeat('00',32),'hex') THEN RAISE EXCEPTION 'genesis prev_hash'; END IF;
    IF (SELECT prev_hash FROM verification_audit WHERE seq = (SELECT min(seq)+1 FROM verification_audit)) <> (SELECT hash FROM verification_audit ORDER BY seq LIMIT 1) THEN RAISE EXCEPTION 'link'; END IF;
END $$;
SELECT pg_temp.expect_fail($$UPDATE verification_audit SET verdict='VALID'$$, '23001');
SELECT pg_temp.expect_fail($$DELETE FROM verification_audit$$, '23001');
SELECT pg_temp.expect_fail($$TRUNCATE verification_audit CASCADE$$, '23001');
SELECT pg_temp.expect_fail($$SELECT append_verification_audit('someone@example.com', 'dip-aaaaaaaa', 'ITBMSP', 'VALID')$$, '23514'); -- no e-mail-like actor
SELECT pg_temp.expect_fail($$SELECT append_verification_audit('anonymous', 'dip-aaaaaaaa', 'ITBMSP', 'MAYBE')$$, '23514');
-- tampering (bypassing the trigger as superuser) is detected
ALTER TABLE verification_audit DISABLE TRIGGER verification_audit_append_only;
UPDATE verification_audit SET verdict='INVALID' WHERE seq = (SELECT min(seq)+1 FROM verification_audit);
ALTER TABLE verification_audit ENABLE TRIGGER verification_audit_append_only;
DO $$ BEGIN
    IF verify_audit_chain() IS DISTINCT FROM (SELECT min(seq)+1 FROM verification_audit) THEN RAISE EXCEPTION 'tamper not detected, got %', verify_audit_chain(); END IF;
END $$;

-- anchors
INSERT INTO audit_anchors (seq, head_hash, count, tx_id) SELECT max(seq), (SELECT hash FROM verification_audit ORDER BY seq DESC LIMIT 1), count(*), 'txA' FROM verification_audit;
SELECT pg_temp.expect_fail($$UPDATE audit_anchors SET tx_id='x'$$, '23001');
SELECT pg_temp.expect_fail($$DELETE FROM audit_anchors$$, '23001');
SELECT pg_temp.expect_fail($$INSERT INTO audit_anchors (seq, head_hash, count, tx_id) VALUES (999999, decode(repeat('00',32),'hex'), 1, 'x')$$, '23503');

-- erasure: blocked while in flight, then clears personal data but keeps the diploma record
INSERT INTO erasure_requests (diploma_id, requested_by_sub, requested_by_role) VALUES ('dip-aaaaaaaa', 'admin-sub', 'regulator-admin');
SELECT pg_temp.expect_fail($$INSERT INTO erasure_requests (diploma_id, requested_by_sub, requested_by_role) VALUES ('dip-aaaaaaaa', 's', 'regulator-admin')$$, '23505');
SELECT pg_temp.expect_fail($$UPDATE erasure_requests SET state='COMPLETED'$$, '23514');
SELECT pg_temp.expect_fail($$SELECT erase_holder_offchain('dip-aaaaaaaa')$$, '55006'); -- REPLACE outbox row still DRAFT
UPDATE issuance_outbox SET state='FAILED' WHERE state='DRAFT';
DO $$ BEGIN
    IF erase_holder_offchain('dip-aaaaaaaa') <> 1 THEN RAISE EXCEPTION 'erase count'; END IF;
    IF EXISTS (SELECT 1 FROM graduates WHERE nim='T0000001') THEN RAISE EXCEPTION 'graduate not deleted'; END IF;
    IF EXISTS (SELECT 1 FROM pdf_blobs WHERE diploma_id='dip-aaaaaaaa') THEN RAISE EXCEPTION 'pdf not deleted'; END IF;
    IF EXISTS (SELECT 1 FROM share_tokens WHERE diploma_id='dip-aaaaaaaa') THEN RAISE EXCEPTION 'token not deleted'; END IF;
    IF EXISTS (SELECT 1 FROM issuance_outbox WHERE diploma_id='dip-aaaaaaaa') THEN RAISE EXCEPTION 'outbox not deleted'; END IF;
    IF NOT EXISTS (SELECT 1 FROM diplomas_offchain WHERE diploma_id='dip-aaaaaaaa' AND nim IS NULL AND erased_at IS NOT NULL AND document_hash = repeat('a',64)) THEN RAISE EXCEPTION 'diploma record not preserved/nulled'; END IF;
    IF NOT EXISTS (SELECT 1 FROM graduates WHERE nim='T0000002') THEN RAISE EXCEPTION 'other graduate must remain'; END IF;
    IF erase_holder_offchain('dip-aaaaaaaa') <> 0 THEN RAISE EXCEPTION 'erase must be idempotent'; END IF;
END $$;
UPDATE erasure_requests SET state='COMPLETED', completed_at=now();

ROLLBACK;
\echo ALL SCHEMA ASSERTIONS PASSED
