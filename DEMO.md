# DEMO: verifikasi ijazah digital (satu perintah)

Paket ini menjalankan seluruh aplikasi di komputer Anda dengan satu perintah, lalu Anda menguji dan mendemokannya lewat browser. Semua data fiktif, semua kata sandi hanya untuk demo.

**Yang asli:** Keycloak (login), PostgreSQL, SIAKAD tiruan, oracle, backend, frontend.
**Yang disimulasikan:** ledger. Backend memakai `FABRIC_MOCK=1`, yaitu tiruan di memori dari aturan chaincode (peran, registri penerbit, verifikasi atestasi v2, anti-ulang challenge, satu ijazah aktif per pemegang, status ACTIVE/REVOKED/SUPERSEDED). **Tidak ada jaringan Hyperledger Fabric** di demo ini (lihat bagian "Batasan").

## 1. Persyaratan

| Kebutuhan | Keterangan |
|---|---|
| Docker dengan Compose v2 | perintah `docker compose version` harus berjalan; Docker harus menyala |
| `make` | bawaan macOS (Xcode CLT) dan sebagian besar Linux. Windows: jalankan di WSL2 |
| Memori | sekitar 8 GB RAM untuk Docker (Keycloak dan proses build Go paling berat). Jika build mati tiba-tiba, naikkan memori Docker |
| Disk | sekitar 5 GB untuk image |
| Port bebas (hanya di 127.0.0.1) | 5173 (aplikasi), 8080 (backend), 8090 (oracle), 8091 (SIAKAD), 8180 (Keycloak), 5432 (PostgreSQL) |
| Browser | harus berjalan **di komputer yang sama dengan Docker**, dibuka lewat `http://localhost:...`. Mode jaringan lokal (LAN) tidak didukung: alamat penerbit token Keycloak dan alamat kembali login dikunci ke `localhost` |
| Waktu | perkiraan (belum diukur): build pertama 8 sampai 20 menit (mengunduh image dan kompilasi), Keycloak 1 sampai 3 menit untuk siap. Jalan berikutnya 2 sampai 4 menit |

## 2. Memulai

```sh
make demo
```

Perintah ini membangun image, menyalakan semua layanan, menunggu semuanya sehat, mengisi data contoh, lalu mencetak daftar URL dan akun (daftar yang sama ada di `demo/BANNER.txt`). Selesai jika muncul kotak "DEMO SIAP".

Cek kesiapan kapan saja: `make demo-status` (semua layanan `healthy`; `migrate` dan `demo-seed` boleh `exited (0)`), atau buka http://localhost:8080/healthz.

### URL

| Apa | URL |
|---|---|
| Aplikasi (periksa ijazah, semua dasbor) | http://localhost:5173 |
| Halaman periksa ijazah | http://localhost:5173/verify |
| Panel SIAKAD (ubah status mahasiswa) | http://localhost:8091/demo |
| Backend | http://localhost:8080/healthz |
| Oracle (kunci publik) | http://localhost:8090/keys |
| Keycloak / konsol admin | http://localhost:8180 , admin / `demo-admin-password-not-a-secret` |

### Akun (hanya untuk demo)

Login lewat tombol **Masuk** di aplikasi. Verifikator (pemeriksa ijazah) tidak perlu akun.

| Pengguna | Kata sandi | Peran | Bisa melakukan |
|---|---|---|---|
| `itb-registrar1` | `DevOnly-itb-registrar1-2026` | registrar ITB | menerbitkan ijazah ITB, melihat dan mengunduh PDF |
| `itb-admin1` | `DevOnly-itb-admin1-2026` | admin ITB | mencabut, mengoreksi (mengganti), menghapus data pribadi |
| `univb-registrar1` | `DevOnly-univb-registrar1-2026` | registrar UnivB | menerbitkan ijazah UnivB |
| `univb-admin1` | `DevOnly-univb-admin1-2026` | admin UnivB | cabut, koreksi, hapus data UnivB |
| `regulator1` | `DevOnly-regulator1-2026` | regulator | penerbit (aktif/nonaktif), kunci oracle, jejak audit, periksa rantai audit |
| `student-2001` | `DevOnly-student-2001-2026` | mahasiswa Budi Santoso (NIM 13520001) | melihat ijazah sendiri, membuat dan mencabut tautan berbagi |
| `student-2002` | `DevOnly-student-2002-2026` | mahasiswa Siti Rahmawati (13520002) | idem (ijazahnya sudah dicabut) |
| `student-2003` | `DevOnly-student-2003-2026` | mahasiswa Rizky Pratama (13518005) | idem (punya versi lama dan versi pengganti) |

