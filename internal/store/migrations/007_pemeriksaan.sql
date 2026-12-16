-- Katalog pemeriksaan diatur dari layar (Pengaturan › Katalog Pemeriksaan).
-- Saat pertama kali tabel kosong, isinya diambil dari pemeriksaan.json.
CREATE TABLE IF NOT EXISTS pemeriksaan (
    kode            TEXT PRIMARY KEY,              -- kode yang dikirim SIMRS
    nama            TEXT NOT NULL,                 -- tampil di layar alat
    modalitas       TEXT NOT NULL,                 -- DX, CR, CT, US, ...
    station_ae      TEXT NOT NULL DEFAULT '',      -- AE Title alat tujuan (boleh kosong)
    template_temuan TEXT NOT NULL DEFAULT '',
    template_kesan  TEXT NOT NULL DEFAULT '',
    nonaktif        BOOLEAN NOT NULL DEFAULT false, -- tidak bisa dipesan lagi, riwayat tetap
    urutan          INT NOT NULL DEFAULT 0,
    diubah_oleh     TEXT NOT NULL DEFAULT '',
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
