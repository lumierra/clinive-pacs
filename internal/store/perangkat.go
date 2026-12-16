package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Perangkat: alat radiologi yang terhubung ke bridge (kunci: AE Title alat).
type Perangkat struct {
	ID               int64
	AE               string
	Nama             string
	Modalitas        string
	Lokasi           string
	Alamat           string
	PortEcho         int
	Catatan          string
	Otomatis         bool
	PertamaTerlihat  *time.Time
	TerakhirTerlihat *time.Time
	TerakhirGambar   *time.Time
	TerakhirWorklist *time.Time
	TerakhirMPPS     *time.Time
	DiubahOleh       string

	GambarHariIni int // studi diterima sejak awal hari
	StudiTotal    int
	Ditolak24     int // sambungan ditolak 24 jam terakhir
}

// KontakAlat: satu baris riwayat sambungan alat → bridge.
type KontakAlat struct {
	ID       int64
	At       time.Time
	Layanan  string
	Alamat   string
	Calling  string
	Called   string
	Diterima bool
	Echo     bool
	Jumlah   int
	Aksi     string
	Nama     string // nama perangkat bila terdaftar
}

const kolomPerangkat = `p.id, p.ae, p.nama, p.modalitas, p.lokasi, p.alamat, p.port_echo, p.catatan, p.otomatis,
	p.pertama_terlihat, p.terakhir_terlihat, p.terakhir_gambar, p.terakhir_worklist, p.terakhir_mpps, p.diubah_oleh`

func (s *Store) ListPerangkat(ctx context.Context, awalHari time.Time) ([]Perangkat, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT `+kolomPerangkat+`,
			(SELECT count(*) FROM studies st WHERE st.pengirim_ae = p.ae AND st.received_at >= $1),
			(SELECT count(*) FROM studies st WHERE st.pengirim_ae = p.ae),
			(SELECT count(*) FROM perangkat_kontak k WHERE k.calling = p.ae AND NOT k.diterima AND k.at > now() - interval '24 hours')
		FROM perangkat p
		ORDER BY p.terakhir_terlihat DESC NULLS LAST, p.ae`, awalHari)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Perangkat
	for rows.Next() {
		var p Perangkat
		if err := rows.Scan(&p.ID, &p.AE, &p.Nama, &p.Modalitas, &p.Lokasi, &p.Alamat, &p.PortEcho, &p.Catatan, &p.Otomatis,
			&p.PertamaTerlihat, &p.TerakhirTerlihat, &p.TerakhirGambar, &p.TerakhirWorklist, &p.TerakhirMPPS, &p.DiubahOleh,
			&p.GambarHariIni, &p.StudiTotal, &p.Ditolak24); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetPerangkat(ctx context.Context, id int64) (*Perangkat, error) {
	var p Perangkat
	err := s.Pool.QueryRow(ctx, `SELECT `+kolomPerangkat+` FROM perangkat p WHERE p.id=$1`, id).Scan(
		&p.ID, &p.AE, &p.Nama, &p.Modalitas, &p.Lokasi, &p.Alamat, &p.PortEcho, &p.Catatan, &p.Otomatis,
		&p.PertamaTerlihat, &p.TerakhirTerlihat, &p.TerakhirGambar, &p.TerakhirWorklist, &p.TerakhirMPPS, &p.DiubahOleh)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &p, nil
}

// InsertPerangkat: alat yang didaftarkan manual (sebelum pernah terhubung).
func (s *Store) InsertPerangkat(ctx context.Context, p *Perangkat) error {
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO perangkat (ae, nama, modalitas, lokasi, alamat, port_echo, catatan, otomatis, diubah_oleh)
		VALUES ($1,$2,$3,$4,$5,$6,$7,false,$8) RETURNING id`,
		p.AE, p.Nama, p.Modalitas, p.Lokasi, p.Alamat, p.PortEcho, p.Catatan, p.DiubahOleh).Scan(&p.ID)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrDuplikat
	}
	return err
}

