-- 0005_share_tokens: holder-created, time-limited, revocable links. Only the SHA-256 of the token is stored.

CREATE TABLE share_tokens (
    id             bigserial   PRIMARY KEY,
    token_hash     bytea       NOT NULL,   -- sha256(raw token), 32 bytes
    diploma_id     text        NOT NULL REFERENCES diplomas_offchain (diploma_id) ON DELETE CASCADE,
    created_by_sub text        NOT NULL,   -- Keycloak subject of the student (pseudonymous)
    created_at     timestamptz NOT NULL DEFAULT now(),
    expires_at     timestamptz NOT NULL,
    revoked_at     timestamptz,
    CONSTRAINT share_tokens_token_hash_key UNIQUE (token_hash),
    CONSTRAINT share_tokens_hash_len CHECK (octet_length(token_hash) = 32),
    CONSTRAINT share_tokens_expiry_after_create CHECK (expires_at > created_at),
    -- openapi: expiresInHours <= 720
    CONSTRAINT share_tokens_max_lifetime CHECK (expires_at <= created_at + interval '720 hours')
);

CREATE INDEX share_tokens_diploma_idx ON share_tokens (diploma_id);
CREATE INDEX share_tokens_owner_idx ON share_tokens (created_by_sub, created_at DESC);
CREATE INDEX share_tokens_expiry_idx ON share_tokens (expires_at) WHERE revoked_at IS NULL;