Catatan: di realm demo, NIM `student-2001/2002` disesuaikan dengan data SIAKAD tiruan (di realm "mirip produksi" nilainya 13521001/13521002), dan `student-2003` ditambahkan. Di realm demo tidak ada TOTP/MFA.

### Berkas contoh (folder `demo/samples/`)

Dibuat otomatis oleh `make demo`. File `demo/samples/README.txt` berisi ID setiap ijazah dan hasil yang diharapkan.

| Berkas | Isi | Hasil yang diharapkan |
|---|---|---|
| `01-ijazah-asli-budi.pdf` | ijazah Budi, aktif | VALID |
| `02-ijazah-dicabut-siti.pdf` | ijazah Siti, sudah dicabut | REVOKED |
| `03-ijazah-lama-diganti-rizky.pdf` | versi 1 Rizky | SUPERSEDED (ada tautan ke penggantinya) |
| `04-ijazah-pengganti-rizky.pdf` | versi 2 Rizky | VALID |
| `05-ijazah-DIEDIT.pdf` | salinan berkas 01 dengan satu karakter nomor ijazah diubah, tetap PDF yang valid | INVALID (dipakai bersama ID berkas 01) |

## 3. Daftar uji untuk penguji

Cara memeriksa ijazah: buka http://localhost:5173/verify, isi **Kode penerbit** `ITBMSP` dan **Nomor referensi ijazah** (ID dari `demo/samples/README.txt`), pilih berkas PDF, tekan **Periksa ijazah**. Berkas tidak diunggah; hanya sidik jarinya yang dikirim. Kolom "ID" di bawah berarti ID berkas yang sama di README.txt.