// UpdatePerangkat: AE Title tidak bisa diubah (itu identitas yang dikirim alat).
func (s *Store) UpdatePerangkat(ctx context.Context, p *Perangkat) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE perangkat SET nama=$2, modalitas=$3, lokasi=$4, alamat=$5, port_echo=$6, catatan=$7,
			otomatis=false, diubah_oleh=$8, updated_at=now()
		WHERE id=$1`, p.ID, p.Nama, p.Modalitas, p.Lokasi, p.Alamat, p.PortEcho, p.Catatan, p.DiubahOleh)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeletePerangkat: riwayat gambar & sambungan tetap ada. Bila alat menghubungi
// bridge lagi, alat tercatat ulang otomatis.
func (s *Store) DeletePerangkat(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM perangkat WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CatatKontak menyimpan satu sambungan alat dan memperbarui daftar perangkat
// (alat yang belum terdaftar ditambahkan otomatis).
func (s *Store) CatatKontak(ctx context.Context, k KontakAlat) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO perangkat_kontak (at, layanan, alamat, calling, called, diterima, echo, jumlah, aksi)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		k.At, k.Layanan, k.Alamat, k.Calling, k.Called, k.Diterima, k.Echo, k.Jumlah, k.Aksi); err != nil {
		return err
	}
	if k.Calling != "" {
		// waktu per layanan hanya diisi bila sambungan diterima dan bukan sekadar tes
		pakai := k.Diterima && !k.Echo
		var g, w, m *time.Time
		switch {
		case pakai && k.Layanan == "GAMBAR" && k.Jumlah > 0:
			g = &k.At
		case pakai && k.Layanan == "WORKLIST":
			w = &k.At
		case pakai && k.Layanan == "MPPS":
			m = &k.At
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO perangkat (ae, alamat, otomatis, pertama_terlihat, terakhir_terlihat, terakhir_gambar, terakhir_worklist, terakhir_mpps)
			VALUES ($1,$2,true,$3,$3,$4,$5,$6)
			ON CONFLICT (ae) DO UPDATE SET
				alamat = CASE WHEN EXCLUDED.alamat <> '' THEN EXCLUDED.alamat ELSE perangkat.alamat END,
				pertama_terlihat = COALESCE(perangkat.pertama_terlihat, EXCLUDED.pertama_terlihat),
				terakhir_terlihat = GREATEST(perangkat.terakhir_terlihat, EXCLUDED.terakhir_terlihat),
				terakhir_gambar = COALESCE(EXCLUDED.terakhir_gambar, perangkat.terakhir_gambar),
				terakhir_worklist = COALESCE(EXCLUDED.terakhir_worklist, perangkat.terakhir_worklist),
				terakhir_mpps = COALESCE(EXCLUDED.terakhir_mpps, perangkat.terakhir_mpps)`,
			k.Calling, k.Alamat, k.At, g, w, m); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ListKontak: riwayat sambungan terbaru, bisa disaring per AE alat.
func (s *Store) ListKontak(ctx context.Context, ae string, limit int) ([]KontakAlat, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT k.id, k.at, k.layanan, k.alamat, k.calling, k.called, k.diterima, k.echo, k.jumlah, k.aksi, COALESCE(p.nama, '')
		FROM perangkat_kontak k LEFT JOIN perangkat p ON p.ae = k.calling
		WHERE ($1 = '' OR k.calling = $1)
		ORDER BY k.at DESC, k.id DESC LIMIT $2`, ae, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KontakAlat
	for rows.Next() {
		var k KontakAlat
		if err := rows.Scan(&k.ID, &k.At, &k.Layanan, &k.Alamat, &k.Calling, &k.Called, &k.Diterima, &k.Echo, &k.Jumlah, &k.Aksi, &k.Nama); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) PurgeKontak(ctx context.Context, sebelum time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM perangkat_kontak WHERE at < $1`, sebelum)
	return tag.RowsAffected(), err
}

// HitungAudit: jumlah catatan audit dengan aksi tertentu sejak waktu tertentu.
func (s *Store) HitungAudit(ctx context.Context, aksi string, sejak time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE aksi=$1 AND at >= $2`, aksi, sejak).Scan(&n)
	return n, err
}
