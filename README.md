# Sistem Verifikasi Ijazah Digital Berbasis Hyperledger Fabric

Aplikasi terdesentralisasi (dApp) untuk menerbitkan, memverifikasi, mencabut, dan mengoreksi ijazah digital. Beberapa universitas penerbit dan satu regulator berbagi ledger di private chain Hyperledger Fabric. Ledger menyimpan hash dan status ijazah, sedangkan oracle memeriksa status kelulusan ke sistem akademik kampus (SIAKAD).

## Daftar isi

1. [Deskripsi aplikasi](#1-deskripsi-aplikasi)
2. [System requirement](#2-system-requirement)
3. [Menjalankan private chain](#3-menjalankan-private-chain)
4. [Deployment smart contract](#4-deployment-smart-contract)
5. [Deployment dan integrasi oracle](#5-deployment-dan-integrasi-oracle)
6. [Menjalankan aplikasi dan video demonstrasi](#6-menjalankan-aplikasi-dan-video-demonstrasi)
7. [Struktur repository](#7-struktur-repository)
8. [Pengujian](#8-pengujian)
9. [Referensi antarmuka](#9-referensi-antarmuka)
10. [Batasan](#10-batasan)
11. [Pemecahan masalah](#11-pemecahan-masalah)
12. [Lampiran: Penggunaan AI](#lampiran-penggunaan-ai)

**Mulai cepat** (macOS Apple silicon, tanpa Docker): perintah berikut menjalankan private chain, smart contract, oracle, backend, frontend, dan data contoh sekaligus.

```sh
make doctor                # periksa prasyarat
make demo-native-fabric    # lalu buka http://localhost:5173
```

## 1. Deskripsi aplikasi

### Masalah dan solusi

Ijazah palsu sulit dikenali karena pemeriksa harus menghubungi kampus satu per satu. Aplikasi ini menjawab dua pertanyaan saat sebuah PDF ijazah diperiksa:

1. Apakah berkasnya sama persis dengan yang dicatat penerbit? Jawabannya berasal dari hash SHA-256 di ledger.
2. Apakah pemegangnya masih tercatat lulus di sistem akademik? Jawabannya berasal dari atestasi yang ditandatangani oracle.

### Fitur per pengguna

| Pengguna | Fitur |
|---|---|
| Verifikator (tanpa akun) | Memeriksa ijazah dengan PDF dan nomor ijazah, atau lewat QR dan tautan berbagi |
| Registrar institusi | Menerbitkan ijazah dan mengunduh PDF |
| Admin institusi | Mencabut dan mengoreksi ijazah, menghapus data pribadi pemegang |
| Mahasiswa | Melihat ijazah sendiri, membuat dan mencabut tautan berbagi |
| Regulator | Mengelola penerbit dan kunci oracle, memeriksa jejak audit dan riwayat transaksi |

### Arsitektur

```mermaid
flowchart LR
  U[Browser<br/>React + TypeScript] -->|REST| B[Backend<br/>Go]
  B -->|Fabric Gateway| F
  B -->|minta atestasi| O[Oracle<br/>Go, Ed25519]
  O -->|REST| S[SIAKAD<br/>mock]
  B --- D[(PostgreSQL atau memori<br/>PDF dan data pribadi)]
  K[Keycloak atau DEV_AUTH] -.->|JWT| B
  subgraph F[Private chain Hyperledger Fabric, channel diplomas]
    P1[Peer ITB]
    P2[Peer Regulator]
    P3[Peer UnivB]
    R[Orderer Raft]
    C[[Chaincode diploma-registry]]
  end
```

**Alur penerbitan**

1. Registrar mengisi data lulusan. Backend membuat PDF final (dengan QR), lalu menghitung hash-nya.
2. Oracle membandingkan nama, NIM, program studi, tanggal lulus, dan nomor ijazah dengan SIAKAD, lalu menandatangani atestasi.
3. Backend mengirim transaksi `IssueDiploma` beserta atestasi. Chaincode memverifikasi tanda tangan oracle dengan kunci yang terdaftar di ledger, lalu mencatat hash ijazah.

**Alur verifikasi**

Browser menghitung hash PDF dan hanya mengirim hash tersebut, sehingga PDF tidak pernah diunggah. Backend mencocokkannya dengan ledger, meminta atestasi baru dari oracle, lalu memberi salah satu putusan berikut.

| Putusan | Arti |
|---|---|
| `VALID` | Berkas cocok, ijazah aktif, dan pemegang tercatat lulus |
| `INVALID` | Berkas berbeda dari yang diterbitkan, atau pemegang tidak tercatat lulus |
| `REVOKED` | Ijazah sudah dicabut |
| `SUPERSEDED` | Ijazah sudah diganti dengan versi baru |
| `NOT_FOUND` | Nomor ijazah tidak ada di ledger |
| `INCONCLUSIVE` | Oracle tidak dapat memberi bukti yang sah. Ini tidak berarti ijazahnya palsu |

### Data on-chain dan off-chain

| Data | Lokasi |
|---|---|
| ID ijazah, hash PDF, penerbit, status, versi, waktu | On-chain |
| Daftar penerbit, kunci publik oracle, challenge terpakai, anchor log audit | On-chain |
| Pseudonim pemegang (HMAC dari NIM) | Private data collection; blok hanya memuat hash-nya |
| Nama, NIM, program studi, tanggal lulus, berkas PDF | Off-chain |

Rancangan lengkap dan alasannya ada di [SMART_CONTRACT_PLAN.md](SMART_CONTRACT_PLAN.md).

## 2. System requirement

Ada dua cara menjalankan private chain. **Jalur native adalah jalur utama** dan sudah diuji sampai selesai. Jalur Docker tersedia sebagai alternatif, tetapi deployment chaincode di jalur ini belum pernah diuji sampai selesai.

| Kebutuhan | Native (utama) | Docker (alternatif) |
|---|---|---|
| Sistem operasi | macOS Apple silicon (arm64) | macOS atau Linux dengan Docker dan Compose v2 |
| RAM | 8 GB; jaringan dan layanan memakai sekitar 320 MB, build Go butuh lebih | Minimal 4 GB dialokasikan untuk Docker |
| CPU | Diuji pada 8 core | Minimal 4 core untuk Docker |
| Disk | Sekitar 130 MB untuk binary Fabric, ditambah dependensi Go dan npm | Beberapa GB untuk image |

| Perangkat lunak | Versi | Keterangan |
|---|---|---|
| Go | 1.26 | Chaincode, oracle, backend, SIAKAD mock |
| Node.js dan npm | 20.19 atau lebih baru | Frontend |
| Git, GNU Make, `bash`, `curl`, `openssl`, `lsof` | Bawaan macOS cukup | Skrip |
| Python 3 | Opsional | Hanya untuk penerbitan massal |
| Hyperledger Fabric | 2.5.9 | Diunduh otomatis dan diperiksa dengan SHA-256 |
| Fabric CA | 1.5.12 | Diunduh otomatis dan diperiksa dengan SHA-256 |

Koneksi internet dibutuhkan saat pertama kali dijalankan. Pada platform selain macOS arm64, gunakan jalur Docker atau sesuaikan URL dan checksum di [native-fabric/versions.env](native-fabric/versions.env) (belum diuji).

```sh
git clone https://github.com/Incheon21/blockchain-paper.git
cd blockchain-paper
make doctor
```

## 3. Menjalankan private chain

Jaringan terdiri dari tiga organisasi pada channel `diplomas`:

| Organisasi | MSP | Peran | Peer | CA | Orderer |
|---|---|---|---|---|---|
| ITB | `ITBMSP` | Penerbit | 7051 | 7054 | 7050 |
| Regulator | `RegulatorMSP` | Pengawas, ikut menyetujui setiap penulisan | 8051 | 8054 | 8050 (*) |
| UnivB | `UnivBMSP` | Penerbit kedua (fiktif) | 9051 | 9054 | 9050 (*) |

(*) Jalur native memakai satu orderer Raft secara default. Orderer Regulator dan UnivB aktif dengan `ORDERERS=3` atau pada jalur Docker.

### Jalur native (tanpa Docker)

```sh
make native-fabric-up
```

Perintah ini mengunduh binary Fabric (hanya pertama kali), menjalankan tiga Fabric CA, membuat identitas X.509, menjalankan orderer dan tiga peer, membuat channel `diplomas`, lalu menggabungkan semua peer ke channel.

Periksa hasilnya:

```sh
make native-fabric-status                   # proses, memori, channel
make native-fabric-inspect ARGS="info"      # tinggi blok dan hash terakhir
```

| Perintah | Fungsi |
|---|---|
| `ORDERERS=3 make native-fabric-up` | Memakai tiga orderer Raft (jalankan `make native-fabric-reset` dulu bila jaringan sudah pernah dibuat) |
| `make native-fabric-down` | Menghentikan jaringan; data ledger tetap disimpan |
| `make native-fabric-reset` | Menghentikan jaringan dan **menghapus** ledger serta identitas |

Data ledger berada di `native-fabric/run/data/` dan log proses di `native-fabric/run/logs/`. Keduanya tidak masuk Git.

### Jalur Docker

```sh
make network-up                  # 3 CA, 3 orderer Raft, 3 peer, 3 CouchDB, channel
bash network/network.sh status
make network-down                # menghapus container, volume, dan identitas
```

Jangan menjalankan kedua jalur bersamaan karena port-nya sama.

## 4. Deployment smart contract

Smart contract `diploma-registry` ditulis dalam Go dan dijalankan sebagai Chaincode-as-a-Service (CCaaS), satu proses per organisasi. Pastikan private chain sudah berjalan.

```sh
make native-fabric-deploy        # jalur native
make cc-deploy                   # jalur Docker
```

Tahapan yang dijalankan:

1. Membangun chaincode dari [chaincode/](chaincode/).
2. Membuat paket CCaaS untuk tiap organisasi dan memasangnya di peer masing-masing (`peer lifecycle chaincode install`).
3. Menjalankan proses chaincode tiap organisasi (port 9991, 9992, 9993 pada jalur native).
4. Menyetujui definisi chaincode dari ketiga organisasi (`approveformyorg`).
5. Melakukan commit definisi ke channel `diplomas` (`commit`).

Kebijakan endorsement yang dipasang mewajibkan persetujuan Regulator dan penerbit:

```text
AND('RegulatorMSP.peer', OR('ITBMSP.peer', 'UnivBMSP.peer'))
```

### Memastikan deployment berhasil

```sh
make native-fabric-status        # harus menampilkan diploma-registry, Version 1.0, Sequence 1
```

Untuk menguji dengan transaksi nyata (terbit, tolak, verifikasi, ganti, cabut, riwayat, hapus data, dan simulasi peer mati), jalankan smoke test **sebelum** aplikasi dijalankan:

```sh
make native-fabric-smoke SMOKE_ARGS=--no-anchor
```

Smoke test menambahkan data uji ke ledger. Jalankan `make native-fabric-reset` bila ingin kembali ke ledger kosong.

### Memperbarui smart contract

Naikkan `CC_VERSION` dan `CC_SEQUENCE` di [network/.env](network/.env), lalu jalankan kembali perintah deploy.

## 5. Deployment dan integrasi oracle

Oracle adalah layanan Go terpisah di antara blockchain dan SIAKAD. Chaincode tidak pernah memanggil API luar. Oracle menandatangani hasil pemeriksaan dengan Ed25519, lalu chaincode memverifikasi tanda tangan itu memakai kunci publik yang didaftarkan Regulator di ledger.

### Cara otomatis

Setelah private chain berjalan dan smart contract terpasang:

```sh
make native-app-up
```

Perintah ini menjalankan SIAKAD mock (8091) dan oracle (8090), mendaftarkan kunci oracle ke ledger, lalu menjalankan backend (8080) yang terhubung ke keduanya. Hentikan dengan `make native-app-down`.

### Cara manual

Gunakan `bash`, satu terminal per layanan, dan mulai dari folder utama repository.

**1. Jalankan sumber data (SIAKAD mock).**

```sh
cd siakad-mock
SIAKAD_API_KEY=dev-siakad-key-change-me go run ./cmd/siakad-mock
```

**2. Jalankan oracle.** Kunci Ed25519 dibuat otomatis saat pertama kali dijalankan.

```sh
cd oracle
export ORACLE_API_KEY=dev-oracle-api-key-change-me
export ORACLE_HOLDER_KEY=dev-holder-hmac-key-change-me
export ORACLE_CLAIMS_KEY=dev-claims-hmac-key-change-me
export SIAKAD_URL=http://localhost:8091
export SIAKAD_API_KEY=dev-siakad-key-change-me
go run ./cmd/oracle
```

**3. Uji oracle secara langsung.**

```sh
curl http://localhost:8090/healthz
curl http://localhost:8090/keys        # keyId dan kunci publik yang akan didaftarkan

curl -X POST http://localhost:8090/attest \
  -H 'Authorization: Bearer dev-oracle-api-key-change-me' \
  -H 'Content-Type: application/json' \
  -d '{"purpose":"ISSUE","issuerMSP":"ITBMSP","diplomaId":"uji-001",
       "documentDigest":"'$(openssl rand -hex 32)'","challenge":"'$(openssl rand -hex 32)'",
       "claims":{"name":"Budi Santoso","nim":"13520001","program":"Teknik Informatika",
                 "graduationDate":"2024-07-20","certificateNumber":"ITB/2024/IJZ/000101"}}'
```

Respons memuat `"academicStatus":"GRADUATED"`. Bila nama diubah, hasilnya menjadi `NOT_GRADUATED` dengan alasan `CLAIMS_MISMATCH`.

**4. Daftarkan kunci oracle ke ledger sebagai Regulator.**

```sh
bash native-fabric/register-oracle-key.sh ITBMSP UnivBMSP
```

Skrip membaca `GET /keys`, mendaftarkan penerbit bila belum ada, lalu mengirim transaksi `RegisterOracleKey`. Jika kunci oracle diganti, pakai `ORACLE_KEY_ID` baru karena skrip melewati `keyId` yang sudah terdaftar.

**5. Hubungkan backend ke oracle dan ledger.** Nilai `ORACLE_URL` dan `ORACLE_API_KEY` sudah ada di berkas contoh.

```sh
set -a; . native-fabric/backend.env.example; set +a
cd backend && go run ./cmd/server
```

Untuk menguji lewat halaman web, gunakan `make demo-native-fabric` karena perintah itu juga menyiapkan frontend dan login demo.

### Konfigurasi oracle

| Variabel | Default | Fungsi |
|---|---|---|
| `ORACLE_ADDR` | `:8090` | Alamat layanan |
| `ORACLE_API_KEY` | wajib | Kunci akses yang dipakai backend |
| `ORACLE_HOLDER_KEY`, `ORACLE_CLAIMS_KEY` | wajib, minimal 16 byte, harus berbeda | Kunci HMAC untuk pseudonim pemegang dan ringkasan klaim |
| `ORACLE_KEY_ID` | `oracle-key-1` | ID kunci yang didaftarkan di ledger |
| `ORACLE_DATA_DIR` | folder konfigurasi pengguna | Tempat kunci privat dan data oracle |
| `ORACLE_ATTESTATION_TTL` | `2m` (maksimal `4m`) | Masa berlaku atestasi |
| `SIAKAD_URL`, `SIAKAD_API_KEY` | wajib | Alamat dan kunci API SIAKAD |
| `SIAKAD_URL_<MSP>` | kosong | SIAKAD khusus per penerbit, misalnya `SIAKAD_URL_UNIVBMSP` |

Untuk memakai SIAKAD sungguhan, sediakan API yang mengikuti [contracts/siakad.openapi.yaml](contracts/siakad.openapi.yaml), lalu ubah `SIAKAD_URL`. Semua nilai `dev-...` di atas hanya untuk pengembangan lokal.

## 6. Menjalankan aplikasi dan video demonstrasi

### Video demonstrasi

<!-- TODO: ganti baris di bawah dengan tautan video, misalnya: [Tonton video demonstrasi](https://youtu.be/XXXX) -->
> **Tautan video: belum diisi.**

### Menjalankan aplikasi lengkap

```sh
make demo-native-fabric           # mulai semuanya
make demo-native-fabric-follow    # terminal kedua: blok baru tampil langsung
make demo-native-fabric-stop      # berhenti
make demo-native-fabric-reset     # hapus ledger demo dan mulai dari nol
```

Penyimpanan backend pada mode ini berada di memori. Setelah `stop`, gunakan `reset` agar isi dasbor dan ledger kembali selaras.

| Layanan | Alamat |
|---|---|
| Aplikasi | http://localhost:5173 |
| Verifikasi publik | http://localhost:5173/verify |
| Panel SIAKAD mock | http://localhost:8091/demo |
| Backend | http://localhost:8080/healthz |
| Oracle | http://localhost:8090/keys |

Login demo tidak memakai kata sandi dan hanya dapat diakses dari komputer yang sama. Pilih salah satu akun di halaman Masuk:

| Akun | Peran |
|---|---|
| `itb-registrar1`, `univb-registrar1` | Registrar |
| `itb-admin1`, `univb-admin1` | Admin institusi |
| `regulator1` | Regulator |
| `student-2001`, `student-2002`, `student-2003` | Mahasiswa |

### Cara menggunakan

**Verifikasi ijazah.** Buka `/verify`, isi kode penerbit `ITBMSP` dan nomor ijazah, pilih PDF dari `demo/samples/`, lalu klik **Periksa ijazah**. Data awal setelah `reset`:

| Berkas contoh | Nomor ijazah | Hasil |
|---|---|---|
| `01-ijazah-asli-budi.pdf` | `ITB-2024-IJZ-000101` | `VALID` |
| `02-ijazah-dicabut-siti.pdf` | `ITB-2024-IJZ-000102` | `REVOKED` |
| `03-ijazah-lama-diganti-rizky.pdf` | `ITB-2023-IJZ-000055` | `SUPERSEDED` |
| `04-ijazah-pengganti-rizky.pdf` | `ITB-2023-IJZ-000055-v2` | `VALID` |
| `05-ijazah-DIEDIT.pdf` | `ITB-2024-IJZ-000101` | `INVALID` |
| PDF apa saja | `tidak-ada-0000` | `NOT_FOUND` |

**Penerbitan.** Masuk sebagai `itb-registrar1`, klik **Terbitkan ijazah**, pilih mahasiswa lulus dari **Isi dari SIAKAD**, lalu klik **Terbitkan**. Ubah satu huruf pada nama untuk melihat oracle menolak data yang tidak cocok.

**Pencabutan dan koreksi.** Masuk sebagai `itb-admin1`, lalu pilih **Cabut** atau **Koreksi** pada ijazah. Periksa ulang PDF-nya untuk melihat `REVOKED` atau `SUPERSEDED`.

**Berbagi ijazah.** Masuk sebagai `student-2001`, klik **Buat tautan berbagi**, lalu buka tautannya di jendela pribadi.

**Pengawasan.** Masuk sebagai `regulator1` untuk mengelola penerbit dan kunci oracle, melihat riwayat transaksi, dan memeriksa rantai audit.

**Perubahan status di SIAKAD.** Klik **Mengundurkan diri** pada Budi Santoso di panel SIAKAD, lalu periksa kembali berkas 01. Hasilnya menjadi `INVALID` tanpa perubahan di ledger.

### Melihat isi ledger

```sh
make native-fabric-inspect ARGS="blocks 20"                      # 20 blok terakhir
make native-fabric-inspect ARGS="tx <txid>"                      # satu transaksi
make native-fabric-inspect ARGS="history ITB-2024-IJZ-000101"    # riwayat satu ijazah
make native-fabric-inspect ARGS="privacy-check --term 'Budi Santoso' --term 13520001"
```

### Mode lain

| Perintah | Kegunaan |
|---|---|
| `make demo-native` | Seluruh aplikasi dengan ledger simulasi; hanya perlu Go dan Node.js |
| `make demo` | Seluruh aplikasi dengan ledger simulasi dan Keycloak di Docker |
| `make app-up` | Stack aplikasi di Docker (PostgreSQL, Keycloak). Atur `FABRIC_MOCK=0` di `infra/.env` untuk memakai ledger dari `make network-up` |
| `cd frontend && npm install && npm run dev:mock` | Hanya antarmuka dengan API tiruan |

## 7. Struktur repository

```text
.
├── chaincode/       Smart contract diploma-registry (Go) dan paket CCaaS
├── attestation/     Modul atestasi: tanda tangan dan verifikasi Ed25519
├── oracle/          Layanan oracle yang membandingkan data dengan SIAKAD
├── siakad-mock/     Tiruan sistem akademik dengan data fiktif
├── backend/         REST API, Fabric Gateway client, migrasi PostgreSQL
├── frontend/        Aplikasi web React + TypeScript (Vite)
├── native-fabric/   Private chain tanpa Docker, demo, smoke test, inspeksi ledger
├── network/         Private chain dengan Docker Compose
├── infra/           Keycloak, PostgreSQL, dan compose aplikasi
├── contracts/       Spesifikasi OpenAPI backend, oracle, dan SIAKAD
├── scripts/         Pemeriksaan prasyarat dan skrip bantu
├── demo/            Banner demo dan PDF contoh yang dibuat otomatis
├── Makefile         Titik masuk semua perintah
└── SMART_CONTRACT_PLAN.md   Rancangan smart contract dan rencana evaluasi
```

## 8. Pengujian

```sh
make check                                    # format, unit test, go vet, Dockerfile
make native-fabric-smoke                      # 26 pemeriksaan pada jaringan Fabric nyata
cd frontend && npm ci && npm test             # unit test antarmuka
```

`make check` tidak menjalankan jaringan atau container. Test penyimpanan PostgreSQL hanya berjalan bila `TEST_DATABASE_URL` diisi dengan database sementara yang sudah dimigrasikan.

## 9. Referensi antarmuka

Spesifikasi REST tersedia dalam format OpenAPI: [backend](contracts/backend.openapi.yaml), [oracle](contracts/oracle.openapi.yaml), dan [SIAKAD](contracts/siakad.openapi.yaml).

### Transaksi smart contract

| Transaksi | Argumen | Pemanggil |
|---|---|---|
| `RegisterIssuer` | `mspId` | Regulator `governanceAdmin` |
| `SetIssuerEnabled` | `mspId, enabled` | Regulator `governanceAdmin` |
| `RegisterOracleKey` | `issuerMSP, keyId, publicKeyB64` | Regulator `governanceAdmin` |
| `RevokeOracleKey` | `issuerMSP, keyId` | Regulator `governanceAdmin` |
| `IssueDiploma` | `diplomaId, documentHash` + transient `attestation` | `registrar` dari penerbit aktif |
| `RevokeDiploma` | `diplomaId, reasonCode` | `issuerAdmin`, ijazah sendiri |
| `ReplaceDiploma` | `oldId, newId, newHash, reasonCode` + transient `attestation` | `issuerAdmin` dari penerbit aktif |
| `AnchorAuditLog` | `headHash, count` | Regulator `governanceAdmin` |
| `PurgeHolder` | `diplomaId` | Regulator `governanceAdmin` atau `issuerAdmin` penerbitnya |
| `ReadIssuer`, `ReadOracleKeys` | `mspId` / `issuerMSP` | Semua anggota channel |
| `ReadDiploma`, `GetDiplomaHistory` | `issuerMSP, diplomaId` | Semua anggota channel |
| `VerifyDiploma` | `issuerMSP, diplomaId, candidateHash` | Semua anggota channel |
| `ReadAuditAnchors` | tidak ada | Semua anggota channel |

- **Alasan pencabutan atau penggantian:** `ADMIN_ERROR`, `FRAUD_CONFIRMED`, `DOCUMENT_REISSUED`.
- **Kode galat:** `E_UNAUTHORIZED`, `E_ISSUER_DISABLED`, `E_ISSUER_UNKNOWN`, `E_BAD_ARGUMENT`, `E_EXISTS`, `E_NOT_FOUND`, `E_INVALID_STATE`, `E_HOLDER_HAS_ACTIVE`, `E_ATTESTATION_<HASIL>`, dan `E_INTERNAL`.
- **Event:** `IssuerChanged`, `OracleKeyChanged`, `DiplomaIssued`, `DiplomaRevoked`, `DiplomaReplaced`, `AuditAnchored`. Tidak ada event yang memuat data pribadi.
- **Private data:** koleksi `holders_ITBMSP` dan `holders_UnivBMSP` hanya disimpan oleh penerbit terkait dan Regulator. Penerbit baru membutuhkan koleksi baru di [chaincode/collections_config.json](chaincode/collections_config.json) dan pembaruan definisi chaincode.

### Format atestasi v2

Amplop berisi `keyId`, `payload` (base64), dan `signature` (Ed25519ctx dengan konteks `diploma-attestation-v2`).

| Isi payload | Keterangan |
|---|---|
| `version`, `purpose` | `2`; `ISSUE` atau `VERIFY` |
| `issuerMSP`, `diplomaId`, `documentDigest` | Mengikat atestasi ke satu ijazah dan satu berkas |
| `academicStatus` | `GRADUATED`, `NOT_GRADUATED`, atau `NO_RECORD` |
| `holderRef`, `claimsDigest` | Hanya untuk `ISSUE`; HMAC-SHA256 dari NIM dan dari klaim kanonik |
| `challenge` | Nilai acak 256-bit; chaincode menolak challenge yang pernah dipakai |
| `observedAt`, `expiresAt`, `keyId` | Waktu UTC dan ID kunci |

Klaim kanonik adalah JSON berisi nama, NIM, program, tanggal lulus, dan nomor ijazah, dengan normalisasi Unicode NFC, tanpa spasi di tepi nilai, dan kunci terurut. Semua kolom harus sama persis dengan SIAKAD, kecuali huruf besar dan kecil pada nama. Chaincode menerima atestasi berumur paling lama 5 menit dengan toleransi selisih jam 1 menit, dihitung dari timestamp transaksi.

### Identitas Fabric

| Identitas | Atribut `role` | Dipakai untuk |
|---|---|---|
| `regulator-governanceAdmin` | `governanceAdmin` | Mengelola penerbit, kunci oracle, dan anchor audit |
| `itb-registrar`, `univb-registrar` | `registrar` | Menerbitkan ijazah |
| `itb-issuerAdmin`, `univb-issuerAdmin` | `issuerAdmin` | Mencabut, mengganti, menghapus data pemegang |
| `itb-reader` | `reader` | Verifikasi dan pembacaan ledger |

Backend adalah satu-satunya klien Fabric. Identitas dipilih dari peran dan klaim `msp` pada token pengguna, bukan dari isi permintaan. Sertifikat disimpan di `native-fabric/run/organizations/` (native) atau `network/organizations/` (Docker).

## 10. Batasan

- Aplikasi ini adalah prototipe. Seluruh node berjalan di satu komputer, sehingga belum membuktikan ketahanan jaringan multi-mesin. Performa juga belum diukur secara sistematis.
- SIAKAD masih tiruan dan seluruh data mahasiswa fiktif.
- Login demo menggantikan Keycloak. Jangan membukanya ke jaringan publik.
- Setiap penulisan membutuhkan peer Regulator. Jika peer itu mati, penulisan berhenti tetapi pembacaan tetap berjalan.
- Jika registrar dan kunci oracle dikuasai pihak yang sama, sistem tidak dapat membedakan data palsu dari data asli.
- Nomor ijazah dipakai sebagai ID di ledger sehingga dapat ditebak. Nama dan NIM tetap tidak dicatat di ledger.
- Hash hanya cocok untuk berkas PDF yang sama persis. Hasil pindai ijazah kertas tidak dapat diverifikasi.
- Jalur Docker di `network/` belum diuji sampai tahap deployment chaincode, dan protokol atestasi belum melalui analisis keamanan formal.

## 11. Pemecahan masalah

| Gejala | Tindakan |
|---|---|
| Port sudah dipakai | `lsof -nP -iTCP:<port> -sTCP:LISTEN`, lalu hentikan proses tersebut |
| Pembuatan identitas atau peer gagal saat `up` | `make native-fabric-reset`, lalu ulangi. Log CA: `make native-fabric-inspect ARGS="logs ca"` |
| Chaincode `connection refused` | `make native-fabric-status` harus menampilkan `cc-itb`, `cc-regulator`, `cc-univb`. Jalankan `make native-fabric-up` bila tidak ada |
| `E_UPSTREAM_UNAVAILABLE` sesaat setelah deploy | Peer masih menyelaraskan diri; tunggu sekitar 25 detik lalu ulangi |
| `ENDORSEMENT_POLICY_FAILURE` | Ada peer wajib yang mati, biasanya Regulator. Periksa `make native-fabric-status` |
| Verifikasi selalu `INCONCLUSIVE` | Oracle mati atau kuncinya belum terdaftar. Periksa http://localhost:8090/healthz |
| Penerbitan ditolak `CLAIMS_MISMATCH` | Samakan data dengan panel SIAKAD |
| Ijazah lama hilang dari dasbor setelah restart | Penyimpanan backend ada di memori. Gunakan `make demo-native-fabric-reset` |

## Lampiran: Penggunaan AI

Pengerjaan proyek ini dibantu oleh alat AI generatif untuk keperluan berikut:

| Keperluan | Bentuk bantuan |
|---|---|
| Pencarian literatur | Mencari literatur yang terkait dengan topik proyek |
| Scaffolding repository | Menyusun kerangka awal repository |
