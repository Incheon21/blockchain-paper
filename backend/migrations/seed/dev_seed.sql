-- DEV ONLY seed. NOT a migration: apply manually after migrations (`make db-seed` or psql -f).
-- All people are synthetic ("Mahasiswa Uji ..."); NIMs/certificate numbers are fake.
-- Mirrors the graduates in siakad-mock's seed (GRADUATED set). Students are linked to Keycloak
-- by NIM (the `nim` token claim), so keycloak_sub is intentionally left NULL; the backend may
-- fill it on first login. Idempotent: safe to run repeatedly.

INSERT INTO graduates (nim, name, program, graduation_date, certificate_number, issuer_msp) VALUES
    ('13521001', 'Mahasiswa Uji Satu',  'Teknik Informatika',            DATE '2025-07-15', 'ITB/IJZ/2025/000001', 'ITBMSP'),
    ('13521002', 'Mahasiswa Uji Dua',   'Teknik Informatika',            DATE '2025-07-15', 'ITB/IJZ/2025/000002', 'ITBMSP'),
    ('13521003', 'Mahasiswa Uji Tiga',  'Sistem dan Teknologi Informasi', DATE '2025-07-15', 'ITB/IJZ/2025/000003', 'ITBMSP'),
    ('13520010', 'Alumni Uji Sepuluh',  'Teknik Elektro',                DATE '2021-10-02', 'ITB/IJZ/2021/000010', 'ITBMSP'),
    ('18221001', 'Mahasiswa Uji B-Satu','Manajemen',                     DATE '2025-08-20', 'UNIVB/IJZ/2025/000001', 'UnivBMSP')
ON CONFLICT (nim) DO NOTHING;
