package store

import (
	"context"
	"errors"
	"time"
)

var (
	ErrUsernameDipakai = errors.New("username sudah dipakai")
	ErrPunyaRiwayat    = errors.New("pengguna punya riwayat ekspertise")
)

// UserRow: baris tabel halaman Pengguna.
type UserRow struct {
	User
	CreatedAt     time.Time
	JmlEkspertise int
	LoginTerakhir *time.Time
}

func (s *Store) ListUsers(ctx context.Context) ([]UserRow, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT u.id, u.username, u.nama, u.role, u.sip, u.aktif, u.created_at,
			(SELECT count(*) FROM ekspertise e WHERE e.dokter_username = u.username),
			(SELECT max(a.at) FROM audit_log a WHERE a.aksi = 'LOGIN' AND a.aktor = u.username)
		FROM users u
		ORDER BY u.aktif DESC, u.nama`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserRow
	for rows.Next() {
		var r UserRow
		if err := rows.Scan(&r.ID, &r.Username, &r.Nama, &r.Role, &r.SIP, &r.Aktif, &r.CreatedAt,
			&r.JmlEkspertise, &r.LoginTerakhir); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertUser membuat akun baru; username yang sudah ada menghasilkan ErrUsernameDipakai.
func (s *Store) InsertUser(ctx context.Context, u User) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO users(username, nama, password_hash, role, sip, aktif) VALUES ($1,$2,$3,$4,$5,$6)`,
		u.Username, u.Nama, u.PasswordHash, u.Role, u.SIP, u.Aktif)
	if uniqueOn(err, "users_username_key") {
		return ErrUsernameDipakai
	}
	return err
}

// UpdateUser mengubah data akun (bukan username dan password).
func (s *Store) UpdateUser(ctx context.Context, username, nama, role, sip string, aktif bool) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE users SET nama=$2, role=$3, sip=$4, aktif=$5 WHERE username=$1`,
		username, nama, role, sip, aktif)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) SetAktif(ctx context.Context, username string, aktif bool) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE users SET aktif=$2 WHERE username=$1`, username, aktif)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// DeleteUser menghapus akun. Dokter yang pernah menulis ekspertise tidak boleh dihapus
// (namanya tercatat di laporan) — nonaktifkan saja.
func (s *Store) DeleteUser(ctx context.Context, username string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM users u WHERE u.username=$1
		AND NOT EXISTS (SELECT 1 FROM ekspertise e WHERE e.dokter_username = u.username)`, username)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.UserByUsername(ctx, username); err != nil {
			return err
		}
		return ErrPunyaRiwayat
	}
	return nil
}

// AdminAktifLain menghitung admin aktif selain username — supaya admin terakhir tidak hilang.
func (s *Store) AdminAktifLain(ctx context.Context, username string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='ADMIN' AND aktif AND username<>$1`, username).Scan(&n)
	return n, err
}
