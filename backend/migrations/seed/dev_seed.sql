-- data dev, bukan migrasi. jalanin manual pake `make db-seed` atau psql -f.
-- semua orangnya fiktif dan disamain sama lulusan di siakad-mock. keycloak_sub sengaja kosong soalnya dicocokin dari nim. aman diulang

INSERT INTO graduates (nim, name, program, graduation_date, certificate_number, issuer_msp) VALUES
    ('13521001', 'Mahasiswa Uji Satu',  'Teknik Informatika',            DATE '2025-07-15', 'ITB/IJZ/2025/000001', 'ITBMSP'),
    ('13521002', 'Mahasiswa Uji Dua',   'Teknik Informatika',            DATE '2025-07-15', 'ITB/IJZ/2025/000002', 'ITBMSP'),
    ('13521003', 'Mahasiswa Uji Tiga',  'Sistem dan Teknologi Informasi', DATE '2025-07-15', 'ITB/IJZ/2025/000003', 'ITBMSP'),
    ('13520010', 'Alumni Uji Sepuluh',  'Teknik Elektro',                DATE '2021-10-02', 'ITB/IJZ/2021/000010', 'ITBMSP'),
    ('18221001', 'Mahasiswa Uji B-Satu','Manajemen',                     DATE '2025-08-20', 'UNIVB/IJZ/2025/000001', 'UnivBMSP')
ON CONFLICT (nim) DO NOTHING;
