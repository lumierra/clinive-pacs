package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Rekap untuk Dashboard dan Laporan. Semua berbasis order dengan jadwal di [dari, sampai).
//
// Waktu per order:
//   foto_at   = mulai difoto: laporan MPPS pertama dari alat, atau (kalau alat tidak lapor) gambar pertama diterima
//   gambar_at = gambar pertama diterima bridge
//   final_at  = ekspertise versi 1 difinalkan
//   tunggu    = final_at - foto_at (menit) → "waktu tunggu hasil" (SPM radiologi: thorax foto ≤ 3 jam)

const faktaCTE = `WITH f AS (
	SELECT o.id, o.accession, o.no_rm, o.nama, o.jk, o.tgl_lahir, o.no_registrasi, o.pemeriksaan_kode,
		o.pemeriksaan_nama, o.modalitas, o.dokter_pengirim, o.sumber, o.status, o.jadwal, o.created_at,
		m.mpps_at, s.gambar_at, s.jml_gambar, e.final_at, e.dokter_username, e.dokter_nama, e.kesan,
		COALESCE(m.mpps_at, s.gambar_at) AS foto_at,
		EXTRACT(EPOCH FROM e.final_at - COALESCE(m.mpps_at, s.gambar_at)) / 60 AS tunggu,
		EXTRACT(EPOCH FROM e.final_at - s.gambar_at) / 60 AS baca,
		(o.pemeriksaan_nama ILIKE '%thorax%' OR o.pemeriksaan_nama ILIKE '%toraks%') AS thorax
	FROM orders o
	LEFT JOIN LATERAL (SELECT min(created_at) AS mpps_at FROM mpps WHERE order_id = o.id) m ON true
	LEFT JOIN LATERAL (SELECT min(received_at) AS gambar_at, sum(jumlah_gambar) AS jml_gambar
		FROM studies WHERE order_id = o.id) s ON true
	LEFT JOIN ekspertise e ON e.order_id = o.id AND e.versi = 1 AND e.status = 'FINAL'
	WHERE o.jadwal >= $1 AND o.jadwal < $2
)
`

// Ringkasan: angka utama satu periode.
type Ringkasan struct {
	Order, Menunggu, Difoto, Selesai, Batal int
	Dibaca, BelumDibaca                     int
	TungguRata, TungguMedian                *float64 // menit, semua pemeriksaan
	TungguDihitung, TungguTepat             int      // tepat = ≤ 180 menit
	ThoraxRata                              *float64
	ThoraxDihitung, ThoraxTepat             int
	ThoraxTotalMenit                        float64
	TungguTotalMenit                        float64
}

func (s *Store) Ringkasan(ctx context.Context, dari, sampai time.Time) (Ringkasan, error) {
	var r Ringkasan
	err := s.Pool.QueryRow(ctx, faktaCTE+`SELECT count(*),
		count(*) FILTER (WHERE status = 'MENUNGGU'), count(*) FILTER (WHERE status = 'DIFOTO'),
		count(*) FILTER (WHERE status = 'SELESAI'), count(*) FILTER (WHERE status = 'DIBATALKAN'),
		count(final_at), count(*) FILTER (WHERE status = 'SELESAI' AND final_at IS NULL),
		avg(tunggu), percentile_cont(0.5) WITHIN GROUP (ORDER BY tunggu), count(tunggu),
		count(*) FILTER (WHERE tunggu <= 180), COALESCE(sum(tunggu), 0),
		avg(tunggu) FILTER (WHERE thorax), count(tunggu) FILTER (WHERE thorax),
		count(*) FILTER (WHERE thorax AND tunggu <= 180), COALESCE(sum(tunggu) FILTER (WHERE thorax), 0)
		FROM f`, dari, sampai).Scan(&r.Order, &r.Menunggu, &r.Difoto, &r.Selesai, &r.Batal, &r.Dibaca, &r.BelumDibaca,
		&r.TungguRata, &r.TungguMedian, &r.TungguDihitung, &r.TungguTepat, &r.TungguTotalMenit,
		&r.ThoraxRata, &r.ThoraxDihitung, &r.ThoraxTepat, &r.ThoraxTotalMenit)
	return r, err
}

