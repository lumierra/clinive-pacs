-- Halaman kelola pengguna: akun bisa dinonaktifkan (tidak bisa login) tanpa menghapus riwayatnya.
ALTER TABLE users ADD COLUMN IF NOT EXISTS aktif BOOLEAN NOT NULL DEFAULT true;
-- dipakai kolom "login terakhir"
CREATE INDEX IF NOT EXISTS audit_log_login ON audit_log (aktor, at) WHERE aksi = 'LOGIN';
