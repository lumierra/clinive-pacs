# Bridge Radiologi — Tahap 1 + 2 + 3

Jembatan antara **SIMRS** dan **alat radiologi** (CR/DR, dll).
Aplikasi Go untuk logika RS. Komunikasi DICOM ke alat ditangani **DCMTK** (`wlmscpfs`, `storescp`, `dcmj2pnm`, `dcmodify`).

```
SIMRS ──POST /api/v1/orders──▶ Bridge ──worklist (MWL)──▶ Alat
SIMRS ◀──webhook study.ready── Bridge ◀──gambar (C-STORE)── Alat
```

## Isi tahap 1

| Fitur | Keterangan |
|---|---|
| Terima order dari SIMRS | REST + token. Idempoten lewat `simrs_order_id`, jadi aman dikirim ulang |
| Worklist ke alat | Pasien muncul di konsol alat dan radiografer tidak mengetik ulang |
| Terima gambar | Dicocokkan lewat Study UID, lalu Accession, lalu No RM (bila nomor di gambar bukan buatan bridge) |
| Gambar nyasar | Yang tidak cocok tidak hilang. Dicocokkan manual di dashboard, dan tag DICOM ikut dibetulkan |
| Kabar ke SIMRS | Webhook `study.ready` bertanda tangan HMAC, dikirim ulang otomatis (±12 jam) |
| Export | JPG preview, ZIP DICOM asli, link bertanda tangan (berlaku 7 hari) |
| Dashboard | Order, gambar nyasar, antrean webhook, log audit, order manual saat SIMRS gangguan |

### Tahap 2 — baca & ekspertise

| Fitur | Keterangan |
|---|---|
| Viewer diagnostik | OHIF v3 resmi (dipin per digest) di port **8081**: zoom, window/level, ukur, foto lama pasien yang sama |
| DICOMweb (read-only) | QIDO-RS, WADO-RS metadata (`dcm2json`), WADO-URI, WADO-RS instance. Wajib login dan tidak bisa menampilkan semua studi |
| Peran user | `ADMIN`, `RADIOGRAFER`, `DOKTER` (hanya dokter yang bisa finalisasi) |
| Antrian baca | Pemeriksaan yang gambarnya sudah masuk tapi belum final |
| Ekspertise | Temuan/Kesan/Saran, simpan otomatis, template normal per pemeriksaan, cegah saling timpa (`rev`) |
| Final & addendum | Laporan FINAL tidak bisa diubah. Koreksi dibuat sebagai addendum (versi 2, 3, …) |
| Cetak | Halaman A4 dengan kop RS, nama & SIP dokter, siap disimpan sebagai PDF dari browser |
| Ke SIMRS | Webhook `report.final` + `GET /api/v1/orders/{acc}/ekspertise` |

### Tahap 3 — status alat, SATUSEHAT, CD pasien, verifikasi

| Fitur | Keterangan |
|---|---|
| MPPS (port **11114**) | Alat melapor "mulai difoto" → status order `DIFOTO` (🔵), "dibatalkan" → kembali `MENUNGGU`. Status `SELESAI` tetap menunggu gambar benar-benar masuk. SIMRS dikabari lewat webhook `order.status`. Server MPPS memakai pynetdicom karena DCMTK tidak punya MPPS SCP |
| SATUSEHAT | Setiap studi yang cocok dengan order diteruskan (C-STORE) ke **DICOM Router Kemenkes** di LAN RS. Kalau gagal, dicoba ulang otomatis (10 detik sampai 30 menit, maksimal 40 kali). Ada tombol "Kirim ulang" di halaman Log |
| Accession dari SIMRS | Field opsional `accession` (huruf/angka, maks 16), dipakai supaya sama dengan ServiceRequest SATUSEHAT. Jika nomor sudah dipakai, balasannya `409` |
| CD / USB pasien | Unduh ZIP (untuk USB) atau ISO (untuk dibakar ke CD). Isinya DICOMDIR standar, JPG, `LIHAT-HASIL.html`, dan `BACA-SAYA.TXT` |
| Verifikasi laporan | Setiap versi FINAL mendapat kode 12 karakter + QR di halaman cetak. Halaman publik `/v/{kode}` menyamarkan nama/RM, menampilkan kesan, dan mendeteksi isi yang diubah diam-diam (sidik SHA-256) serta adanya addendum lebih baru |