// Hari: satu baris rekap harian (tanggal lokal).
type Hari struct {
	Tgl                                   time.Time
	Order, Selesai, Dibaca, Batal, Proses int
	TungguMedian                          *float64
}

// Harian mengembalikan setiap tanggal dalam rentang, termasuk yang kosong.
func (s *Store) Harian(ctx context.Context, dari, sampai time.Time, loc *time.Location) ([]Hari, error) {
	rows, err := s.Pool.Query(ctx, faktaCTE+`SELECT (jadwal AT TIME ZONE $3)::date AS tgl, count(*),
		count(*) FILTER (WHERE status = 'SELESAI'), count(final_at), count(*) FILTER (WHERE status = 'DIBATALKAN'),
		count(*) FILTER (WHERE status IN ('MENUNGGU', 'DIFOTO')),
		percentile_cont(0.5) WITHIN GROUP (ORDER BY tunggu)
		FROM f GROUP BY 1`, dari, sampai, loc.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ada := map[string]Hari{}
	for rows.Next() {
		var h Hari
		if err := rows.Scan(&h.Tgl, &h.Order, &h.Selesai, &h.Dibaca, &h.Batal, &h.Proses, &h.TungguMedian); err != nil {
			return nil, err
		}
		ada[h.Tgl.Format("2006-01-02")] = h
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Hari
	for d := dari.In(loc); d.Before(sampai); d = d.AddDate(0, 0, 1) {
		k := d.Format("2006-01-02")
		h, ok := ada[k]
		if !ok {
			h = Hari{}
		}
		h.Tgl = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
		out = append(out, h)
	}
	return out, nil
}

// Kelompok: rekap per pemeriksaan / modalitas / dokter.
type Kelompok struct {
	Kunci, Nama, Modalitas                string
	Jumlah, Selesai, Dibaca, Batal, Tepat int // Tepat = waktu tunggu hasil ≤ 180 menit
	MedianMenit                           *float64
}

func (s *Store) PerPemeriksaan(ctx context.Context, dari, sampai time.Time) ([]Kelompok, error) {
	return s.kelompok(ctx, `SELECT pemeriksaan_kode, pemeriksaan_nama, modalitas, count(*),
		count(*) FILTER (WHERE status = 'SELESAI'), count(final_at), count(*) FILTER (WHERE status = 'DIBATALKAN'),
		count(*) FILTER (WHERE tunggu <= 180),
		percentile_cont(0.5) WITHIN GROUP (ORDER BY tunggu)
		FROM f GROUP BY 1, 2, 3 ORDER BY 4 DESC, 2`, dari, sampai)
}

func (s *Store) PerModalitas(ctx context.Context, dari, sampai time.Time) ([]Kelompok, error) {
	return s.kelompok(ctx, `SELECT modalitas, modalitas, modalitas, count(*),
		count(*) FILTER (WHERE status = 'SELESAI'), count(final_at), count(*) FILTER (WHERE status = 'DIBATALKAN'),
		count(*) FILTER (WHERE tunggu <= 180),
		percentile_cont(0.5) WITHIN GROUP (ORDER BY tunggu)
		FROM f WHERE status <> 'DIBATALKAN' GROUP BY 1 ORDER BY 4 DESC`, dari, sampai)
}

// PerDokter: jumlah laporan awal yang difinalkan dokter pembaca, median waktu baca (gambar diterima → final).
func (s *Store) PerDokter(ctx context.Context, dari, sampai time.Time) ([]Kelompok, error) {
	return s.kelompok(ctx, `SELECT dokter_username, max(dokter_nama), '', count(*), 0, count(*), 0,
		count(*) FILTER (WHERE tunggu <= 180),
		percentile_cont(0.5) WITHIN GROUP (ORDER BY baca)
		FROM f WHERE final_at IS NOT NULL GROUP BY 1 ORDER BY 4 DESC, 2`, dari, sampai)
}

func (s *Store) kelompok(ctx context.Context, q string, dari, sampai time.Time) ([]Kelompok, error) {
	rows, err := s.Pool.Query(ctx, faktaCTE+q, dari, sampai)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Kelompok
	for rows.Next() {
		var k Kelompok
		if err := rows.Scan(&k.Kunci, &k.Nama, &k.Modalitas, &k.Jumlah, &k.Selesai, &k.Dibaca, &k.Batal, &k.Tepat, &k.MedianMenit); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// Rincian: satu baris per order untuk laporan.
type Rincian struct {
	Accession, NoRM, Nama, JK, NoRegistrasi, PemeriksaanNama, Modalitas string
	DokterPengirim, Sumber, Status, DokterNama, Kesan                   string
	TglLahir                                                            *time.Time
	Jadwal, CreatedAt                                                   time.Time
	FotoAt, GambarAt, FinalAt                                           *time.Time
	JmlGambar                                                           *int64
	Tunggu                                                              *float64
	Thorax                                                              bool
}

type RincianFilter struct {
	Dari, Sampai time.Time
	Modalitas    string
	Status       string
	Limit        int
}

func (s *Store) RincianOrder(ctx context.Context, f RincianFilter) ([]Rincian, error) {
	where, args := []string{"true"}, []any{f.Dari, f.Sampai}
	if f.Modalitas != "" {
		args = append(args, f.Modalitas)
		where = append(where, fmt.Sprintf("modalitas = $%d", len(args)))
	}
	switch f.Status {
	case "BELUM_DIBACA":
		where = append(where, "status = 'SELESAI' AND final_at IS NULL")
	case "DIBACA":
		where = append(where, "final_at IS NOT NULL")
	case "":
	default:
		args = append(args, f.Status)
		where = append(where, fmt.Sprintf("status = $%d", len(args)))
	}
	if f.Limit <= 0 {
		f.Limit = 50000
	}
	rows, err := s.Pool.Query(ctx, faktaCTE+fmt.Sprintf(`SELECT accession, no_rm, nama, jk, no_registrasi,
		pemeriksaan_nama, modalitas, dokter_pengirim, sumber, status, COALESCE(dokter_nama, ''), COALESCE(kesan, ''),
		tgl_lahir, jadwal, created_at, foto_at, gambar_at, final_at, jml_gambar, tunggu, thorax
		FROM f WHERE %s ORDER BY jadwal, id LIMIT %d`, strings.Join(where, " AND "), f.Limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rincian
	for rows.Next() {
		var r Rincian
		if err := rows.Scan(&r.Accession, &r.NoRM, &r.Nama, &r.JK, &r.NoRegistrasi, &r.PemeriksaanNama, &r.Modalitas,
			&r.DokterPengirim, &r.Sumber, &r.Status, &r.DokterNama, &r.Kesan, &r.TglLahir, &r.Jadwal, &r.CreatedAt,
			&r.FotoAt, &r.GambarAt, &r.FinalAt, &r.JmlGambar, &r.Tunggu, &r.Thorax); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AntrianTerlama: order yang gambarnya sudah masuk tapi belum ada ekspertise final, terlama dulu (Dashboard).
type AntriBaca struct {
	Accession, Nama, NoRM, PemeriksaanNama, Modalitas string
	GambarAt                                          time.Time
	AdaDraft                                          bool
}

func (s *Store) AntrianTerlama(ctx context.Context, limit int) ([]AntriBaca, int, error) {
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM orders o WHERE o.status = 'SELESAI'
		AND NOT EXISTS (SELECT 1 FROM ekspertise e WHERE e.order_id = o.id AND e.status = 'FINAL')`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT o.accession, o.nama, o.no_rm, o.pemeriksaan_nama, o.modalitas,
		COALESCE(o.selesai_at, o.updated_at),
		EXISTS (SELECT 1 FROM ekspertise e WHERE e.order_id = o.id AND e.status = 'DRAFT')
		FROM orders o WHERE o.status = 'SELESAI'
		AND NOT EXISTS (SELECT 1 FROM ekspertise e WHERE e.order_id = o.id AND e.status = 'FINAL')
		ORDER BY 6 LIMIT $1`, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []AntriBaca
	for rows.Next() {
		var a AntriBaca
		if err := rows.Scan(&a.Accession, &a.Nama, &a.NoRM, &a.PemeriksaanNama, &a.Modalitas, &a.GambarAt, &a.AdaDraft); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}
