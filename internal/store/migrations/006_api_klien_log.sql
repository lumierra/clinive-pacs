-- Penyedia API: token per aplikasi (SIMRS/RME), pengaturan yang diubah dari layar,
-- dan log keluar-masuk data API.

-- Token disimpan sebagai hash SHA-256. Token aslinya hanya ditampilkan sekali saat dibuat.
CREATE TABLE IF NOT EXISTS api_klien (
    id          BIGSERIAL PRIMARY KEY,
    nama        TEXT NOT NULL,
    keterangan  TEXT NOT NULL DEFAULT '',
    token_hash  TEXT NOT NULL UNIQUE,
    token_awal  TEXT NOT NULL,              -- beberapa karakter awal, untuk dikenali di layar
    aktif       BOOLEAN NOT NULL DEFAULT true,
    dibuat_oleh TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    terakhir_at TIMESTAMPTZ,
    terakhir_ip TEXT NOT NULL DEFAULT '',
    jml_request BIGINT NOT NULL DEFAULT 0
);

-- Nilai yang diatur admin dari halaman Pengaturan. Bila kunci belum ada, nilai .env dipakai.
CREATE TABLE IF NOT EXISTS pengaturan (
    kunci       TEXT PRIMARY KEY,
    nilai       TEXT NOT NULL,
    diubah_oleh TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Log API. MASUK = SIMRS memanggil API bridge; KELUAR = bridge mengirim webhook ke SIMRS.
CREATE TABLE IF NOT EXISTS api_log (
    id         BIGSERIAL PRIMARY KEY,
    at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    arah       TEXT NOT NULL CHECK (arah IN ('MASUK', 'KELUAR')),
    klien      TEXT NOT NULL DEFAULT '',
    method     TEXT NOT NULL DEFAULT '',
    url        TEXT NOT NULL DEFAULT '',
    event      TEXT NOT NULL DEFAULT '',
    accession  TEXT NOT NULL DEFAULT '',
    status     INT NOT NULL DEFAULT 0,       -- 0 = tidak tersambung / tidak ada balasan
    durasi_ms  INT NOT NULL DEFAULT 0,
    ip         TEXT NOT NULL DEFAULT '',
    req_body   TEXT NOT NULL DEFAULT '',
    resp_body  TEXT NOT NULL DEFAULT '',
    galat      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS api_log_at ON api_log (at DESC);
CREATE INDEX IF NOT EXISTS api_log_acc ON api_log (accession) WHERE accession <> '';
