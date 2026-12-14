-- Status baru DIFOTO: alat melapor "sedang difoto" lewat MPPS.
ALTER TABLE orders DROP CONSTRAINT orders_status_check;
ALTER TABLE orders ADD CONSTRAINT orders_status_check
    CHECK (status IN ('MENUNGGU', 'DIFOTO', 'SELESAI', 'DIBATALKAN'));

-- Catatan MPPS dari alat (satu baris per Performed Procedure Step).
CREATE TABLE mpps (
    sop_uid    TEXT PRIMARY KEY,
    order_id   BIGINT REFERENCES orders(id),
    status     TEXT NOT NULL,              -- IN PROGRESS / COMPLETED / DISCONTINUED
    accession  TEXT NOT NULL DEFAULT '',
    study_uid  TEXT NOT NULL DEFAULT '',
    calling_ae TEXT NOT NULL DEFAULT '',
    alasan     TEXT NOT NULL DEFAULT '',   -- alasan dibatalkan di alat
    info       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX mpps_order_idx ON mpps (order_id);

-- Antrean meneruskan gambar ke tujuan DICOM lain (DICOM Router SATUSEHAT).
CREATE TABLE forward (
    id         BIGSERIAL PRIMARY KEY,
    study_id   BIGINT NOT NULL REFERENCES studies(id) ON DELETE CASCADE,
    tujuan     TEXT NOT NULL,              -- SATUSEHAT
    status     TEXT NOT NULL DEFAULT 'ANTRE' CHECK (status IN ('ANTRE', 'TERKIRIM', 'GAGAL')),
    attempts   INT NOT NULL DEFAULT 0,
    next_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error TEXT NOT NULL DEFAULT '',
    sent_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (study_id, tujuan)
);
CREATE INDEX forward_due_idx ON forward (next_at) WHERE status = 'ANTRE';

-- Verifikasi keaslian laporan cetak (QR). hash = sidik isi laporan saat final.
ALTER TABLE ekspertise ADD COLUMN kode_verifikasi TEXT UNIQUE;
ALTER TABLE ekspertise ADD COLUMN hash TEXT NOT NULL DEFAULT '';
