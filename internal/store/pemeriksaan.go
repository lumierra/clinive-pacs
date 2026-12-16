package store

import (
	"context"
	"errors"
	"time"

	"bridge-radiologi/internal/config"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrDuplikat: data dengan kunci yang sama sudah ada.
var ErrDuplikat = errors.New("data sudah ada")

func (s *Store) ListPemeriksaan(ctx context.Context) ([]config.Pemeriksaan, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT kode, nama, modalitas, station_ae, template_temuan, template_kesan, nonaktif
		FROM pemeriksaan ORDER BY urutan, kode`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []config.Pemeriksaan
	for rows.Next() {
		var p config.Pemeriksaan
		if err := rows.Scan(&p.Kode, &p.Nama, &p.Modalitas, &p.StationAE, &p.TemplateTemuan, &p.TemplateKesan, &p.Nonaktif); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// IsiAwalPemeriksaan mengisi tabel dari pemeriksaan.json bila tabel masih kosong.
// Mengembalikan jumlah baris yang dimasukkan (0 bila tabel sudah berisi).
func (s *Store) IsiAwalPemeriksaan(ctx context.Context, list []config.Pemeriksaan) (int, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	// kunci tabel supaya dua proses tidak mengisi bersamaan
	if _, err := tx.Exec(ctx, `LOCK TABLE pemeriksaan IN EXCLUSIVE MODE`); err != nil {
		return 0, err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM pemeriksaan`).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, nil
	}
	for i, p := range list {
		if _, err := tx.Exec(ctx, `
			INSERT INTO pemeriksaan(kode, nama, modalitas, station_ae, template_temuan, template_kesan, nonaktif, urutan, diubah_oleh)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pemeriksaan.json')`,
			p.Kode, p.Nama, p.Modalitas, p.StationAE, p.TemplateTemuan, p.TemplateKesan, p.Nonaktif, (i+1)*10); err != nil {
			return 0, err
		}
	}
	return len(list), tx.Commit(ctx)
}

func (s *Store) InsertPemeriksaan(ctx context.Context, p config.Pemeriksaan, oleh string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO pemeriksaan(kode, nama, modalitas, station_ae, template_temuan, template_kesan, nonaktif, urutan, diubah_oleh)
		VALUES ($1,$2,$3,$4,$5,$6,false,(SELECT COALESCE(max(urutan),0)+10 FROM pemeriksaan),$7)`,
		p.Kode, p.Nama, p.Modalitas, p.StationAE, p.TemplateTemuan, p.TemplateKesan, oleh)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrDuplikat
	}
	return err
}

func (s *Store) UpdatePemeriksaan(ctx context.Context, p config.Pemeriksaan, oleh string) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE pemeriksaan SET nama=$2, modalitas=$3, station_ae=$4, template_temuan=$5, template_kesan=$6,
			diubah_oleh=$7, updated_at=now() WHERE kode=$1`,
		p.Kode, p.Nama, p.Modalitas, p.StationAE, p.TemplateTemuan, p.TemplateKesan, oleh)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) SetNonaktifPemeriksaan(ctx context.Context, kode string, nonaktif bool, oleh string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE pemeriksaan SET nonaktif=$2, diubah_oleh=$3, updated_at=now() WHERE kode=$1`, kode, nonaktif, oleh)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) DeletePemeriksaan(ctx context.Context, kode string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM pemeriksaan WHERE kode=$1`, kode)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Pemakaian pemeriksaan di order: jumlah dan kapan terakhir dipesan.
type Pemakaian struct {
	Jumlah   int
	Terakhir *time.Time
}

func (s *Store) PemakaianPemeriksaan(ctx context.Context) (map[string]Pemakaian, error) {
	rows, err := s.Pool.Query(ctx, `SELECT pemeriksaan_kode, count(*), max(created_at) FROM orders GROUP BY pemeriksaan_kode`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Pemakaian{}
	for rows.Next() {
		var k string
		var p Pemakaian
		if err := rows.Scan(&k, &p.Jumlah, &p.Terakhir); err != nil {
			return nil, err
		}
		out[k] = p
	}
	return out, rows.Err()
}

// JumlahOrderPemeriksaan: berapa order yang memakai kode ini (untuk mencegah hapus).
func (s *Store) JumlahOrderPemeriksaan(ctx context.Context, kode string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM orders WHERE pemeriksaan_kode=$1`, kode).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// AETerhubung: alat (AE Title) yang pernah mengirim gambar atau status MPPS ke bridge.
type AETerhubung struct {
	AE, Jenis string
	Jumlah    int
	Terakhir  time.Time
}

func (s *Store) DaftarAETerhubung(ctx context.Context) ([]AETerhubung, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT pengirim_ae, 'gambar', count(*), max(received_at) FROM studies WHERE pengirim_ae <> '' GROUP BY 1
		UNION ALL
		SELECT calling_ae, 'mpps', count(*), max(updated_at) FROM mpps WHERE calling_ae <> '' GROUP BY 1
		ORDER BY 4 DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AETerhubung
	for rows.Next() {
		var a AETerhubung
		if err := rows.Scan(&a.AE, &a.Jenis, &a.Jumlah, &a.Terakhir); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
