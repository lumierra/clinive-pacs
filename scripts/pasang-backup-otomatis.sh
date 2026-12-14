#!/usr/bin/env bash
# Memasang jadwal backup harian di crontab user ini (aman dijalankan ulang).
# Jam bisa diganti: bash scripts/pasang-backup-otomatis.sh "30 1"   (menit jam, bawaan 01:30)
# Lepas jadwal:     bash scripts/pasang-backup-otomatis.sh hapus
set -euo pipefail
DIR=$(cd "$(dirname "$0")/.." && pwd)
TANDA="# bridge-radiologi-backup"
lama=$(crontab -l 2>/dev/null | grep -v "$TANDA" || true)
if [ "${1:-}" = "hapus" ]; then
  printf '%s\n' "$lama" | crontab -
  echo "Jadwal backup dilepas."; exit 0
fi
JAM=${1:-"30 1"}
baris="$JAM * * * cd $DIR && bash scripts/backup.sh >/dev/null 2>&1 $TANDA"
{ [ -n "$lama" ] && printf '%s\n' "$lama"; echo "$baris"; } | crontab -
echo "Jadwal terpasang:"; crontab -l | grep "$TANDA"