**Belum termasuk:** tanda tangan elektronik tersertifikasi (**TTE BSrE**). Untuk itu perlu PDF yang ditandatangani lewat API BSrE, kerja sama resmi RS–BSrE, dan sertifikat elektronik per dokter. QR verifikasi di atas **bukan** TTE tersertifikasi. Fungsinya hanya membuktikan bahwa laporan berasal dari sistem RS dan isinya tidak berubah.

#### Alur SATUSEHAT (usulan, belum dikonfirmasi unit)

1. SIMRS membuat **ServiceRequest** di SATUSEHAT dengan identifier accession (maks 16 karakter).
2. SIMRS mengirim order ke bridge dengan `"accession"` yang **sama**.
3. Gambar masuk ke bridge, lalu diteruskan ke DICOM Router (`BRIDGE_SATUSEHAT_ROUTER=ip:11112`, AE `DCMROUTER`).
4. Router membuat ImagingStudy di SATUSEHAT. Status di dashboard Router memakai port 8080 milik router.

Referensi: satusehat.kemkes.go.id/platform/docs/id/dicom-system/

## Menjalankan

Database memakai **PostgreSQL yang terpasang di komputer/server** (bukan container), jadi bisa di-backup dengan
alat biasa (`pg_dump`, pgAdmin, DBeaver). Container bridge memakai **jaringan host** supaya bisa menjangkau
`127.0.0.1:5432`. Port diatur lewat `.env` (`HTTP_PORT`, `VIEWER_PORT`, `STORE_PORT`, `WORKLIST_PORT`, `MPPS_PORT`).

```bash
cp .env.example .env              # isi DB_PASSWORD, BRIDGE_API_TOKEN, BRIDGE_SECRET (openssl rand -hex 32)
bash scripts/siapkan-db-lokal.sh  # sekali: buat user + database di PostgreSQL lokal (minta sudo)
nano pemeriksaan.json             # isi awal katalog (setelah itu diatur di Pengaturan › Katalog Pemeriksaan)
docker compose up -d --build      # tabel dibuat otomatis (migrasi)
docker compose exec -it bridge bridge user admin "Admin Radiologi" --role ADMIN   # admin pertama
```

User lain dibuat dari halaman **Pengguna** di dashboard.

Dashboard: `http://<ip-server>:<HTTP_PORT>` · Viewer: `http://<ip-server>:<VIEWER_PORT>` (dibuka dari tombol "Buka Viewer").
`BRIDGE_PUBLIC_URL` dan `BRIDGE_VIEWER_URL` harus memakai **host yang sama** (hanya port yang beda) supaya login terpakai bersama.

### Dashboard & Laporan

- **Dashboard** (`/`, halaman pertama setelah login) menampilkan rekap untuk periode hari ini, 7 hari, atau bulan ini:
  - jumlah order, selesai difoto, sudah dibaca, dan antrian baca;
  - waktu tunggu hasil (median dan rata-rata), persentase hasil ≤ 3 jam, dan SPM thorax foto;
  - grafik order 14 hari terakhir, rekap per modalitas, pemeriksaan terbanyak, dan antrian baca terlama.
  - Daftar order pindah ke `/order`.
- **Laporan** (`/laporan`, semua peran) menyediakan 5 jenis laporan: rincian pemeriksaan, rekap harian, rekap per pemeriksaan,
  rekap per dokter pembaca, dan waktu tunggu hasil (SPM).
  - Pilih periode (maks. 1 tahun) lalu lihat pratinjau (100 baris pertama).
  - Data lengkap bisa diunduh sebagai **Excel (.xlsx)**, ditulis sendiri oleh `internal/xlsx` tanpa dependensi, atau **CSV** (pemisah `;`, BOM UTF-8, aman dari CSV injection).
  - Setiap unduhan tercatat di audit `LAPORAN_UNDUH`.
