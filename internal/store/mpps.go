package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---------- MPPS ----------

type MPPS struct {
	SOPUID    string
	OrderID   *int64
	Status    string
	Accession string
	StudyUID  string
	CallingAE string
	Alasan    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SimpanMPPS mencatat kejadian MPPS dan menyesuaikan status order dalam satu transaksi.
// Mengembalikan status order sebelum & sesudah (sama bila tidak berubah).
func (s *Store) SimpanMPPS(ctx context.Context, m *MPPS, info json.RawMessage, fn func(tx pgx.Tx) error) error {
	return s.Tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO mpps (sop_uid, order_id, status, accession, study_uid, calling_ae, alasan, info)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (sop_uid) DO UPDATE SET order_id=COALESCE(EXCLUDED.order_id, mpps.order_id), status=EXCLUDED.status,
				alasan=EXCLUDED.alasan, info=EXCLUDED.info, updated_at=now()`,
			m.SOPUID, m.OrderID, m.Status, m.Accession, m.StudyUID, m.CallingAE, m.Alasan, info)
		if err != nil {
			return err
		}
		return fn(tx)
	})
}

// SetStatusOrder mengubah status hanya bila status saat ini = dari (aman dari balapan).
func (s *Store) SetStatusOrder(ctx context.Context, tx pgx.Tx, orderID int64, dari, ke string) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE orders SET status=$3, updated_at=now() WHERE id=$1 AND status=$2`, orderID, dari, ke)
	return tag.RowsAffected() == 1, err
}

func (s *Store) MPPSOrder(ctx context.Context, orderID int64) ([]*MPPS, error) {
	rows, err := s.Pool.Query(ctx, `SELECT sop_uid, order_id, status, accession, study_uid, calling_ae, alasan, created_at, updated_at
		FROM mpps WHERE order_id=$1 ORDER BY created_at`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*MPPS
	for rows.Next() {
		var m MPPS
		if err := rows.Scan(&m.SOPUID, &m.OrderID, &m.Status, &m.Accession, &m.StudyUID, &m.CallingAE, &m.Alasan,
			&m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &m)
	}
	return out, rows.Err()
}

// ---------- forward ke DICOM Router ----------

type Forward struct {
	ID        int64
	StudyID   int64
	Tujuan    string
	Status    string
	Attempts  int
	NextAt    time.Time
	LastError string
	SentAt    *time.Time
	UpdatedAt time.Time
	// untuk tampilan
	Accession string
	Nama      string
	Folder    string
}

// AntreForward menjadwalkan (ulang) pengiriman studi; dipanggil saat gambar cocok / gambar susulan.
func (s *Store) AntreForward(ctx context.Context, db DB, studyID int64, tujuan string) error {
	_, err := db.Exec(ctx, `INSERT INTO forward (study_id, tujuan) VALUES ($1,$2)
		ON CONFLICT (study_id, tujuan) DO UPDATE SET status='ANTRE', next_at=now(), updated_at=now()`, studyID, tujuan)
	return err
}

const forwardSelect = `SELECT f.id, f.study_id, f.tujuan, f.status, f.attempts, f.next_at, f.last_error, f.sent_at, f.updated_at,
	COALESCE(o.accession, s.accession), COALESCE(o.nama, s.patient_name), s.folder
	FROM forward f JOIN studies s ON s.id=f.study_id LEFT JOIN orders o ON o.id=s.order_id`

func scanForward(row pgx.Row) (*Forward, error) {
	var f Forward
	err := row.Scan(&f.ID, &f.StudyID, &f.Tujuan, &f.Status, &f.Attempts, &f.NextAt, &f.LastError, &f.SentAt, &f.UpdatedAt,
		&f.Accession, &f.Nama, &f.Folder)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &f, err
}

// ClaimForward mengambil antrean yang jatuh tempo dan menundanya sementara (lease).
func (s *Store) ClaimForward(ctx context.Context, limit int, lease time.Duration) ([]*Forward, error) {
	rows, err := s.Pool.Query(ctx, `WITH c AS (
			UPDATE forward SET next_at = now() + make_interval(secs => $2)
			WHERE id IN (SELECT id FROM forward WHERE status='ANTRE' AND next_at <= now() ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED)
			RETURNING id)
		`+forwardSelect+` WHERE f.id IN (SELECT id FROM c)`, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Forward
	for rows.Next() {
		f, err := scanForward(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) ForwardSelesai(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, `UPDATE forward SET status='TERKIRIM', sent_at=now(), attempts=attempts+1, last_error='',
		updated_at=now() WHERE id=$1`, id)
	return err
}

func (s *Store) ForwardGagal(ctx context.Context, id int64, next time.Time, msg string, berhenti bool) error {
	status := "ANTRE"
	if berhenti {
		status = "GAGAL"
	}
	_, err := s.Pool.Exec(ctx, `UPDATE forward SET status=$2, attempts=attempts+1, next_at=$3, last_error=$4, updated_at=now()
		WHERE id=$1`, id, status, next, msg)
	return err
}

func (s *Store) ForwardUlang(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE forward SET status='ANTRE', next_at=now(), updated_at=now() WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) ListForward(ctx context.Context, limit int) ([]*Forward, error) {
	rows, err := s.Pool.Query(ctx, forwardSelect+` ORDER BY (f.status<>'TERKIRIM') DESC, f.updated_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Forward
	for rows.Next() {
		f, err := scanForward(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ForwardOrder: status kirim SATUSEHAT semua studi milik order.
func (s *Store) ForwardOrder(ctx context.Context, orderID int64) ([]*Forward, error) {
	rows, err := s.Pool.Query(ctx, forwardSelect+` WHERE s.order_id=$1 ORDER BY f.id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Forward
	for rows.Next() {
		f, err := scanForward(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ---------- verifikasi laporan ----------

func (s *Store) SetVerifikasi(ctx context.Context, tx pgx.Tx, eksID int64, kode, hash string) error {
	_, err := tx.Exec(ctx, `UPDATE ekspertise SET kode_verifikasi=$2, hash=$3 WHERE id=$1`, eksID, kode, hash)
	return err
}

type Verifikasi struct {
	E          *Ekspertise
	O          *Order
	Hash, Kode string
}

func (s *Store) CariVerifikasi(ctx context.Context, kode string) (*Verifikasi, error) {
	var orderID int64
	var v Verifikasi
	err := s.Pool.QueryRow(ctx, `SELECT order_id, hash, kode_verifikasi FROM ekspertise WHERE kode_verifikasi=$1 AND status='FINAL'`, kode).
		Scan(&orderID, &v.Hash, &v.Kode)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if v.O, err = s.OrderByID(ctx, s.Pool, orderID); err != nil {
		return nil, err
	}
	if v.E, err = scanEks(s.Pool.QueryRow(ctx, `SELECT `+eksCols+` FROM ekspertise WHERE kode_verifikasi=$1`, kode)); err != nil {
		return nil, err
	}
	return &v, nil
}
