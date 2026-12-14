#!/usr/bin/env bash
# Membuat user & database bridge di PostgreSQL lokal (sekali saja; aman dijalankan ulang).
# Nilai diambil dari .env: DB_NAME, DB_USER, DB_PASSWORD. Butuh sudo (akun postgres).
set -euo pipefail
cd "$(dirname "$0")/.."
[ -f .env ] || { echo ".env belum ada"; exit 1; }
DB_NAME=$(grep -E '^DB_NAME=' .env | cut -d= -f2-)
DB_USER=$(grep -E '^DB_USER=' .env | cut -d= -f2-)
DB_PASSWORD=$(grep -E '^DB_PASSWORD=' .env | cut -d= -f2-)
for v in DB_NAME DB_USER DB_PASSWORD; do [ -n "${!v}" ] || { echo "$v kosong di .env"; exit 1; }; done
[[ "$DB_NAME$DB_USER" =~ ^[a-z_][a-z0-9_]*$ ]] || { echo "DB_NAME/DB_USER hanya huruf kecil, angka, _"; exit 1; }
[[ "$DB_PASSWORD" =~ ^[A-Za-z0-9]+$ ]] || { echo "DB_PASSWORD hanya huruf & angka (dipakai di URL koneksi)"; exit 1; }

sudo -u postgres psql -v ON_ERROR_STOP=1 -q <<SQL
\set pw '$DB_PASSWORD'
SELECT format('CREATE ROLE %I LOGIN', '$DB_USER') WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '$DB_USER') \gexec
ALTER ROLE $DB_USER WITH LOGIN PASSWORD :'pw';
SELECT format('CREATE DATABASE %I OWNER %I', '$DB_NAME', '$DB_USER') WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = '$DB_NAME') \gexec
REVOKE ALL ON DATABASE $DB_NAME FROM PUBLIC;
SQL
echo "Database '$DB_NAME' (user '$DB_USER') siap di PostgreSQL lokal."
PGPASSWORD="$DB_PASSWORD" psql -h 127.0.0.1 -U "$DB_USER" -d "$DB_NAME" -tAc "select 'Tes login: OK, ' || version()"
