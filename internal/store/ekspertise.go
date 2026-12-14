package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type Ekspertise struct {
	ID             int64
	OrderID        int64
	Versi          int
	Status         string // DRAFT / FINAL
	Temuan         string
	Kesan          string
	Saran          string
	DokterUsername string
	DokterNama     string
	DokterSIP      string
	Rev            int
	CreatedAt      time.Time
	UpdatedAt      time.Time
	FinalAt        *time.Time
	KodeVerifikasi *string
	Hash           string
}

const eksCols = `id, order_id, versi, status, temuan, kesan, saran, dokter_username, dokter_nama, dokter_sip,
	rev, created_at, updated_at, final_at, kode_verifikasi, hash`

// ErrStale: laporan sudah diubah orang lain sejak dibuka.
var ErrStale = errors.New("ekspertise sudah diubah pengguna lain, muat ulang halaman")

func scanEks(row pgx.Row) (*Ekspertise, error) {
	var e Ekspertise
	err := row.Scan(&e.ID, &e.OrderID, &e.Versi, &e.Status, &e.Temuan, &e.Kesan, &e.Saran, &e.DokterUsername,
		&e.DokterNama, &e.DokterSIP, &e.Rev, &e.CreatedAt, &e.UpdatedAt, &e.FinalAt, &e.KodeVerifikasi, &e.Hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &e, err
}

// EkspertiseOrder mengembalikan semua versi laporan satu order, urut versi.
func (s *Store) EkspertiseOrder(ctx context.Context, orderID int64) ([]*Ekspertise, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+eksCols+` FROM ekspertise WHERE order_id=$1 ORDER BY versi`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Ekspertise
	for rows.Next() {
		e, err := scanEks(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type EksInput struct {
	Temuan, Kesan, Saran string
	Rev                  int // rev yang dilihat user saat membuka form (0 = belum ada draft)
}

// SimpanDraft membuat atau memperbarui draft. Draft baru setelah ada FINAL otomatis jadi addendum.
func (s *Store) SimpanDraft(ctx context.Context, orderID int64, in EksInput, u *User) (*Ekspertise, error) {
	var res *Ekspertise
	err := s.Tx(ctx, func(tx pgx.Tx) error {
		// kunci order supaya dua dokter tidak membuat draft bersamaan
		if _, err := tx.Exec(ctx, `SELECT 1 FROM orders WHERE id=$1 FOR UPDATE`, orderID); err != nil {
			return err
		}
		draft, err := scanEks(tx.QueryRow(ctx, `SELECT `+eksCols+` FROM ekspertise WHERE order_id=$1 AND status='DRAFT'`, orderID))
		switch {
		case errors.Is(err, ErrNotFound):
			if in.Rev != 0 {
				return ErrStale // draft yang sedang diedit sudah difinalkan orang lain
			}
			var versi int
			if err := tx.QueryRow(ctx, `SELECT COALESCE(max(versi),0)+1 FROM ekspertise WHERE order_id=$1`, orderID).Scan(&versi); err != nil {
				return err
			}
			res, err = scanEks(tx.QueryRow(ctx, `INSERT INTO ekspertise (order_id, versi, status, temuan, kesan, saran,
				dokter_username, dokter_nama, dokter_sip) VALUES ($1,$2,'DRAFT',$3,$4,$5,$6,$7,$8) RETURNING `+eksCols,
				orderID, versi, in.Temuan, in.Kesan, in.Saran, u.Username, u.Nama, u.SIP))
			if err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			if draft.Rev != in.Rev {
				return ErrStale
			}
			res, err = scanEks(tx.QueryRow(ctx, `UPDATE ekspertise SET temuan=$2, kesan=$3, saran=$4, dokter_username=$5,
				dokter_nama=$6, dokter_sip=$7, rev=rev+1, updated_at=now() WHERE id=$1 RETURNING `+eksCols,
				draft.ID, in.Temuan, in.Kesan, in.Saran, u.Username, u.Nama, u.SIP))
			if err != nil {
				return err
			}
		}
		return Audit(ctx, tx, u.Username, "EKSPERTISE_DRAFT", fmt.Sprint(orderID), fmt.Sprintf("versi %d rev %d", res.Versi, res.Rev))
	})
	return res, err
}

// Finalisasi mengunci draft menjadi FINAL; fn dipanggil di dalam transaksi yang sama
// (dipakai untuk memasukkan webhook ke antrean).
func (s *Store) Finalisasi(ctx context.Context, eksID int64, rev int, u *User, fn func(tx pgx.Tx, e *Ekspertise) error) (*Ekspertise, error) {
	var res *Ekspertise
	err := s.Tx(ctx, func(tx pgx.Tx) error {
		e, err := scanEks(tx.QueryRow(ctx, `SELECT `+eksCols+` FROM ekspertise WHERE id=$1 FOR UPDATE`, eksID))
		if err != nil {
			return err
		}
		if e.Status != "DRAFT" || e.Rev != rev {
			return ErrStale
		}
		res, err = scanEks(tx.QueryRow(ctx, `UPDATE ekspertise SET status='FINAL', final_at=now(), updated_at=now(),
			dokter_username=$2, dokter_nama=$3, dokter_sip=$4 WHERE id=$1 RETURNING `+eksCols, eksID, u.Username, u.Nama, u.SIP))
		if err != nil {
			return err
		}
		if err := Audit(ctx, tx, u.Username, "EKSPERTISE_FINAL", fmt.Sprint(e.OrderID), fmt.Sprintf("versi %d", e.Versi)); err != nil {
			return err
		}
		return fn(tx, res)
	})
	return res, err
}

// HapusDraft membuang draft yang belum difinalkan.
func (s *Store) HapusDraft(ctx context.Context, orderID int64, user string) error {
	return s.Tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM ekspertise WHERE order_id=$1 AND status='DRAFT'`, orderID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return Audit(ctx, tx, user, "EKSPERTISE_HAPUS_DRAFT", fmt.Sprint(orderID), "")
	})
}

// AntrianBaca: order yang gambarnya sudah ada.
// belum=true  → belum punya laporan FINAL (antrian dokter)
// belum=false → sudah FINAL (riwayat), dalam rentang tanggal selesai.
type BacaRow struct {
	Order       *Order
	EksStatus   string // BELUM / DRAFT / FINAL
	DraftOleh   string
	FinalAt     *time.Time
	AdaAddendum bool
}

func (s *Store) AntrianBaca(ctx context.Context, belum bool, dari, sampai time.Time) ([]*BacaRow, error) {
	q := `SELECT ` + prefixed("o.", orderCols) + `,
		CASE WHEN f.order_id IS NOT NULL THEN 'FINAL' WHEN d.order_id IS NOT NULL THEN 'DRAFT' ELSE 'BELUM' END,
		COALESCE(d.dokter_nama, ''), f.final_at, COALESCE(f.n > 1, false)
		FROM orders o
		LEFT JOIN (SELECT order_id, max(final_at) AS final_at, count(*) AS n FROM ekspertise WHERE status='FINAL' GROUP BY order_id) f ON f.order_id=o.id
		LEFT JOIN ekspertise d ON d.order_id=o.id AND d.status='DRAFT'
		WHERE o.status='SELESAI' AND `
	var args []any
	if belum {
		q += `f.order_id IS NULL ORDER BY o.selesai_at LIMIT 300`
	} else {
		q += `f.order_id IS NOT NULL AND f.final_at >= $1 AND f.final_at < $2 ORDER BY f.final_at DESC LIMIT 300`
		args = []any{dari, sampai}
	}
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*BacaRow
	for rows.Next() {
		var o Order
		r := &BacaRow{Order: &o}
		if err := rows.Scan(&o.ID, &o.Accession, &o.StudyUID, &o.SimrsOrderID, &o.NoRM, &o.Nama, &o.TglLahir, &o.JK,
			&o.PemeriksaanKode, &o.PemeriksaanNama, &o.Modalitas, &o.StationAE, &o.DokterPengirim, &o.NoRegistrasi,
			&o.Jadwal, &o.Status, &o.Sumber, &o.CreatedAt, &o.UpdatedAt, &o.SelesaiAt,
			&r.EksStatus, &r.DraftOleh, &r.FinalAt, &r.AdaAddendum); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// EksStatusMap mengembalikan status ekspertise untuk sekumpulan order (tabel dashboard).
func (s *Store) EksStatusMap(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT order_id, CASE WHEN bool_or(status='FINAL') THEN 'FINAL' ELSE 'DRAFT' END
		FROM ekspertise WHERE order_id = ANY($1) GROUP BY order_id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var st string
		if err := rows.Scan(&id, &st); err != nil {
			return nil, err
		}
		out[id] = st
	}
	return out, rows.Err()
}

func prefixed(p, cols string) string {
	out := ""
	for i, c := range splitCols(cols) {
		if i > 0 {
			out += ", "
		}
		out += p + c
	}
	return out
}

func splitCols(cols string) []string {
	var out []string
	cur := ""
	for _, r := range cols {
		switch r {
		case ',':
			out = append(out, cur)
			cur = ""
		case ' ', '\n', '\t':
		default:
			cur += string(r)
		}
	}
	return append(out, cur)
}
