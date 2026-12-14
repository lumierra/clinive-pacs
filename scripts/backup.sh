#!/usr/bin/env bash
# Backup Bridge Radiologi: database (pg_dump) + folder gambar (rsync bertahap) + konfigurasi.
# Pengaturan di .env:
#   BACKUP_DIR        tujuan backup utama            (bawaan /data/backup-radiologi)
#   BACKUP_SIMPAN_HARI  lama file database disimpan    (bawaan 30)
#   BACKUP_SALINAN    salinan kedua, opsional: folder (mis. harddisk eksternal /media/usb/backup)
#                     atau rsync ssh (mis. backup@192.168.1.20:/volume1/radiologi)
# Jalankan manual:  bash scripts/backup.sh      Otomatis: bash scripts/pasang-backup-otomatis.sh
set -Eeuo pipefail
umask 077   # backup berisi data pasien: hanya pemilik yang bisa membaca
cd "$(dirname "$0")/.."

ambil() { grep -E "^$1=" .env | tail -1 | cut -d= -f2- || true; }
DB_HOST=$(ambil DB_HOST); DB_PORT=$(ambil DB_PORT); DB_NAME=$(ambil DB_NAME); DB_USER=$(ambil DB_USER)
DB_PASSWORD=$(ambil DB_PASSWORD); DATA_DIR=$(ambil DATA_DIR)
BACKUP_DIR=$(ambil BACKUP_DIR); BACKUP_DIR=${BACKUP_DIR:-/data/backup-radiologi}
SIMPAN=$(ambil BACKUP_SIMPAN_HARI); SIMPAN=${SIMPAN:-30}
SALINAN=$(ambil BACKUP_SALINAN)
: "${DB_NAME:?DB_NAME kosong di .env}" "${DB_USER:?}" "${DB_PASSWORD:?}" "${DATA_DIR:?DATA_DIR kosong di .env}"

mkdir -p "$BACKUP_DIR"/{db,gambar,config}
chmod 700 "$BACKUP_DIR"
LOG="$BACKUP_DIR/backup.log"
log() { echo "[$(date '+%F %T')] $*" | tee -a "$LOG"; }
trap 'log "GAGAL di baris $LINENO: $BASH_COMMAND"; exit 1' ERR

# satu backup saja dalam satu waktu
exec 9>"$BACKUP_DIR/.kunci"
flock -n 9 || { log "Backup lain masih berjalan, dilewati"; exit 0; }

log "Mulai backup"
STAMP=$(date +%F_%H%M)

# 1) database: format custom (terkompresi), ditulis ke file sementara lalu diuji sebelum dipakai
DUMP="$BACKUP_DIR/db/db-$STAMP.dump"
ERRF=$(mktemp)
if ! PGPASSWORD="$DB_PASSWORD" pg_dump -h "${DB_HOST:-127.0.0.1}" -p "${DB_PORT:-5432}" -U "$DB_USER" -d "$DB_NAME" \
  -Fc -f "$DUMP.tmp" 2>"$ERRF"; then
  cat "$ERRF" >>"$LOG"; rm -f "$ERRF" "$DUMP.tmp"; log "GAGAL: pg_dump"; exit 1
fi
rm -f "$ERRF"
pg_restore --list "$DUMP.tmp" >/dev/null   # file rusak = gagal
mv "$DUMP.tmp" "$DUMP"
log "Database OK: $(basename "$DUMP") ($(du -h "$DUMP" | cut -f1))"

# 2) gambar: hanya file baru/berubah yang disalin. Tanpa --delete: gambar yang terhapus
#    di aplikasi tetap ada di backup.
rsync -a "$DATA_DIR/studies/" "$BACKUP_DIR/gambar/studies/"
log "Gambar OK: $(du -sh "$BACKUP_DIR/gambar" | cut -f1) ($(find "$BACKUP_DIR/gambar" -type f | wc -l) file)"

# 3) konfigurasi (berisi password; hanya bisa dibaca pemilik)
install -m 600 .env "$BACKUP_DIR/config/env"
install -m 644 pemeriksaan.json "$BACKUP_DIR/config/pemeriksaan.json"

# 4) hapus backup database yang lebih lama dari SIMPAN hari (gambar tidak dihapus)
find "$BACKUP_DIR/db" -name 'db-*.dump' -mtime +"$SIMPAN" -print -delete | sed 's/^/  dihapus: /' >>"$LOG"

# 5) salinan kedua (opsional)
if [ -n "$SALINAN" ]; then
  if [[ "$SALINAN" != *:* ]] && [ ! -d "$SALINAN" ]; then
    log "PERINGATAN: folder salinan $SALINAN tidak ada (harddisk belum dipasang?) — dilewati"
  else
    rsync -a --exclude .kunci "$BACKUP_DIR/" "$SALINAN/"
    log "Salinan kedua OK: $SALINAN"
  fi
fi

SISA=$(df -P "$BACKUP_DIR" | awk 'NR==2 {print int($4/1024/1024)}')
[ "$SISA" -lt 10 ] && log "PERINGATAN: ruang disk backup tinggal ${SISA} GB"
log "Selesai"
