-- Order pemeriksaan dari SIMRS. Satu order = satu Accession Number.
CREATE TABLE orders (
    id               BIGSERIAL PRIMARY KEY,
    accession        TEXT NOT NULL UNIQUE,
    study_uid        TEXT NOT NULL UNIQUE,      -- dibuat bridge, ikut dikirim di worklist
    simrs_order_id   TEXT UNIQUE,               -- kunci idempotensi dari SIMRS (boleh kosong)
    no_rm            TEXT NOT NULL,
    nama             TEXT NOT NULL,
    tgl_lahir        DATE,
    jk               TEXT NOT NULL DEFAULT '',  -- M / F / O
    pemeriksaan_kode TEXT NOT NULL,
    pemeriksaan_nama TEXT NOT NULL,
    modalitas        TEXT NOT NULL,
    station_ae       TEXT NOT NULL DEFAULT '',
    dokter_pengirim  TEXT NOT NULL DEFAULT '',
    no_registrasi    TEXT NOT NULL DEFAULT '',
    jadwal           TIMESTAMPTZ NOT NULL,
    status           TEXT NOT NULL DEFAULT 'MENUNGGU'
                     CHECK (status IN ('MENUNGGU', 'SELESAI', 'DIBATALKAN')),
    sumber           TEXT NOT NULL DEFAULT 'SIMRS', -- SIMRS / MANUAL
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    selesai_at       TIMESTAMPTZ
);
CREATE INDEX orders_jadwal_idx ON orders (jadwal DESC);
CREATE INDEX orders_status_idx ON orders (status);
CREATE INDEX orders_no_rm_idx ON orders (no_rm);

-- Penomoran Accession per hari: RAD + YYMMDD + 4 digit.
CREATE TABLE accession_seq (
    tanggal DATE PRIMARY KEY,
    terakhir INT NOT NULL
);

-- Studi (kumpulan gambar) yang diterima dari alat.
CREATE TABLE studies (
    id            BIGSERIAL PRIMARY KEY,
    study_uid     TEXT NOT NULL UNIQUE,
    order_id      BIGINT REFERENCES orders(id),
    status        TEXT NOT NULL CHECK (status IN ('COCOK', 'NYASAR')),
    alasan        TEXT NOT NULL DEFAULT '',     -- kenapa NYASAR
    accession     TEXT NOT NULL DEFAULT '',     -- seperti tertulis di file DICOM
    patient_id    TEXT NOT NULL DEFAULT '',
    patient_name  TEXT NOT NULL DEFAULT '',
    modalitas     TEXT NOT NULL DEFAULT '',
    study_date    TEXT NOT NULL DEFAULT '',
    pengirim_ae   TEXT NOT NULL DEFAULT '',
    folder        TEXT NOT NULL,
    jumlah_gambar INT NOT NULL DEFAULT 0,
    received_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX studies_order_idx ON studies (order_id);
CREATE INDEX studies_status_idx ON studies (status);

CREATE TABLE instances (
    id         BIGSERIAL PRIMARY KEY,
    study_id   BIGINT NOT NULL REFERENCES studies(id) ON DELETE CASCADE,
    sop_uid    TEXT NOT NULL UNIQUE,
    file       TEXT NOT NULL,                  -- relatif terhadap folder studi
    preview    TEXT NOT NULL DEFAULT '',       -- relatif terhadap folder studi
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX instances_study_idx ON instances (study_id);

-- Antrean kirim ke SIMRS (outbox): dikirim ulang sampai berhasil.
CREATE TABLE outbox (
    id         BIGSERIAL PRIMARY KEY,
    event      TEXT NOT NULL,
    payload    JSONB NOT NULL,
    attempts   INT NOT NULL DEFAULT 0,
    next_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error TEXT NOT NULL DEFAULT '',
    sent_at    TIMESTAMPTZ,
    gagal      BOOLEAN NOT NULL DEFAULT false,  -- berhenti dicoba, perlu tindakan manual
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX outbox_due_idx ON outbox (next_at) WHERE sent_at IS NULL AND NOT gagal;

CREATE TABLE users (
    id            BIGSERIAL PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    nama          TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE audit_log (
    id     BIGSERIAL PRIMARY KEY,
    at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    aktor  TEXT NOT NULL,     -- username, 'SIMRS', 'SISTEM', 'ALAT'
    aksi   TEXT NOT NULL,
    target TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT ''
);
CREATE INDEX audit_log_at_idx ON audit_log (at DESC);