- **Waktu tunggu hasil** = mulai difoto (laporan MPPS pertama; kalau alat tidak melapor, dipakai waktu gambar pertama diterima) sampai ekspertise versi 1 difinalkan.
  - Pemeriksaan thorax dikenali dari nama yang memuat "thorax"/"toraks".
  - Standar SPM: rata-rata ≤ 3 jam. Definisi hitung ini **usulan, belum dikonfirmasi unit**.

### Halaman Pengguna (khusus ADMIN)

- Admin bisa menambah, mengubah (nama, peran, SIP, aktif), mereset password, menonaktifkan, dan menghapus akun.
- **Nonaktif** berarti tidak bisa login, tetapi riwayatnya tetap ada. Dokter yang pernah menandatangani ekspertise
  **tidak bisa dihapus**, karena namanya tercatat di laporan. Akun seperti itu cukup dinonaktifkan.
- Admin tidak bisa menurunkan peran, menonaktifkan, atau menghapus akunnya sendiri. Minimal harus selalu ada satu admin aktif.
- Ganti atau reset password dan penonaktifan langsung mengeluarkan sesi lama: tanda tangan cookie memuat hash password.
- Semua perubahan tercatat di audit: `USER_TAMBAH`, `USER_UBAH`, `USER_RESET_PASSWORD`, `USER_NONAKTIF`, `USER_AKTIF`, `USER_HAPUS`.
- CLI `bridge user ...` tetap ada untuk pemulihan. Perintah ini menimpa password dan mengaktifkan kembali akun tersebut.

### Tampilan (konsep Clinive RME)

UI mengikuti konsep aplikasi Clinive RME:
- warna hijau `#104837` + oranye `#EC9800`, login gradasi, topbar yang berubah jadi "pill" melayang saat discroll;
- menu pil oranye, kartu angka hijau tua, tabel yang berubah jadi kartu di HP;
- modal `konfirmasi()` (tanpa `confirm()` bawaan browser), toast, dan dropdown custom.

**Pengaturan Tampilan** (menu profil) menyediakan 12 tema warna, menu atas/samping, ukuran huruf, dan lebar konten. Pilihan disimpan per user di `users.tampilan`.

Ikon memakai **Font Awesome Free** (solid + regular, ±140 KB), disalin oleh `npm run build` (`web/fa.mjs`).

Komponen bersama ada di `templates/_layout.html` (`pagehead`, `kartu`, `pilih_buka/pilih_tutup`, `badge`, modal) dan `static/ui.js`.

## Setting di konsol alat rontgen

| Isian di alat | Nilai |
|---|---|
| Worklist / MWL server | AE `BRIDGE` · IP server · port **11113** |
| Storage / PACS tujuan | AE `BRIDGE` · IP server · port **11112** |
| MPPS (bila ada di alat) | AE `BRIDGE` · IP server · port **11114** |

Tes koneksi dari alat dengan tombol **Verify / C-ECHO**, hasilnya harus OK.

> ⚠️ **Penting:** kalau alat mencari worklist berdasarkan AE Title-nya sendiri, isi **AE Title alat tujuan** di **Pengaturan › Katalog Pemeriksaan** dengan AE Title alat itu. Kalau dikosongkan, order hanya muncul di alat yang mencari berdasarkan modalitas/tanggal (perilaku ini sudah dites).

### Alat RS: Fujifilm FDR Go PLUS (rontgen mobile DR)

FDR Go PLUS adalah rontgen **mobile**, yang dibuat oleh Shimadzu untuk Fujifilm, dengan konsol Fujifilm.
Konsol keluarga Fujifilm DR umumnya mendukung MWL, MPPS, dan Storage, tetapi **conformance statement untuk model ini belum
didapat**. Hal-hal berikut perlu dipastikan bersama teknisi vendor saat instalasi (usulan, belum dikonfirmasi unit):

