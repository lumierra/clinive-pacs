package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---------- pengaturan (kunci-nilai yang diubah dari layar) ----------

// Pengaturan mengembalikan nilai yang diatur admin. ada=false berarti belum pernah
// diatur dari layar, sehingga pemanggil memakai nilai .env.
func (s *Store) Pengaturan(ctx context.Context, kunci string) (nilai string, ada bool, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT nilai FROM pengaturan WHERE kunci=$1`, kunci).Scan(&nilai)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return nilai, err == nil, err
}

func (s *Store) SetPengaturan(ctx context.Context, kunci, nilai, oleh string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO pengaturan(kunci, nilai, diubah_oleh, updated_at) VALUES ($1,$2,$3,now())
		ON CONFLICT (kunci) DO UPDATE SET nilai=EXCLUDED.nilai, diubah_oleh=EXCLUDED.diubah_oleh, updated_at=now()`,
		kunci, nilai, oleh)
	return err
}

// HapusPengaturan mengembalikan kunci ke nilai .env.
func (s *Store) HapusPengaturan(ctx context.Context, kunci string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM pengaturan WHERE kunci=$1`, kunci)
	return err
}

// ---------- klien API ----------

type APIKlien struct {
	ID         int64
	Nama       string
	Keterangan string
	TokenAwal  string
	Aktif      bool
	DibuatOleh string
	CreatedAt  time.Time
	TerakhirAt *time.Time
	TerakhirIP string
	JmlRequest int64
}

const klienCols = `id, nama, keterangan, token_awal, aktif, dibuat_oleh, created_at, terakhir_at, terakhir_ip, jml_request`

func scanKlien(row pgx.Row) (*APIKlien, error) {
	var k APIKlien
	err := row.Scan(&k.ID, &k.Nama, &k.Keterangan, &k.TokenAwal, &k.Aktif, &k.DibuatOleh, &k.CreatedAt,
		&k.TerakhirAt, &k.TerakhirIP, &k.JmlRequest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &k, err
}

func (s *Store) ListAPIKlien(ctx context.Context) ([]*APIKlien, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+klienCols+` FROM api_klien ORDER BY aktif DESC, nama`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*APIKlien
	for rows.Next() {
		k, err := scanKlien(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) InsertAPIKlien(ctx context.Context, nama, ket, hash, awal, oleh string) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO api_klien(nama, keterangan, token_hash, token_awal, dibuat_oleh) VALUES ($1,$2,$3,$4,$5)
		RETURNING id`, nama, ket, hash, awal, oleh).Scan(&id)
	return id, err
}

func (s *Store) APIKlienByID(ctx context.Context, id int64) (*APIKlien, error) {
	return scanKlien(s.Pool.QueryRow(ctx, `SELECT `+klienCols+` FROM api_klien WHERE id=$1`, id))
}

// APIKlienByHash mencari klien AKTIF pemilik token.
func (s *Store) APIKlienByHash(ctx context.Context, hash string) (*APIKlien, error) {
	return scanKlien(s.Pool.QueryRow(ctx, `SELECT `+klienCols+` FROM api_klien WHERE token_hash=$1 AND aktif`, hash))
}

func (s *Store) CatatPakaiKlien(ctx context.Context, id int64, ip string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE api_klien SET terakhir_at=now(), terakhir_ip=$2, jml_request=jml_request+1 WHERE id=$1`, id, ip)
	return err
}

func (s *Store) UbahAPIKlien(ctx context.Context, id int64, nama, ket string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE api_klien SET nama=$2, keterangan=$3 WHERE id=$1`, id, nama, ket)
	return err
}

func (s *Store) SetAktifAPIKlien(ctx context.Context, id int64, aktif bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE api_klien SET aktif=$2 WHERE id=$1`, id, aktif)
	return err
}

// GantiTokenAPIKlien: token lama langsung tidak berlaku.
func (s *Store) GantiTokenAPIKlien(ctx context.Context, id int64, hash, awal string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE api_klien SET token_hash=$2, token_awal=$3 WHERE id=$1`, id, hash, awal)
	return err
}

