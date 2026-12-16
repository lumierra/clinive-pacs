package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Order struct {
	ID              int64
	Accession       string
	StudyUID        string
	SimrsOrderID    *string
	NoRM            string
	Nama            string
	TglLahir        *time.Time
	JK              string
	PemeriksaanKode string
	PemeriksaanNama string
	Modalitas       string
	StationAE       string
	DokterPengirim  string
	NoRegistrasi    string
	Jadwal          time.Time
	Status          string
	Sumber          string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	SelesaiAt       *time.Time
}

const orderCols = `id, accession, study_uid, simrs_order_id, no_rm, nama, tgl_lahir, jk,
	pemeriksaan_kode, pemeriksaan_nama, modalitas, station_ae, dokter_pengirim, no_registrasi,
	jadwal, status, sumber, created_at, updated_at, selesai_at`

func scanOrder(row pgx.Row) (*Order, error) {
	var o Order
	err := row.Scan(&o.ID, &o.Accession, &o.StudyUID, &o.SimrsOrderID, &o.NoRM, &o.Nama, &o.TglLahir, &o.JK,
		&o.PemeriksaanKode, &o.PemeriksaanNama, &o.Modalitas, &o.StationAE, &o.DokterPengirim, &o.NoRegistrasi,
		&o.Jadwal, &o.Status, &o.Sumber, &o.CreatedAt, &o.UpdatedAt, &o.SelesaiAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &o, err
}

func collectOrders(rows pgx.Rows, err error) ([]*Order, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

var ErrAccessionDipakai = errors.New("accession sudah dipakai order lain")

// FormatAcc: aturan accession otomatis (diatur di Pengaturan › Format Worklist).
type FormatAcc struct {
	Prefix  string // mis. RAD
	Tanggal string // YYMMDD | YYYYMMDD
	Digit   int    // panjang nomor urut harian
}

// Contoh: accession dengan nomor urut n pada hari itu.
func (f FormatAcc) Contoh(hari time.Time, n int) string {
	if f.Digit == 0 {
		f = FormatAcc{"RAD", "YYMMDD", 4}
	}
	tgl := hari.Format("060102")
	if f.Tanggal == "YYYYMMDD" {
		tgl = hari.Format("20060102")
	}
	return fmt.Sprintf("%s%s%0*d", f.Prefix, tgl, f.Digit, n)
}

// nextAccession membuat nomor PREFIX+TANGGAL+NNNN, aman dipanggil bersamaan (row lock).
// Nomor yang kebetulan sudah dipakai (mis. setelah format diubah) dilewati.
func nextAccession(ctx context.Context, tx pgx.Tx, hari time.Time, f FormatAcc) (string, error) {
	maks := 1
	for i := 0; i < max(f.Digit, 4); i++ {
		maks *= 10
	}
	for coba := 0; coba < 50; coba++ {
		var n int
		err := tx.QueryRow(ctx, `INSERT INTO accession_seq(tanggal, terakhir) VALUES ($1, 1)
			ON CONFLICT (tanggal) DO UPDATE SET terakhir = accession_seq.terakhir + 1
			RETURNING terakhir`, hari.Format("2006-01-02")).Scan(&n)
		if err != nil {
			return "", err
		}
		if n >= maks {
			return "", fmt.Errorf("nomor accession hari ini habis (maks %d); tambah digit di Pengaturan › Format Worklist", maks-1)
		}
		acc := f.Contoh(hari, n)
		var ada bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM orders WHERE accession=$1)`, acc).Scan(&ada); err != nil {
			return "", err
		}
		if !ada {
			return acc, nil
		}
	}
	return "", errors.New("tidak menemukan nomor accession kosong; periksa format accession")
}

// CreateOrder menyimpan order baru. Bila simrs_order_id sudah pernah dikirim,
// order lama dikembalikan dengan created=false (SIMRS aman mengirim ulang).
func (s *Store) CreateOrder(ctx context.Context, o *Order, loc *time.Location, fa FormatAcc, aktor string) (res *Order, created bool, err error) {
	if o.SimrsOrderID != nil {
		existing, err := scanOrder(s.Pool.QueryRow(ctx, `SELECT `+orderCols+` FROM orders WHERE simrs_order_id=$1`, *o.SimrsOrderID))
		if err == nil {
			return existing, false, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, false, err
		}
	}
	err = s.Tx(ctx, func(tx pgx.Tx) error {
		acc := o.Accession // boleh dari SIMRS (mis. agar sama dengan ServiceRequest SATUSEHAT)
		if acc == "" {
			if acc, err = nextAccession(ctx, tx, time.Now().In(loc), fa); err != nil {
				return err
			}
		}
		res, err = scanOrder(tx.QueryRow(ctx, `INSERT INTO orders (accession, study_uid, simrs_order_id, no_rm, nama,
			tgl_lahir, jk, pemeriksaan_kode, pemeriksaan_nama, modalitas, station_ae, dokter_pengirim,
			no_registrasi, jadwal, sumber)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING `+orderCols,
			acc, o.StudyUID, o.SimrsOrderID, o.NoRM, o.Nama, o.TglLahir, o.JK, o.PemeriksaanKode,
			o.PemeriksaanNama, o.Modalitas, o.StationAE, o.DokterPengirim, o.NoRegistrasi, o.Jadwal, o.Sumber))
		if err != nil {
			return err
		}
		return Audit(ctx, tx, aktor, "ORDER_BARU", acc, fmt.Sprintf("%s · %s · %s", o.NoRM, o.Nama, o.PemeriksaanNama))
	})
	if err != nil && o.Accession != "" && uniqueOn(err, "orders_accession_key") {
		return nil, false, ErrAccessionDipakai
	}
	if err != nil && isUniqueViolation(err) && o.SimrsOrderID != nil {
		// dua kiriman bersamaan dengan simrs_order_id sama: kembalikan yang menang
		existing, err2 := scanOrder(s.Pool.QueryRow(ctx, `SELECT `+orderCols+` FROM orders WHERE simrs_order_id=$1`, *o.SimrsOrderID))
		if err2 == nil {
			return existing, false, nil
		}
	}
	if err != nil {
		return nil, false, err
	}
	return res, true, nil
}

func (s *Store) OrderByAccession(ctx context.Context, db DB, acc string) (*Order, error) {
	return scanOrder(db.QueryRow(ctx, `SELECT `+orderCols+` FROM orders WHERE accession=$1`, acc))
}

func (s *Store) OrderByStudyUID(ctx context.Context, db DB, uid string) (*Order, error) {
	return scanOrder(db.QueryRow(ctx, `SELECT `+orderCols+` FROM orders WHERE study_uid=$1`, uid))
}

func (s *Store) OrderByID(ctx context.Context, db DB, id int64) (*Order, error) {
	return scanOrder(db.QueryRow(ctx, `SELECT `+orderCols+` FROM orders WHERE id=$1`, id))
}

type OrderFilter struct {
	Dari, Sampai time.Time // rentang jadwal [Dari, Sampai)
	Status       string
	Q            string // cari No RM / nama / accession
	Limit        int
}

func (s *Store) ListOrders(ctx context.Context, f OrderFilter) ([]*Order, error) {
	where := []string{"jadwal >= $1", "jadwal < $2"}
	args := []any{f.Dari, f.Sampai}
	if f.Status != "" {
		args = append(args, f.Status)
		where = append(where, fmt.Sprintf("status = $%d", len(args)))
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		args = append(args, "%"+q+"%")
		where = append(where, fmt.Sprintf("(no_rm ILIKE $%[1]d OR nama ILIKE $%[1]d OR accession ILIKE $%[1]d)", len(args)))
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 200
	}
	return collectOrders(s.Pool.Query(ctx, `SELECT `+orderCols+` FROM orders WHERE `+strings.Join(where, " AND ")+
		fmt.Sprintf(" ORDER BY jadwal DESC, id DESC LIMIT %d", f.Limit), args...))
}

// OrdersMenunggu dipakai saat mencocokkan gambar nyasar secara manual.
// No RM juga dicari tanpa tanda baca & nol di depan ("0-12-34" = "1234").
func (s *Store) OrdersMenunggu(ctx context.Context, q string) ([]*Order, error) {
	q = strings.TrimSpace(q)
	var rm strings.Builder
	for _, r := range strings.ToUpper(q) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			rm.WriteRune(r)
		}
	}
	norm := strings.TrimLeft(rm.String(), "0")
	return collectOrders(s.Pool.Query(ctx, `SELECT `+orderCols+` FROM orders
		WHERE status IN ('MENUNGGU','DIFOTO') AND ($1='' OR no_rm ILIKE '%'||$1||'%' OR nama ILIKE '%'||$1||'%' OR accession ILIKE '%'||$1||'%'
			OR ($2 <> '' AND ltrim(regexp_replace(upper(no_rm), '[^A-Z0-9]', '', 'g'), '0') = $2))
		ORDER BY jadwal DESC LIMIT 50`, q, norm))
}

// OrdersAktifRentang: order yang belum selesai dengan jadwal di [dari, sampai].
func (s *Store) OrdersAktifRentang(ctx context.Context, dari, sampai time.Time) ([]*Order, error) {
	return collectOrders(s.Pool.Query(ctx, `SELECT `+orderCols+` FROM orders
		WHERE status IN ('MENUNGGU','DIFOTO') AND jadwal BETWEEN $1 AND $2
		ORDER BY jadwal, id LIMIT 500`, dari, sampai))
}

// CancelOrder membatalkan order yang belum difoto.
func (s *Store) CancelOrder(ctx context.Context, acc, aktor, alasan string) (*Order, error) {
	var res *Order
	err := s.Tx(ctx, func(tx pgx.Tx) error {
		o, err := scanOrder(tx.QueryRow(ctx, `SELECT `+orderCols+` FROM orders WHERE accession=$1 FOR UPDATE`, acc))
		if err != nil {
			return err
		}
		if o.Status != "MENUNGGU" {
			return ErrConflict
		}
		res, err = scanOrder(tx.QueryRow(ctx, `UPDATE orders SET status='DIBATALKAN', updated_at=now()
			WHERE id=$1 RETURNING `+orderCols, o.ID))
		if err != nil {
			return err
		}
		return Audit(ctx, tx, aktor, "ORDER_BATAL", acc, alasan)
	})
	return res, err
}

// MarkSelesai dipanggil saat gambar untuk order ini diterima.
func (s *Store) MarkSelesai(ctx context.Context, tx pgx.Tx, orderID int64) error {
	_, err := tx.Exec(ctx, `UPDATE orders SET status='SELESAI', selesai_at=COALESCE(selesai_at, now()), updated_at=now()
		WHERE id=$1`, orderID)
	return err
}

type Stats struct {
	Menunggu, SelesaiHariIni, Nyasar, WebhookGagal, WebhookAntre int
}

func (s *Store) Stats(ctx context.Context, awalHari time.Time) (Stats, error) {
	var st Stats
	err := s.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM orders WHERE status IN ('MENUNGGU','DIFOTO')),
		(SELECT count(*) FROM orders WHERE status='SELESAI' AND selesai_at >= $1),
		(SELECT count(*) FROM studies WHERE status='NYASAR'),
		(SELECT count(*) FROM outbox WHERE gagal),
		(SELECT count(*) FROM outbox WHERE sent_at IS NULL AND NOT gagal)`, awalHari).
		Scan(&st.Menunggu, &st.SelesaiHariIni, &st.Nyasar, &st.WebhookGagal, &st.WebhookAntre)
	return st, err
}
