package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type Study struct {
	ID           int64
	StudyUID     string
	OrderID      *int64
	Status       string // COCOK / NYASAR
	Alasan       string
	Accession    string
	PatientID    string
	PatientName  string
	Modalitas    string
	StudyDate    string
	PengirimAE   string
	Folder       string
	JumlahGambar int
	ReceivedAt   time.Time
	UpdatedAt    time.Time
}

type Instance struct {
	ID             int64
	StudyID        int64
	SOPUID         string
	File           string
	Preview        string
	SeriesUID      string
	SeriesNumber   int
	InstanceNumber int
}

const instanceCols = `id, study_id, sop_uid, file, preview, series_uid, series_number, instance_number`

func scanInstance(row pgx.Row) (*Instance, error) {
	var in Instance
	err := row.Scan(&in.ID, &in.StudyID, &in.SOPUID, &in.File, &in.Preview, &in.SeriesUID, &in.SeriesNumber, &in.InstanceNumber)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &in, err
}

func collectInstances(rows pgx.Rows, err error) ([]*Instance, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Instance
	for rows.Next() {
		in, err := scanInstance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

const studyCols = `id, study_uid, order_id, status, alasan, accession, patient_id, patient_name,
	modalitas, study_date, pengirim_ae, folder, jumlah_gambar, received_at, updated_at`

func scanStudy(row pgx.Row) (*Study, error) {
	var s Study
	err := row.Scan(&s.ID, &s.StudyUID, &s.OrderID, &s.Status, &s.Alasan, &s.Accession, &s.PatientID,
		&s.PatientName, &s.Modalitas, &s.StudyDate, &s.PengirimAE, &s.Folder, &s.JumlahGambar,
		&s.ReceivedAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &s, err
}

func collectStudies(rows pgx.Rows, err error) ([]*Study, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Study
	for rows.Next() {
		s, err := scanStudy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (s *Store) StudyByUID(ctx context.Context, db DB, uid string) (*Study, error) {
	return scanStudy(db.QueryRow(ctx, `SELECT `+studyCols+` FROM studies WHERE study_uid=$1`, uid))
}

func (s *Store) StudyByID(ctx context.Context, db DB, id int64) (*Study, error) {
	return scanStudy(db.QueryRow(ctx, `SELECT `+studyCols+` FROM studies WHERE id=$1`, id))
}

func (s *Store) StudiesForOrder(ctx context.Context, orderID int64) ([]*Study, error) {
	return collectStudies(s.Pool.Query(ctx, `SELECT `+studyCols+` FROM studies WHERE order_id=$1 ORDER BY received_at`, orderID))
}

func (s *Store) StudiesNyasar(ctx context.Context) ([]*Study, error) {
	return collectStudies(s.Pool.Query(ctx, `SELECT `+studyCols+` FROM studies WHERE status='NYASAR' ORDER BY received_at DESC LIMIT 200`))
}

// UpsertStudy membuat studi baru atau memperbarui yang sudah ada (gambar susulan).
func (s *Store) UpsertStudy(ctx context.Context, tx pgx.Tx, st *Study) (*Study, error) {
	return scanStudy(tx.QueryRow(ctx, `INSERT INTO studies (study_uid, order_id, status, alasan, accession,
		patient_id, patient_name, modalitas, study_date, pengirim_ae, folder)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (study_uid) DO UPDATE SET
			order_id = EXCLUDED.order_id, status = EXCLUDED.status, alasan = EXCLUDED.alasan,
			accession = EXCLUDED.accession, patient_id = EXCLUDED.patient_id,
			patient_name = EXCLUDED.patient_name, updated_at = now()
		RETURNING `+studyCols,
		st.StudyUID, st.OrderID, st.Status, st.Alasan, st.Accession, st.PatientID, st.PatientName,
		st.Modalitas, st.StudyDate, st.PengirimAE, st.Folder))
}

// UpsertInstance mencatat satu gambar; gambar yang dikirim ulang menimpa catatan lama.
func (s *Store) UpsertInstance(ctx context.Context, tx pgx.Tx, in *Instance) error {
	_, err := tx.Exec(ctx, `INSERT INTO instances (study_id, sop_uid, file, preview, series_uid, series_number, instance_number)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (sop_uid) DO UPDATE SET study_id=EXCLUDED.study_id, file=EXCLUDED.file, preview=EXCLUDED.preview,
			series_uid=EXCLUDED.series_uid, series_number=EXCLUDED.series_number, instance_number=EXCLUDED.instance_number`,
		in.StudyID, in.SOPUID, in.File, in.Preview, in.SeriesUID, in.SeriesNumber, in.InstanceNumber)
	return err
}

func (s *Store) RefreshJumlahGambar(ctx context.Context, tx pgx.Tx, studyID int64) error {
	_, err := tx.Exec(ctx, `UPDATE studies SET jumlah_gambar=(SELECT count(*) FROM instances WHERE study_id=$1) WHERE id=$1`, studyID)
	return err
}

func (s *Store) Instances(ctx context.Context, studyID int64) ([]*Instance, error) {
	return collectInstances(s.Pool.Query(ctx, `SELECT `+instanceCols+` FROM instances WHERE study_id=$1
		ORDER BY series_number, instance_number, id`, studyID))
}

func (s *Store) InstanceByID(ctx context.Context, id int64) (*Instance, error) {
	return scanInstance(s.Pool.QueryRow(ctx, `SELECT `+instanceCols+` FROM instances WHERE id=$1`, id))
}

func (s *Store) InstanceBySOP(ctx context.Context, sop string) (*Instance, error) {
	return scanInstance(s.Pool.QueryRow(ctx, `SELECT `+instanceCols+` FROM instances WHERE sop_uid=$1`, sop))
}

// InstancesTanpaSeries dipakai backfill untuk gambar yang diterima sebelum tahap 2.
func (s *Store) InstancesTanpaSeries(ctx context.Context, limit int) ([]*Instance, error) {
	return collectInstances(s.Pool.Query(ctx, `SELECT `+instanceCols+` FROM instances WHERE series_uid='' LIMIT $1`, limit))
}

func (s *Store) SetInstanceSeries(ctx context.Context, id int64, seriesUID string, seriesNo, instNo int) error {
	_, err := s.Pool.Exec(ctx, `UPDATE instances SET series_uid=$2, series_number=$3, instance_number=$4 WHERE id=$1`,
		id, seriesUID, seriesNo, instNo)
	return err
}

// StudiesPasien mengembalikan studi COCOK milik satu pasien (untuk perbandingan foto lama di viewer).
func (s *Store) StudiesPasien(ctx context.Context, patientID string) ([]*Study, error) {
	return collectStudies(s.Pool.Query(ctx, `SELECT `+studyCols+` FROM studies WHERE status='COCOK' AND patient_id=$1
		ORDER BY received_at DESC LIMIT 50`, patientID))
}

// SetStudyCocok menautkan studi nyasar ke order (pencocokan manual).
func (s *Store) SetStudyCocok(ctx context.Context, tx pgx.Tx, studyID, orderID int64, acc, noRM, nama string) error {
	// hanya studi yang masih nyasar: mencegah satu studi dicocokkan dua kali
	// (mis. manual dan otomatis bersamaan)
	tag, err := tx.Exec(ctx, `UPDATE studies SET status='COCOK', alasan='', order_id=$2, accession=$3,
		patient_id=$4, patient_name=$5, updated_at=now() WHERE id=$1 AND status='NYASAR'`, studyID, orderID, acc, noRM, nama)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}