| No | Skenario | Langkah | Hasil yang diharapkan |
|---|---|---|---|
| 1 | VALID | Periksa `01-ijazah-asli-budi.pdf` dengan ID-nya | "Ijazah ASLI dan berlaku". Di "Detail pemeriksaan": ditemukan Ya, berkas sama Ya, status Berlaku, status kelulusan "Tercatat lulus" |
| 2 | INVALID (berkas diedit) | Periksa `05-ijazah-DIEDIT.pdf` dengan **ID berkas 01** | "Ijazah TIDAK VALID"; "Berkas sama dengan yang diterbitkan": Tidak |
| 3 | REVOKED | Periksa `02-ijazah-dicabut-siti.pdf` dengan ID-nya | "Ijazah DICABUT" |
| 4 | SUPERSEDED | Periksa `03-ijazah-lama-diganti-rizky.pdf` dengan ID-nya | "Ijazah sudah DIGANTI" dengan tautan "Periksa versi pengganti"; klik tautan lalu pilih berkas 04: VALID |
| 5 | NOT_FOUND | Isi ID `tidak-ada-0000`, berkas PDF apa saja | "Ijazah TIDAK DITEMUKAN" |
| 6 | INCONCLUSIVE | Jalankan `make demo-oracle-stop`. Periksa berkas 01. Lalu `make demo-oracle-start` dan periksa lagi | Saat oracle mati: "Belum dapat dipastikan" (teks menyebut ini bukan berarti ijazah palsu; bukan INVALID). Setelah oracle hidup: VALID lagi |
| 7 | Penerbitan berhasil | Login `univb-registrar1`, **Terbitkan ijazah**. Nama `Maya Anggraini`, NIM `22010001`, Program `Ilmu Komputer`, Tanggal lulus `2024-08-10`, Nomor ijazah `UNIVB/2024/0001`, **Terbitkan** | Aktivitas "Berhasil dicatat"; ijazah muncul di daftar dengan status Berlaku; **Unduh PDF** bisa dipakai untuk verifikasi (VALID, penerbit `UnivBMSP`) |
| 8 | Nama berbeda dari SIAKAD | Login `univb-registrar1`, terbitkan dengan data langkah 7 tetapi nama `Maya Anggraeni`. **Lakukan langkah 8 SEBELUM langkah 7**: setelah Maya punya ijazah, backend lebih dulu menolak dengan konflik nomor ijazah | Ditolak: "Layanan akademik menyatakan pemegang belum tercatat lulus atau datanya tidak cocok" dan alasan "Data yang diisi berbeda dari data akademik". Sebabnya: oracle membandingkan setiap isian dengan SIAKAD dan hanya menandatangani bila cocok; ledger menolak tanpa tanda tangan itu. Ini melindungi dari nama/data yang dipalsukan saat penerbitan |
| 9 | Mahasiswa belum lulus | Login `univb-registrar1`, terbitkan: `Fajar Nugroho`, NIM `22010002`, Program `Manajemen`, tanggal `2026-01-01`, nomor `UNIVB/2026/0002` | Ditolak: "Mahasiswa belum tercatat lulus" |
| 10 | Lulus belakangan | Buka http://localhost:8091/demo, klik **Lulus** pada Fajar Nugroho; catat tanggal dan nomor sertifikat yang tampil di tabel. Terbitkan ijazah Fajar dengan nilai itu | Berhasil (kebalikan langkah 9): status SIAKAD mengubah keputusan |
| 11 | Ijazah kedua untuk mahasiswa yang sama | Ulangi persis penerbitan langkah 7 | Ditolak dengan konflik (HTTP 409): "Tindakan bertentangan dengan keadaan data saat ini" (nomor ijazah sudah ada). Aturan satu ijazah aktif per pemegang di ledger tiruan juga ada, tetapi di demo ini aturan nomor ijazah di backend lebih dulu bekerja |
| 12 | Ubah SIAKAD, hasil verifikasi berubah | Di http://localhost:8091/demo klik **Mengundurkan diri** pada Budi Santoso. Periksa berkas 01 lagi. Lalu klik **Lulus** pada Budi dan periksa lagi | Setelah diubah: "Ijazah TIDAK VALID" (status kelulusan "Tidak tercatat lulus"). Setelah dipulihkan: VALID. Tombol **Kembalikan semua ke data awal** memulihkan semuanya |
| 13 | Dasbor mahasiswa, tautan berbagi | Login `student-2001`, menu **Ijazah saya**. Pilih "Berlaku selama" 24 jam, **Buat tautan berbagi**, salin. Buka tautan di jendela pribadi/tanpa login | Tautan menampilkan "Ijazah yang dibagikan" dengan hasil VALID, waktu "Tautan ini berlaku sampai ...", dan tombol buka PDF |
| 14 | Cabut tautan | Di dasbor yang sama klik **Cabut tautan**, **Ya, cabut**. Muat ulang tautan tadi | "Tautan tidak dapat dipakai". Kedaluwarsa tidak bisa didemokan langsung (pilihan terpendek 24 jam); perilaku ini diuji otomatis (`TestShareTokenLifecycle`) |
| 15 | Mahasiswa dengan versi lama dan baru | Login `student-2003` | Dua ijazah: versi 1 "Diganti" (tidak bisa dibagikan), versi 2 "Berlaku". `student-2002` melihat ijazah "Dicabut" |
| 16 | Cabut dan koreksi oleh admin | Login `itb-admin1`: **Cabut** salah satu ijazah baru (alasan, centang pengertian, **Cabut ijazah**) atau **Koreksi**. (Jangan mencabut berkas 01 jika masih dipakai uji lain) | Aktivitas "Berhasil dicatat"; verifikasi ijazah itu kini REVOKED (atau SUPERSEDED untuk koreksi). `itb-registrar1` tidak melihat tombol ini |
| 17 | Regulator: penerbit nonaktif | Login `regulator1`, tab **Penerbit**, **Nonaktifkan** `ITBMSP`. Login `itb-registrar1` dan coba terbitkan | Ditolak: "Institusi penerbit sedang dinonaktifkan oleh Regulator". Verifikasi ijazah lama tetap jalan; di detail "Penerbit aktif" berisi Tidak. Kembalikan dengan **Aktifkan** |
| 18 | Regulator: kunci oracle | Tab **Kunci layanan akademik** | Dua kunci `oracle-key-1` (ITBMSP dan UnivBMSP) berstatus Aktif |
| 19 | Regulator: audit | Tab **Jejak audit** setelah beberapa verifikasi; klik **Periksa rantai audit** | Daftar entri tanpa nama atau NIM (pelaku samaran, ID, hasil, waktu). "Rantai audit utuh dan cocok dengan jangkar di ledger." Jangkar bertambah tiap satu menit di demo ini |
| 20 | Hak akses per peran | Login `student-2001` lalu buka http://localhost:5173/regulator ; login `itb-registrar1` lalu buka `/regulator` | "Akses ditolak". Backend juga menolak (HTTP 403) walau tampilan dilewati |
| 21 | Penghapusan data pribadi | Login `univb-admin1`, pada ijazah Maya (langkah 7) klik **Hapus data pribadi**, konfirmasi. Periksa ulang PDF-nya | Aktivitas "Penghapusan data" berhasil; nama pemegang hilang dari daftar. Verifikasi ijazah itu kini "TIDAK VALID" (oracle tidak punya catatan lagi). Catatan hash di ledger tetap ada, memang begitu rancangannya. Lakukan ini di akhir dan jangan pada ijazah contoh 01 |

