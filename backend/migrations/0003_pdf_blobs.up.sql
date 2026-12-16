-- 0003_pdf_blobs: the issued PDF bytes (contain personal data; deleted on erasure).

CREATE TABLE pdf_blobs (
    diploma_id text        PRIMARY KEY REFERENCES diplomas_offchain (diploma_id) ON DELETE CASCADE,
    bytes      bytea       NOT NULL,
    sha256     text        NOT NULL,
    size_bytes integer     GENERATED ALWAYS AS (octet_length(bytes)) STORED,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pdf_blobs_nonempty CHECK (octet_length(bytes) > 0),
    CONSTRAINT pdf_blobs_sha256_hex CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    -- the stored digest must really be the digest of the stored bytes
    CONSTRAINT pdf_blobs_sha256_matches CHECK (sha256 = encode(sha256(bytes), 'hex'))
);

-- Large values: keep the heap row small, do not compress already-compressed PDFs twice.
ALTER TABLE pdf_blobs ALTER COLUMN bytes SET STORAGE EXTERNAL;
