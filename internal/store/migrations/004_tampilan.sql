-- Pengaturan Tampilan per user (tema, posisi menu, ukuran huruf, lebar), dibaca dashboard.
ALTER TABLE users ADD COLUMN IF NOT EXISTS tampilan jsonb;
