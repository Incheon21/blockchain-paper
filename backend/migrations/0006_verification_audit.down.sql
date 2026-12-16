DROP FUNCTION IF EXISTS verify_audit_chain();
DROP FUNCTION IF EXISTS append_verification_audit(text, text, text, text, timestamptz);
DROP TABLE IF EXISTS audit_anchors;
DROP TABLE IF EXISTS verification_audit;
DROP FUNCTION IF EXISTS audit_entry_hash(bytea, bigint, text, text, text, text, timestamptz);
DROP FUNCTION IF EXISTS audit_lp(text);
DROP FUNCTION IF EXISTS reject_modification();