Pulihkan keadaan awal kapan saja dengan `make demo-reset && make demo`.

## 4. Skrip presenter 10 menit

Siapkan tab: aplikasi (`/verify`), panel SIAKAD (`:8091/demo`), folder `demo/samples/`, dan satu jendela terminal.

| Menit | Lakukan | Pesan utama (kaitkan ke kebutuhan) |
|---|---|---|
| 0:00 | Jelaskan masalah: ijazah PDF mudah dipalsukan, verifikasi manual lambat | Tujuan: verifikasi cepat, tanpa membuka data pribadi |
| 1:00 | Berkas 01 di `/verify` → VALID. Tunjukkan "Detail pemeriksaan" | **Integritas hash**: SHA-256 dihitung di browser, PDF tidak pernah diunggah; hanya sidik jari dibandingkan dengan yang dicatat penerbit |
| 2:30 | Berkas 05 (diedit satu karakter) → INVALID | Perubahan sekecil apa pun mengubah hash, jadi terdeteksi |
| 3:30 | Panel SIAKAD: ubah Budi menjadi "Mengundurkan diri", periksa 01 → INVALID; pulihkan → VALID | **Verifikasi ganda lewat oracle**: bukan hanya berkas cocok, status akademik pemegang dicek langsung ke SIAKAD dengan bukti bertanda tangan (atestasi) dan challenge sekali pakai |
| 5:00 | `make demo-oracle-stop`, periksa 01 → "Belum dapat dipastikan"; `make demo-oracle-start` | Layanan mati tidak pernah dijawab "palsu": hasil ketiga yang jujur (INCONCLUSIVE) |
| 6:00 | Berkas 02 (REVOKED), 03 (SUPERSEDED, klik ke 04 yang VALID) | **Pencabutan dan koreksi berversi**: catatan lama tidak dihapus, hanya ditandai; pengganti terhubung |
| 7:00 | Login `univb-registrar1`: terbitkan Maya dengan nama salah (ditolak), lalu benar (berhasil) | Penerbitan juga diperiksa oracle; **kontrol akses per peran** (registrar menerbitkan, admin mencabut, regulator mengelola) |
| 8:00 | Login `student-2001`: buat tautan berbagi, buka di jendela pribadi, cabut | **Privasi**: mahasiswa mengendalikan siapa yang melihat; tautan berkedaluwarsa dan bisa dicabut |
| 9:00 | Login `regulator1`: penerbit, kunci oracle, audit, **Periksa rantai audit** | **Jejak audit** berantai hash dan jangkar; tidak ada data pribadi di sini. Ledger menyimpan hash, ID dan status saja, bukan nama atau NIM |
| 9:45 | Tutup dengan bagian "Batasan" di bawah | Jujur soal apa yang belum dibuktikan |

## 5. Batasan (jujur)