| Perlu dipastikan | Kenapa |
|---|---|
| AE Title & IP konsol | Kalau konsol mencari worklist dengan AE Title-nya sendiri, isi AE Title alat tujuan di Pengaturan › Katalog Pemeriksaan |
| Modalitas di query worklist (`DX` atau `CR`) | Katalog sekarang `DX`. Kalau konsol mencari `CR`, order tidak muncul. Samakan `modalitas` di katalog |
| MPPS aktif? | Kalau tidak aktif, status "difoto" baru tercatat saat gambar masuk, dan waktu tunggu dihitung dari gambar diterima |
| Transfer syntax | Minta konsol menawarkan *uncompressed* (Explicit/Implicit VR Little Endian) supaya preview & CD selalu jalan |
| Jaringan WiFi di ruangan/bangsal | Alat mobile mengirim lewat WiFi. Kalau offline, gambar biasanya dikirim belakangan; worklist harus di-refresh sebelum keliling |
| Gambar AI-CAD (Secondary Capture) & dose report | Bisa ikut terkirim dengan Study UID yang sama, sehingga masuk ke order yang sama (jumlah gambar bertambah) |
| Nilai DAP di header DICOM | Bisa dipakai nanti untuk laporan dosis |

## API untuk tim SIMRS

Semua request memakai header `Authorization: Bearer <token>`.

- **Token per aplikasi** dibuat admin di menu **Pengaturan › Penyedia API** (`brg_…`). Token hanya tampil sekali; bridge menyimpan hash-nya saja. Token bisa dinonaktifkan, diganti, atau dihapus tanpa mengganggu aplikasi lain.
- `BRIDGE_API_TOKEN` dari `.env` tetap berlaku sebagai token bawaan.
- Setiap request masuk dan setiap kiriman webhook keluar dicatat di **Pengaturan › Log API** (waktu, klien, alamat, status, durasi, isi request/respons s.d. 16 KB), disimpan 90 hari. Header `Authorization` tidak ikut dicatat. Token salah dibalas `401` dan tetap tercatat sebagai "(token tidak sah)".

| Method | Path | Fungsi |
|---|---|---|
| GET | `/api/v1/pemeriksaan` | daftar kode pemeriksaan |
| POST | `/api/v1/orders` | buat order. `201` baru, `200` sudah pernah dikirim, `422` data salah |
| GET | `/api/v1/orders/{accession}` | status: `MENUNGGU` / `DIFOTO` / `SELESAI` / `DIBATALKAN`, plus `satusehat_status` (bila aktif) |
| DELETE | `/api/v1/orders/{accession}?alasan=` | batal (hanya bila `MENUNGGU`, selain itu `409`) |
| GET | `/api/v1/orders/{accession}/preview.jpg?i=0` | JPG gambar ke-i |
| GET | `/api/v1/orders/{accession}/archive.zip` | file DICOM asli |
| GET | `/api/v1/orders/{accession}/ekspertise` | laporan FINAL (semua versi) + `cetak_url` |

```json
// POST /api/v1/orders
{ "simrs_order_id": "SIMRS-777", "no_rm": "001234", "nama": "Budi Santoso",
  "tgl_lahir": "1980-05-12", "jk": "L", "pemeriksaan": "THORAX_PA",
  "dokter_pengirim": "dr. Rina", "no_registrasi": "RJ-0042",
  "jadwal": "2026-12-11T09:30:00+07:00",
  "accession": "SR0000123" }   // opsional; kalau kosong dibuat otomatis RAD+YYMMDD+NNNN
```

**Webhook** dikirim ke alamat webhook yang diisi di **Pengaturan › Penyedia API** (kalau belum diisi di layar, dipakai `BRIDGE_WEBHOOK_URL`). Headernya:
- `X-Bridge-Signature: sha256=HMAC_SHA256(secret, X-Bridge-Timestamp + "." + body)`. `secret` = secret khusus webhook yang dibuat di layar Pengaturan, atau `BRIDGE_SECRET` bila belum dibuat.
- `X-Bridge-Event`, `X-Bridge-Delivery`

Webhook **`ping`** dikirim hanya saat admin menekan **Kirim tes**; isinya `event`, `pesan`, `waktu`, `oleh`. Cukup dibalas 2xx.

Webhook **`order.status`** berisi `accession`, `simrs_order_id`, `status` (`DIFOTO` / `MENUNGGU`), dan `waktu`.

