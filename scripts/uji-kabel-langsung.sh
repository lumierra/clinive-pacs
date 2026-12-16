#!/usr/bin/env bash
# Uji kirim gambar dari alat yang DICOLOK LANGSUNG ke laptop (tanpa switch),
# dengan laptop memakai IP penerima lama yang sudah tersimpan di alat.
# Gambar yang dikirim alat ke port DICOM lama (biasanya 104) dialihkan ke bridge.
#
# Pakai:
#   bash scripts/uji-kabel-langsung.sh mulai    # SETELAH kabel alat dicolok ke laptop
#   bash scripts/uji-kabel-langsung.sh status
#   bash scripts/uji-kabel-langsung.sh selesai  # kembalikan seperti semula
#
# Profil NetworkManager (dibuat sekali, tidak aktif otomatis):
#   nmcli con add type ethernet ifname <IF> con-name alat-rontgen-uji autoconnect no \
#     ipv4.method manual ipv4.addresses <IP-penerima-lama>/24 ipv4.never-default yes \
#     ipv4.dad-timeout 3000 ipv6.method disabled
#
# PERINGATAN: jangan aktifkan saat port LAN masih tersambung ke jaringan RS —
# IP-nya sama dengan server PACS lama dan akan bentrok.
set -euo pipefail

IF="${UJI_IF:-enp8s0}"
PROFIL="${UJI_PROFIL:-alat-rontgen-uji}"
PROFIL_KANTOR="${UJI_PROFIL_KANTOR:-Wired connection 1}"
PORT_ALAT="${UJI_PORT_ALAT:-104}"
PORT_BRIDGE="${UJI_PORT_BRIDGE:-11112}"
ATURAN=(PREROUTING -i "$IF" -p tcp --dport "$PORT_ALAT" -j REDIRECT --to-ports "$PORT_BRIDGE")

ada_aturan() { sudo iptables -t nat -C "${ATURAN[@]}" 2>/dev/null; }

case "${1:-}" in
mulai)
	# Pengaman: tolak bila port LAN masih dapat IP/gateway dari jaringan RS.
	if ip -4 -o addr show dev "$IF" | grep -q 'inet ' && ! nmcli -t -f NAME con show --active | grep -qx "$PROFIL"; then
		echo "BATAL: $IF masih punya IP dari jaringan lain:"
		ip -4 -br addr show dev "$IF"
		echo "Pastikan kabel alat dicolok LANGSUNG ke laptop (bukan ke switch RS), tunggu ~1 menit, lalu ulangi."
		exit 1
	fi
	echo "Mengaktifkan profil $PROFIL (cek IP ganda 3 detik)…"
	nmcli con up "$PROFIL"
	# Pengaman kedua: NetworkManager hanya membuang IP yang bentrok dan tetap
	# memasang sisanya. Bila ada SATU saja IP profil yang tidak terpasang, berarti
	# ada perangkat lain yang memakainya → kabel tersambung ke jaringan, bukan
	# langsung ke alat. Matikan seluruh profil.
	sleep 4
	for a in $(nmcli -g ipv4.addresses con show "$PROFIL" | tr ',' ' '); do
		ip=${a%%/*}
		if ! ip -4 -o addr show dev "$IF" | grep -q " $ip/"; then
			nmcli con down "$PROFIL" >/dev/null 2>&1 || true
			echo "BATAL: IP $ip sudah dipakai perangkat lain di kabel ini — profil dimatikan."
			echo "Kabel ini tersambung ke jaringan/switch, BUKAN langsung ke alat. Telusuri kabel dari port LAN alat."
			exit 1
		fi
	done
	ada_aturan || sudo iptables -t nat -I "${ATURAN[@]}"
	echo "Siap. Alat → port $PORT_ALAT di laptop → bridge port $PORT_BRIDGE."
	ip -4 -br addr show dev "$IF"
	;;
status)
	nmcli -t -f NAME,DEVICE con show --active | grep "$IF" || echo "$IF tidak aktif"
	ip -4 -br addr show dev "$IF"
	ada_aturan && echo "Pengalihan port $PORT_ALAT → $PORT_BRIDGE: AKTIF" || echo "Pengalihan port: tidak aktif"
	;;
selesai)
	while ada_aturan; do sudo iptables -t nat -D "${ATURAN[@]}"; done
	nmcli con down "$PROFIL" 2>/dev/null || true
	echo "Pengalihan port dihapus, profil $PROFIL dimatikan."
	echo "Kembalikan kabel alat ke switch, colok laptop ke jaringan RS, lalu: nmcli con up \"$PROFIL_KANTOR\""
	;;
*)
	echo "Pakai: $0 mulai|status|selesai"; exit 2 ;;
esac
