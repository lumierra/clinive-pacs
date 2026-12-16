package web

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bridge-radiologi/internal/store"
)

// Halaman Perangkat: alat radiologi yang terhubung ke bridge. Semua peran
// boleh melihat; ubah data hanya ADMIN; tes C-ECHO ADMIN & RADIOGRAFER.

var aePerangkat = regexp.MustCompile(`^[\x21-\x7E][\x20-\x7E]{0,15}$`)

// peran: seperti ui(), tetapi hanya untuk peran yang disebut.
func (s *Server) peran(h func(http.ResponseWriter, *http.Request, *session), boleh ...string) http.Handler {
	return s.ui(func(w http.ResponseWriter, r *http.Request, se *session) {
		if !slices.Contains(boleh, se.U.Role) {
			http.Error(w, "akses ditolak untuk peran ini", http.StatusForbidden)
			return
		}
		h(w, r, se)
	})
}

type kontakView struct {
	store.KontakAlat
	Teks  string
	Warna string // hijau, abu, merah, biru
	Ikon  string
	Saran string
}

func (s *Server) jelaskanKontak(k store.KontakAlat, alias []string) kontakView {
	v := kontakView{KontakAlat: k, Warna: "hijau"}
	switch k.Layanan {
	case "GAMBAR":
		v.Ikon = "fa-image"
	case "WORKLIST":
		v.Ikon = "fa-list-ul"
	default:
		v.Ikon = "fa-signal"
	}
	switch {
	case !k.Diterima:
		v.Warna, v.Teks = "merah", "Ditolak bridge"
		if k.Layanan == "WORKLIST" && k.Called != "" && k.Called != s.Core.Cfg.AETitle && !slices.Contains(alias, k.Called) {
			v.Teks = "Ditolak: AE tujuan “" + k.Called + "” tidak dikenal"
			v.Saran = "Alat meminta worklist ke AE " + k.Called + ". Ubah AE tujuan di alat menjadi " + s.Core.Cfg.AETitle +
				", atau tambahkan " + k.Called + " sebagai AE cadangan (Pengaturan › Identitas DICOM)."
		}
	case k.Echo:
		v.Warna, v.Teks = "biru", "Tes koneksi (C-ECHO) berhasil"
	case k.Layanan == "GAMBAR" && k.Jumlah > 0:
		v.Teks = fmt.Sprintf("Kirim %d gambar", k.Jumlah)
	case k.Layanan == "GAMBAR":
		v.Warna, v.Teks = "abu", "Tersambung, tanpa gambar"
	case k.Layanan == "WORKLIST" && k.Aksi == "query":
		v.Teks = fmt.Sprintf("Ambil worklist: %d order", k.Jumlah)
		if k.Jumlah == 0 {
			v.Warna = "abu"
			v.Teks = "Ambil worklist: 0 order cocok"
		}
	case k.Layanan == "WORKLIST":
		v.Warna, v.Teks = "abu", "Tersambung, tanpa permintaan"
	case k.Aksi == "create":
		v.Teks = "Lapor mulai pemeriksaan (MPPS)"
	case k.Aksi == "set":
		v.Teks = "Lapor selesai/batal (MPPS)"
	default:
		v.Warna, v.Teks = "abu", "Tersambung"
	}
	return v
}