Webhook **`report.final`** berisi `accession`, `versi`, `addendum`, `temuan`, `kesan`, `saran`, `dokter_nama`, `dokter_sip`, `final_at`, `cetak_url`, `kode_verifikasi`, dan `verifikasi_url`. Kalau `addendum=true`, laporan sebelumnya tetap berlaku dan isi ini adalah tambahannya.

SIMRS wajib membalas HTTP 2xx. Simpan `accession`, karena link di payload kedaluwarsa setelah 7 hari. Setelah itu ambil gambar lewat API.

## Struktur

```
cmd/bridge/          main: serve | migrate | user
scripts/             siapkan-db-lokal.sh · backup.sh · pasang-backup-otomatis.sh
internal/config      pengaturan env + katalog
internal/store       PostgreSQL + migrasi
internal/dcmtk       ADAPTER DICOM (DCMTK) + supervisor proses   ← ganti di sini bila pindah ke Orthanc
internal/core        alur: order, worklist, terima gambar, cocok manual, link bertanda tangan
internal/notify      worker webhook + retry
mpps/mpps_scp.py     server MPPS (pynetdicom) → file kejadian di /data/mpps/events
internal/xlsx        penulis Excel sederhana untuk Laporan
internal/web         API, dashboard (html/template + htmx + Alpine + Tailwind)
web/                 sumber Tailwind (npm run build → internal/web/static)
```

## Pengembangan

```bash
go test ./...                     # unit test (validasi, UID, link, render semua halaman)
cd web && npm install && npm run build   # setelah mengubah class Tailwind di template
```

## Backup & pemulihan

`scripts/backup.sh` menyimpan tiga hal ke `BACKUP_DIR` (bawaan `/data/backup-radiologi`):

| Isi | Cara | Disimpan |
|---|---|---|
| `db/db-<tanggal>.dump` | `pg_dump -Fc`, diuji dengan `pg_restore --list` sebelum dipakai | `BACKUP_SIMPAN_HARI` hari (bawaan 30) |
| `gambar/studies/` | `rsync` bertahap: hanya file baru, file yang dihapus di aplikasi tetap tersimpan | selamanya |
| `config/` | `.env` (mode 600) + `pemeriksaan.json` (isi awal; katalog yang berlaku ikut di backup database) | versi terakhir |

- Jadwal harian (cron 01:30): `bash scripts/pasang-backup-otomatis.sh`. Untuk mengganti jam: `... "0 23"`. Untuk melepas jadwal: `... hapus`.
- Log ada di `BACKUP_DIR/backup.log`. Semua file backup hanya bisa dibaca pemilik.
- **`BACKUP_SALINAN`** mengirim salinan kedua ke harddisk eksternal (folder) atau NAS (`user@host:/path`, lewat ssh-key).
  Isi ini, karena `/data` masih satu harddisk fisik dengan sistem.

Pemulihan:

```bash
docker compose stop bridge
# database (menimpa isi database bridge_radiologi)
PGPASSWORD=<DB_PASSWORD> pg_restore -h 127.0.0.1 -U bridge_radiologi -d bridge_radiologi --clean --if-exists --no-owner \
  /data/backup-radiologi/db/db-<tanggal>.dump
# gambar
rsync -a /data/backup-radiologi/gambar/studies/ <DATA_DIR>/studies/
docker compose start bridge
```

## Catatan operasional

- Gambar ada di folder host `DATA_DIR` (`studies/YYYY/MM/<StudyUID>/`), dan catatan ada di PostgreSQL lokal (`DB_NAME`).
  **Backup harian keduanya** ke tempat lain:
  `pg_dump -h 127.0.0.1 -U bridge_radiologi -Fc bridge_radiologi > db-$(date +%F).dump`.
