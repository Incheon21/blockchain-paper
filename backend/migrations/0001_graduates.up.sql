-- 0001_graduates: off-chain personal data of diploma holders.
-- This is the ONLY place (besides pdf_blobs content) where name/NIM live. Nothing here goes on-chain.

CREATE OR REPLACE FUNCTION set_updated_at() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$;

CREATE TABLE graduates (
    id                 bigserial   PRIMARY KEY,
    nim                text        NOT NULL,
    name               text        NOT NULL,
    program            text        NOT NULL,
    graduation_date    date        NOT NULL,
    certificate_number text        NOT NULL,
    issuer_msp         text        NOT NULL,
    -- Keycloak subject. Usually NULL: the backend matches students by the `nim` token claim.
    -- It may be filled on first login to speed up lookups.
    keycloak_sub       text,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT graduates_nim_key UNIQUE (nim),
    CONSTRAINT graduates_nim_format CHECK (nim ~ '^[0-9A-Za-z._-]{3,32}$'),
    CONSTRAINT graduates_name_nonblank CHECK (btrim(name) <> ''),
    CONSTRAINT graduates_msp_format CHECK (issuer_msp ~ '^[A-Za-z0-9]+MSP$')
);

CREATE UNIQUE INDEX graduates_keycloak_sub_key ON graduates (keycloak_sub) WHERE keycloak_sub IS NOT NULL;
CREATE UNIQUE INDEX graduates_issuer_cert_key ON graduates (issuer_msp, certificate_number);

CREATE TRIGGER graduates_set_updated_at BEFORE UPDATE ON graduates
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
