-- isi pdf ijazah, ada data pribadinya jadi ikut dihapus

CREATE TABLE pdf_blobs (
    diploma_id text        PRIMARY KEY REFERENCES diplomas_offchain (diploma_id) ON DELETE CASCADE,
    bytes      bytea       NOT NULL,
    sha256     text        NOT NULL,
    size_bytes integer     GENERATED ALWAYS AS (octet_length(bytes)) STORED,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pdf_blobs_nonempty CHECK (octet_length(bytes) > 0),
    CONSTRAINT pdf_blobs_sha256_hex CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    -- digest-nya harus beneran hash dari isi file
    CONSTRAINT pdf_blobs_sha256_matches CHECK (sha256 = encode(sha256(bytes), 'hex'))
);

-- file gede disimpen di luar baris, ga usah dikompres lagi
ALTER TABLE pdf_blobs ALTER COLUMN bytes SET STORAGE EXTERNAL;