func (s *Server) perangkatPage(w http.ResponseWriter, r *http.Request, se *session) {
	ctx := r.Context()
	loc := s.Core.Cfg.Location
	n := time.Now().In(loc)
	awal := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	list, err := s.Core.Store.ListPerangkat(ctx, awal)
	if err != nil {
		s.fail(w, err)
		return
	}
	kontak, err := s.Core.Store.ListKontak(ctx, "", 200)
	if err != nil {
		s.fail(w, err)
		return
	}
	alias, err := s.Core.AEAlias(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	jml := map[string]int{"total": len(list)}
	for _, p := range list {
		if p.TerakhirTerlihat != nil && time.Since(*p.TerakhirTerlihat) < 24*time.Hour {
			jml["aktif"]++
		}
		jml["gambar"] += p.GambarHariIni
		jml["ditolak"] += p.Ditolak24
		if p.Otomatis {
			jml["baru"]++
		}
	}
	var kv []kontakView
	var masalah []kontakView
	sudah := map[string]bool{}
	for _, k := range kontak {
		v := s.jelaskanKontak(k, alias)
		kv = append(kv, v)
		// satu peringatan per (alat, AE tujuan), hanya 24 jam terakhir
		kunci := k.Calling + "|" + k.Called + "|" + k.Layanan
		if !k.Diterima && time.Since(k.At) < 24*time.Hour && !sudah[kunci] {
			sudah[kunci] = true
			masalah = append(masalah, v)
		}
	}
	data := s.pageData(r, se, "perangkat")
	data["List"] = list
	data["Kontak"] = kv
	data["Masalah"] = masalah
	data["Jml"] = jml
	data["Modalitas"] = daftarModalitasDICOM
	data["Admin"] = se.U.Role == "ADMIN"
	data["BolehEcho"] = se.U.Role == "ADMIN" || se.U.Role == "RADIOGRAFER"
	data["AE"] = s.Core.Cfg.AETitle
	s.render(w, "perangkat", "", data)
}

func (s *Server) bacaFormPerangkat(r *http.Request, p *store.Perangkat) string {
	bersih := func(k string, maks int) (string, bool) {
		v := strings.Join(strings.Fields(r.PostFormValue(k)), " ")
		return v, utf8.RuneCountInString(v) <= maks
	}
	var ok bool
	if p.Nama, ok = bersih("nama", 80); !ok {
		return "Nama maksimal 80 karakter"
	}
	if p.Lokasi, ok = bersih("lokasi", 80); !ok {
		return "Lokasi maksimal 80 karakter"
	}
	if p.Catatan, ok = bersih("catatan", 300); !ok {
		return "Catatan maksimal 300 karakter"
	}
	p.Modalitas = strings.ToUpper(strings.TrimSpace(r.PostFormValue("modalitas")))
	if p.Modalitas != "" && !slices.ContainsFunc(daftarModalitasDICOM, func(m pilihanModalitas) bool { return m.Kode == p.Modalitas }) {
		return "Modalitas tidak dikenal"
	}
	p.Alamat = strings.TrimSpace(r.PostFormValue("alamat"))
	if p.Alamat != "" && !hostPola.MatchString(p.Alamat) {
		return "Alamat berisi IP atau nama host, mis. 192.168.1.20"
	}
	p.PortEcho = 0
	if v := strings.TrimSpace(r.PostFormValue("port_echo")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			return "Port 1–65535 (kosongkan bila belum tahu)"
		}
		p.PortEcho = n
	}
	return ""
}

func (s *Server) perangkatTambah(w http.ResponseWriter, r *http.Request, se *session) {
	p := &store.Perangkat{AE: strings.TrimSpace(r.PostFormValue("ae")), DiubahOleh: se.User}
	if !aePerangkat.MatchString(p.AE) {
		galat(w, "AE Title alat 1–16 karakter, tulis persis seperti di pengaturan alat")
		return
	}
	if pesan := s.bacaFormPerangkat(r, p); pesan != "" {
		galat(w, pesan)
		return
	}
	if err := s.Core.Store.InsertPerangkat(r.Context(), p); err != nil {
		if errors.Is(err, store.ErrDuplikat) {
			galat(w, "AE Title "+p.AE+" sudah terdaftar")
			return
		}
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "PERANGKAT_TAMBAH", p.AE, p.Nama)
	sukses(w, "Perangkat "+p.AE+" ditambahkan")
}

func (s *Server) targetPerangkat(w http.ResponseWriter, r *http.Request) *store.Perangkat {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	p, err := s.Core.Store.GetPerangkat(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Perangkat tidak ditemukan, muat ulang halaman"})
		} else {
			s.fail(w, err)
		}
		return nil
	}
	return p
}

func (s *Server) perangkatUbah(w http.ResponseWriter, r *http.Request, se *session) {
	p := s.targetPerangkat(w, r)
	if p == nil {
		return
	}
	if pesan := s.bacaFormPerangkat(r, p); pesan != "" {
		galat(w, pesan)
		return
	}
	p.DiubahOleh = se.User
	if err := s.Core.Store.UpdatePerangkat(r.Context(), p); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "PERANGKAT_UBAH", p.AE, p.Nama)
	sukses(w, "Perangkat "+p.AE+" disimpan")
}

func (s *Server) perangkatHapus(w http.ResponseWriter, r *http.Request, se *session) {
	p := s.targetPerangkat(w, r)
	if p == nil {
		return
	}
	if err := s.Core.Store.DeletePerangkat(r.Context(), p.ID); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "PERANGKAT_HAPUS", p.AE, p.Nama)
	sukses(w, "Perangkat "+p.AE+" dihapus dari daftar")
}
