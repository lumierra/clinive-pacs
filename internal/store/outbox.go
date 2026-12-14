package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type OutboxItem struct {
	ID        int64
	Event     string
	Payload   json.RawMessage
	Attempts  int
	NextAt    time.Time
	LastError string
	SentAt    *time.Time
	Gagal     bool
	CreatedAt time.Time
}

const outboxCols = `id, event, payload, attempts, next_at, last_error, sent_at, gagal, created_at`

func scanOutbox(row pgx.Row) (*OutboxItem, error) {
	var o OutboxItem
	err := row.Scan(&o.ID, &o.Event, &o.Payload, &o.Attempts, &o.NextAt, &o.LastError, &o.SentAt, &o.Gagal, &o.CreatedAt)
	return &o, err
}

// Enqueue menaruh pesan ke antrean di dalam transaksi yang sama dengan perubahan datanya,
// sehingga tidak ada hasil yang "lupa" dikirim ke SIMRS.
func (s *Store) Enqueue(ctx context.Context, db DB, event string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO outbox(event, payload) VALUES ($1, $2)`, event, b)
	return err
}

// ClaimDue mengambil pesan yang jatuh tempo dan menguncinya sementara (next_at dimundurkan)
// agar tidak dikirim dua kali bila ada lebih dari satu worker.
func (s *Store) ClaimDue(ctx context.Context, limit int, lease time.Duration) ([]*OutboxItem, error) {
	rows, err := s.Pool.Query(ctx, `UPDATE outbox SET next_at = now() + make_interval(secs => $2)
		WHERE id IN (SELECT id FROM outbox WHERE sent_at IS NULL AND NOT gagal AND next_at <= now()
			ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING `+outboxCols, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*OutboxItem
	for rows.Next() {
		o, err := scanOutbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) MarkSent(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, `UPDATE outbox SET sent_at=now(), attempts=attempts+1, last_error='' WHERE id=$1`, id)
	return err
}

func (s *Store) MarkRetry(ctx context.Context, id int64, next time.Time, errMsg string, gagal bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE outbox SET attempts=attempts+1, next_at=$2, last_error=$3, gagal=$4 WHERE id=$1`,
		id, next, errMsg, gagal)
	return err
}

// RetryNow menjadwalkan ulang pesan (termasuk yang sudah ditandai gagal) untuk segera dikirim.
func (s *Store) RetryNow(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE outbox SET gagal=false, next_at=now() WHERE id=$1 AND sent_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListOutbox(ctx context.Context, limit int) ([]*OutboxItem, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+outboxCols+` FROM outbox ORDER BY (sent_at IS NULL) DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*OutboxItem
	for rows.Next() {
		o, err := scanOutbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ---- user & audit ----

type User struct {
	ID           int64
	Username     string
	Nama         string
	PasswordHash string
	Role         string // ADMIN / RADIOGRAFER / DOKTER
	SIP          string // nomor SIP dokter, tampil di laporan
	Tampilan     []byte // JSON pengaturan tampilan (boleh kosong)
	Aktif        bool   // false = tidak bisa login
}

func (s *Store) CreateUser(ctx context.Context, username, nama, hash, role, sip string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO users(username, nama, password_hash, role, sip) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (username) DO UPDATE SET nama=EXCLUDED.nama, password_hash=EXCLUDED.password_hash,
			role=EXCLUDED.role, sip=EXCLUDED.sip, aktif=true`, username, nama, hash, role, sip)
	return err
}

func (s *Store) UserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	err := s.Pool.QueryRow(ctx, `SELECT id, username, nama, password_hash, role, sip, tampilan, aktif FROM users WHERE username=$1`, username).
		Scan(&u.ID, &u.Username, &u.Nama, &u.PasswordHash, &u.Role, &u.SIP, &u.Tampilan, &u.Aktif)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &u, err
}

// SetTampilan menyimpan pengaturan tampilan (JSON yang sudah dinormalisasi).
func (s *Store) SetTampilan(ctx context.Context, username string, js []byte) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET tampilan=$2 WHERE username=$1`, username, js)
	return err
}

// SetPassword mengganti hash password user.
func (s *Store) SetPassword(ctx context.Context, username, hash string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET password_hash=$2 WHERE username=$1`, username, hash)
	return err
}

type AuditEntry struct {
	At                          time.Time
	Aktor, Aksi, Target, Detail string
}

func (s *Store) ListAudit(ctx context.Context, limit int) ([]*AuditEntry, error) {
	rows, err := s.Pool.Query(ctx, `SELECT at, aktor, aksi, target, detail FROM audit_log ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AuditEntry
	for rows.Next() {
		var a AuditEntry
		if err := rows.Scan(&a.At, &a.Aktor, &a.Aksi, &a.Target, &a.Detail); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}