- **Ledger adalah simulasi.** Backend memakai tiruan di memori dari aturan chaincode. Jaringan Fabric sungguhan menambahkan: kebijakan endorsement lintas organisasi (ITB dan Regulator harus sama-sama menyetujui), konsensus dan pengurutan (Raft), salinan ledger tak-terubah di banyak peer milik organisasi berbeda, koleksi data privat untuk pseudonim pemegang, validasi saat commit (konflik MVCC), identitas MSP dengan TLS. Di demo ini satu proses yang dikendalikan backend memegang semua status, jadi **model kepercayaan multi-organisasi tidak dibuktikan**.
- **Data hilang saat restart.** PostgreSQL berada di tmpfs dan ledger di memori; `make demo-down` atau `demo-reset` menghapus semuanya. Memulai ulang hanya backend ditolak (backend berhenti dengan pesan jelas, lihat Pemecahan masalah) supaya database dan ledger tidak berbeda diam-diam.
- Kata sandi ada di repositori ini (publik), HTTP tanpa TLS, Keycloak mode `start-dev`, MFA dimatikan, pembatasan percobaan login dilonggarkan, batas laju verifikasi dinaikkan, panel `/demo` SIAKAD memuat kunci API. Jangan dipakai selain di komputer sendiri.
- Satu instance tiap layanan, tanpa ketersediaan tinggi. SIAKAD tiruan melayani kedua institusi, sehingga registrar ITB secara teknis bisa menerbitkan untuk mahasiswa UnivB (SIAKAD sungguhan akan per penerbit). Gunakan akun ITB untuk NIM ITB dan UnivB untuk NIM UnivB.
- Kedaluwarsa tautan berbagi tidak bisa didemokan langsung (minimal 24 jam); hanya diuji otomatis.
- Kebijakan "satu ijazah aktif per pemegang" di ledger tiruan sulit dicapai lewat UI karena aturan nomor ijazah di backend bekerja lebih dulu.
- **Tidak dibuktikan oleh demo:** perilaku Fabric nyata (endorsement, konflik commit, private data), ketahanan terhadap kegagalan node, kinerja dan skala, analisis keamanan formal protokol atestasi, pengelolaan kunci produksi (HSM, rotasi), integrasi dengan SIAKAD sungguhan. Penghapusan data pribadi menghapus data di luar ledger; hash, ID dan status di ledger tetap.

## 6. Pemecahan masalah

| Gejala | Tindakan |
|---|---|
| `make demo` berhenti: port sudah dipakai | Hentikan program yang memakai port itu (`lsof -i :8080`), atau PostgreSQL lokal Anda: jalankan `DEMO_PG_PORT=5433 make demo` |
| Keycloak lama / "unhealthy" | Normal 1 sampai 3 menit pada start pertama. Lihat `make demo-logs SERVICE=keycloak`. Jika kehabisan memori, naikkan memori Docker |
| Build mati mendadak atau "killed" | Memori Docker kurang. Naikkan ke 8 GB lalu `make demo` lagi (build dibatasi 2 paralel) |
| Backend `exited`, log berisi "refusing to start" | Ledger tiruan kosong setelah restart tetapi database masih berisi data. Jalankan `make demo-reset && make demo` |
| `make demo-seed` / seed gagal dengan kode 3 | Sama: keadaan tidak konsisten, lakukan reset |
| Login gagal atau "Invalid redirect" | Pastikan membuka `http://localhost:5173` (bukan `127.0.0.1` atau alamat IP) |
| Hasil verifikasi INCONCLUSIVE terus | Pastikan oracle hidup: `make demo-status`, lalu `make demo-oracle-start` |
| Salah menekan sesuatu di panel SIAKAD | Tombol "Kembalikan semua ke data awal" |
| Membaca log | `make demo-logs` (semua) atau `make demo-logs SERVICE=backend` |
| Berhenti | `make demo-down` (data hilang karena tmpfs) |
| Mulai dari nol | `make demo-reset && make demo` (juga menghapus isi `demo/samples`) |
| Linux: izin folder `demo/samples` | Seed berjalan dengan UID Anda (dilewatkan Makefile); jangan jalankan compose langsung sebagai root |

Perintah lain: `make demo-config` (validasi file compose), `make demo-seed` (jalankan ulang pengisi data; aman diulang).