func (s *Store) DeleteAPIKlien(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM api_klien WHERE id=$1`, id)
	return err
}

// ---------- log API ----------

type APILog struct {
	ID        int64
	At        time.Time
	Arah      string // MASUK | KELUAR
	Klien     string
	Method    string
	URL       string
	Event     string
	Accession string
	Status    int
	DurasiMS  int
	IP        string
	ReqBody   string
	RespBody  string
	Galat     string
	// diisi saat daftar (tanpa isi body)
	ReqLen, RespLen int
}

// Sukses: 2xx. Status 0 berarti tidak tersambung.
func (l *APILog) Sukses() bool { return l.Status >= 200 && l.Status <= 299 && l.Galat == "" }

func (s *Store) InsertAPILog(ctx context.Context, l *APILog) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO api_log(arah, klien, method, url, event, accession, status, durasi_ms, ip, req_body, resp_body, galat)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		l.Arah, l.Klien, l.Method, l.URL, l.Event, l.Accession, l.Status, l.DurasiMS, l.IP, l.ReqBody, l.RespBody, l.Galat)
	return err
}

type APILogFilter struct {
	Dari, Sampai time.Time // [Dari, Sampai)
	Arah         string    // "" | MASUK | KELUAR
	Hasil        string    // "" | ok | gagal
	Klien        string
	Cari         string // accession, URL, atau event
	Limit        int
	Offset       int
}

func (f APILogFilter) where() (string, []any) {
	conds := []string{"at >= $1", "at < $2"}
	args := []any{f.Dari, f.Sampai}
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}
	if f.Arah != "" {
		add("arah = ?", f.Arah)
	}
	switch f.Hasil {
	case "ok":
		conds = append(conds, "status BETWEEN 200 AND 299 AND galat = ''")
	case "gagal":
		conds = append(conds, "NOT (status BETWEEN 200 AND 299 AND galat = '')")
	}
	if f.Klien != "" {
		add("klien = ?", f.Klien)
	}
	if q := strings.TrimSpace(f.Cari); q != "" {
		add("(accession ILIKE ? OR url ILIKE ? OR event ILIKE ?)", "%"+escapeLike(q)+"%")
	}
	return strings.Join(conds, " AND "), args
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ListAPILog mengembalikan satu halaman log (tanpa isi body) dan jumlah total.
func (s *Store) ListAPILog(ctx context.Context, f APILogFilter) ([]*APILog, int, error) {
	where, args := f.where()
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM api_log WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	args = append(args, f.Limit, f.Offset)
	rows, err := s.Pool.Query(ctx, fmt.Sprintf(`
		SELECT id, at, arah, klien, method, url, event, accession, status, durasi_ms, ip, galat,
			length(req_body), length(resp_body)
		FROM api_log WHERE %s ORDER BY at DESC, id DESC LIMIT $%d OFFSET $%d`, where, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*APILog
	for rows.Next() {
		var l APILog
		if err := rows.Scan(&l.ID, &l.At, &l.Arah, &l.Klien, &l.Method, &l.URL, &l.Event, &l.Accession,
			&l.Status, &l.DurasiMS, &l.IP, &l.Galat, &l.ReqLen, &l.RespLen); err != nil {
			return nil, 0, err
		}
		out = append(out, &l)
	}
	return out, total, rows.Err()
}

type RingkasLog struct{ Masuk, Keluar, Gagal, RataMS int }

func (s *Store) RingkasAPILog(ctx context.Context, f APILogFilter) (RingkasLog, error) {
	where, args := f.where()
	var r RingkasLog
	err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE arah='MASUK'), count(*) FILTER (WHERE arah='KELUAR'),
			count(*) FILTER (WHERE NOT (status BETWEEN 200 AND 299 AND galat = '')),
			COALESCE(round(avg(durasi_ms))::int, 0)
		FROM api_log WHERE `+where, args...).Scan(&r.Masuk, &r.Keluar, &r.Gagal, &r.RataMS)
	return r, err
}

func (s *Store) APILogByID(ctx context.Context, id int64) (*APILog, error) {
	var l APILog
	err := s.Pool.QueryRow(ctx, `
		SELECT id, at, arah, klien, method, url, event, accession, status, durasi_ms, ip, req_body, resp_body, galat
		FROM api_log WHERE id=$1`, id).Scan(&l.ID, &l.At, &l.Arah, &l.Klien, &l.Method, &l.URL, &l.Event,
		&l.Accession, &l.Status, &l.DurasiMS, &l.IP, &l.ReqBody, &l.RespBody, &l.Galat)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &l, err
}

// KlienDiLog: nama klien/tujuan yang pernah muncul di log (untuk pilihan filter).
func (s *Store) KlienDiLog(ctx context.Context) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT klien FROM api_log WHERE klien <> '' ORDER BY klien`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// TerakhirDipakai: waktu terakhir sebuah nama klien muncul di log masuk.
func (s *Store) TerakhirDipakai(ctx context.Context, klien string) (*time.Time, int64, error) {
	var t *time.Time
	var n int64
	err := s.Pool.QueryRow(ctx, `SELECT max(at), count(*) FROM api_log WHERE arah='MASUK' AND klien=$1`, klien).Scan(&t, &n)
	return t, n, err
}

// PurgeAPILog menghapus log yang lebih tua dari batas.
func (s *Store) PurgeAPILog(ctx context.Context, sebelum time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM api_log WHERE at < $1`, sebelum)
	return tag.RowsAffected(), err
}

// RingkasOutbox: jumlah kiriman webhook yang belum terkirim dan yang berhenti dicoba.
func (s *Store) RingkasOutbox(ctx context.Context) (antre, gagal int, err error) {
	err = s.Pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE sent_at IS NULL AND NOT gagal), count(*) FILTER (WHERE gagal AND sent_at IS NULL)
		FROM outbox`).Scan(&antre, &gagal)
	return
}
