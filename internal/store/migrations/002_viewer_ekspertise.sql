-- Data series per gambar (dibutuhkan viewer DICOMweb). Data lama diisi oleh backfill saat start.
ALTER TABLE instances ADD COLUMN series_uid TEXT NOT NULL DEFAULT '';
ALTER TABLE instances ADD COLUMN series_number INT NOT NULL DEFAULT 0;
ALTER TABLE instances ADD COLUMN instance_number INT NOT NULL DEFAULT 0;
CREATE INDEX instances_series_idx ON instances (series_uid);

-- Peran user: ADMIN (semua), RADIOGRAFER (order & gambar), DOKTER (baca & ekspertise).
ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'ADMIN'
    CHECK (role IN ('ADMIN', 'RADIOGRAFER', 'DOKTER'));
ALTER TABLE users ADD COLUMN sip TEXT NOT NULL DEFAULT '';

-- Ekspertise (hasil bacaan). versi 1 = laporan awal, versi >1 = addendum.
-- Laporan FINAL tidak pernah diubah; koreksi dibuat sebagai addendum.
CREATE TABLE ekspertise (
    id              BIGSERIAL PRIMARY KEY,
    order_id        BIGINT NOT NULL REFERENCES orders(id),
    versi           INT NOT NULL DEFAULT 1,
    status          TEXT NOT NULL CHECK (status IN ('DRAFT', 'FINAL')),
    temuan          TEXT NOT NULL DEFAULT '',
    kesan           TEXT NOT NULL DEFAULT '',
    saran           TEXT NOT NULL DEFAULT '',
    dokter_username TEXT NOT NULL,
    dokter_nama     TEXT NOT NULL,
    dokter_sip      TEXT NOT NULL DEFAULT '',
    rev             INT NOT NULL DEFAULT 1,   -- naik tiap simpan, untuk cegah saling timpa
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    final_at        TIMESTAMPTZ,
    UNIQUE (order_id, versi)
);
-- hanya boleh ada satu DRAFT per order
CREATE UNIQUE INDEX ekspertise_satu_draft ON ekspertise (order_id) WHERE status = 'DRAFT';