- **Format worklist** diatur di **Pengaturan › Format Worklist**: pola accession otomatis (awalan, tanggal YYMMDD/YYYYMMDD, 3–6 digit, maks. 16 karakter), nama pasien huruf besar atau sesuai SIMRS, No RM apa adanya atau tanpa tanda strip, kirim/tidak dokter pengirim, deskripsi nama atau kode+nama, pengalihan kode modalitas (mis. DX dikirim sebagai CR), dan character set. Ada pratinjau isi worklist yang diterima alat. Saat disimpan, worklist semua order `MENUNGGU` langsung ditulis ulang; accession order lama tidak berubah. Bawaannya sama dengan perilaku sebelumnya.
- **Identitas DICOM** ada di **Pengaturan › Identitas DICOM**: AE Title, IP komputer, status tiap layanan (Storage/Worklist/MPPS), blok siap-salin untuk teknisi alat, **AE Title cadangan** (bridge juga menjawab worklist dengan AE lain, mis. AE server lama saat pindah sistem; disimpan sebagai symlink di folder worklist), **tes C-ECHO** dari bridge ke alat/server lain, dan daftar alat yang pernah mengirim gambar atau MPPS. AE Title utama dan port tetap diatur di `.env`.
- **Perangkat** (menu Perangkat): daftar alat yang terhubung ke bridge. Alat baru **tercatat otomatis** saat pertama kali mengirim gambar, mengambil worklist, atau melapor MPPS (kunci: AE Title pengirim); admin melengkapi nama, modalitas, lokasi, IP, dan port. Setiap sambungan dicatat di **riwayat sambungan** (90 hari), termasuk yang **ditolak** (mis. alat meminta worklist ke AE yang tidak dikenal) beserta saran perbaikannya. Ada tes C-ECHO dari bridge ke alat (admin & radiografer). Dasarnya: storescp/wlmscpfs dijalankan dengan log rinci (`-d`) yang dibaca bridge; yang ditulis ke log hanya peringatan/galat. Healthcheck Docker memakai AE `HEALTHCHECK` dan tidak dicatat.
- **Panduan** (ikon tanda tanya di header, `/panduan`): panduan pemakaian bab A–J (mengenal aplikasi, radiografer, dokter, laporan, pengguna & pemantauan, pengaturan, menyambungkan alat baru, integrasi SIMRS, pemecahan masalah, perawatan server). Bab yang tampil menyesuaikan peran; ada pencarian dan cetak/PDF. Isi bab di `internal/web/templates/panduan.html`, daftar bab di `internal/web/panduan.go`.
- **Pencocokan gambar lewat No RM** (Pengaturan › Pencocokan Gambar): bila Study UID dan Accession di gambar tidak dikenal (mis. alat mengambil daftar pasien dari sistem lain), bridge mencari order aktif (`MENUNGGU`/`DIFOTO`) dengan **No RM sama** (tanda baca diabaikan; nol di depan bisa diabaikan), **modalitas serasi** (DX/CR/DR satu kelompok), dan jadwal dalam **±N jam** dari waktu foto (6–72, bawaan 24). Gambar hanya dicocokkan bila **tepat satu** order memenuhi; selain itu masuk Gambar Nyasar dengan alasan yang jelas. Saat cocok, tag accession/No RM/nama di file disamakan dengan order. Bila order dibuat **setelah** pasien difoto, gambar nyasar yang sesuai dicocokkan otomatis saat order masuk. Tercatat di audit sebagai `COCOK_OTOMATIS_RM`. Ada alat **Coba aturan** untuk simulasi tanpa mengubah data.
- **Katalog pemeriksaan** disimpan di database dan diatur admin di **Pengaturan › Katalog Pemeriksaan** (tambah, ubah, nonaktifkan, hapus bila belum pernah dipakai, ekspor JSON). `pemeriksaan.json` hanya dipakai sekali sebagai isi awal saat tabel katalog masih kosong. Setiap pemeriksaan boleh punya template temuan/kesan untuk tombol "Template normal". Kode yang dinonaktifkan ditolak saat order (`422`).
- Port 11112/11113/11114/8081 hanya untuk LAN RS. Jangan dibuka ke internet.
- Kalau halaman verifikasi `/v/{kode}` perlu dibuka pasien dari luar RS, buka **hanya path `/v/`** lewat reverse proxy, jangan seluruh port 8080.
- Alat diminta mengirim format tidak terkompresi (default `storescp`) supaya preview selalu bisa dibuat.
