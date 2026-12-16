-- Halaman Perangkat: daftar alat radiologi yang terhubung ke bridge.
-- Alat baru tercatat otomatis saat pertama kali menghubungi bridge (kunci: AE Title
-- pengirim, persis seperti dikirim alat); nama, modalitas, lokasi diisi admin.
CREATE TABLE IF NOT EXISTS perangkat (
    id                BIGSERIAL PRIMARY KEY,
    ae                TEXT NOT NULL UNIQUE,
    nama              TEXT NOT NULL DEFAULT '',
    modalitas         TEXT NOT NULL DEFAULT '',
    lokasi            TEXT NOT NULL DEFAULT '',
    alamat            TEXT NOT NULL DEFAULT '',   -- IP/host terakhir yang terlihat
    port_echo         INT  NOT NULL DEFAULT 0,    -- port DICOM alat untuk tes C-ECHO (0 = belum diisi)
    catatan           TEXT NOT NULL DEFAULT '',
    otomatis          BOOLEAN NOT NULL DEFAULT false, -- tercatat otomatis, belum dilengkapi admin
    pertama_terlihat  TIMESTAMPTZ,
    terakhir_terlihat TIMESTAMPTZ,
    terakhir_gambar   TIMESTAMPTZ,
    terakhir_worklist TIMESTAMPTZ,
    terakhir_mpps     TIMESTAMPTZ,
    diubah_oleh       TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Riwayat sambungan alat → bridge (termasuk yang ditolak). Disimpan 90 hari.
CREATE TABLE IF NOT EXISTS perangkat_kontak (
    id       BIGSERIAL PRIMARY KEY,
    at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    layanan  TEXT NOT NULL,                 -- GAMBAR / WORKLIST / MPPS
    alamat   TEXT NOT NULL DEFAULT '',
    calling  TEXT NOT NULL DEFAULT '',      -- AE alat
    called   TEXT NOT NULL DEFAULT '',      -- AE yang dituju alat
    diterima BOOLEAN NOT NULL,
    echo     BOOLEAN NOT NULL DEFAULT false,
    jumlah   INT NOT NULL DEFAULT 0,        -- gambar diterima / order worklist cocok
    aksi     TEXT NOT NULL DEFAULT ''       -- MPPS: create/set/echo; WORKLIST: query
);
CREATE INDEX IF NOT EXISTS perangkat_kontak_at_idx ON perangkat_kontak (at DESC);
CREATE INDEX IF NOT EXISTS perangkat_kontak_calling_idx ON perangkat_kontak (calling, at DESC);

-- Isi awal dari riwayat gambar dan MPPS yang sudah ada.
INSERT INTO perangkat (ae, modalitas, otomatis, pertama_terlihat, terakhir_terlihat, terakhir_gambar)
SELECT pengirim_ae, mode() WITHIN GROUP (ORDER BY modalitas), true, min(received_at), max(received_at), max(received_at)
FROM studies WHERE pengirim_ae <> '' GROUP BY pengirim_ae
ON CONFLICT (ae) DO NOTHING;

INSERT INTO perangkat (ae, otomatis, pertama_terlihat, terakhir_terlihat, terakhir_mpps)
SELECT calling_ae, true, min(created_at), max(updated_at), max(updated_at)
FROM mpps WHERE calling_ae <> '' GROUP BY calling_ae
ON CONFLICT (ae) DO UPDATE SET terakhir_mpps = EXCLUDED.terakhir_mpps,
    terakhir_terlihat = GREATEST(perangkat.terakhir_terlihat, EXCLUDED.terakhir_terlihat);
