package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"bridge-radiologi/internal/config"
	"bridge-radiologi/internal/store"
)

type pilihanModalitas struct{ Kode, Nama string }

// Kode modalitas DICOM yang umum di RS. Alat mencari worklist berdasarkan kode ini.
var daftarModalitasDICOM = []pilihanModalitas{
	{"DX", "Rontgen digital (DR)"},
	{"CR", "Rontgen CR"},
	{"CT", "CT Scan"},
	{"MR", "MRI"},
	{"US", "USG"},
	{"MG", "Mammografi"},
	{"XA", "Angiografi / Cath lab"},
	{"RF", "Fluoroskopi"},
	{"NM", "Kedokteran nuklir"},
	{"OT", "Lainnya"},
}

var (
	kodePeriksaPola = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_.-]{0,31}$`)
	aePola          = regexp.MustCompile(`^[A-Za-z0-9_. -]{0,16}$`)
)

func modalitasDikenal(m string) bool {
	for _, x := range daftarModalitasDICOM {
		if x.Kode == m {
			return true
		}
	}
	return false
}

func bacaFormPemeriksaan(r *http.Request, kode string) (config.Pemeriksaan, string) {
	p := config.Pemeriksaan{
		Kode:           strings.ToUpper(strings.TrimSpace(kode)),
		Nama:           strings.Join(strings.Fields(r.PostFormValue("nama")), " "),
		Modalitas:      strings.ToUpper(strings.TrimSpace(r.PostFormValue("modalitas"))),
		StationAE:      strings.TrimSpace(r.PostFormValue("station_ae")),
		TemplateTemuan: strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("template_temuan"), "\r\n", "\n")),
		TemplateKesan:  strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("template_kesan"), "\r\n", "\n")),
	}
	switch {
	case !kodePeriksaPola.MatchString(p.Kode):
		return p, "Kode wajib diisi: huruf besar/angka/garis bawah, maks. 32 karakter (mis. THORAX_PA)"
	case p.Nama == "":
		return p, "Nama pemeriksaan wajib diisi"
	case utf8.RuneCountInString(p.Nama) > 64:
		return p, "Nama terlalu panjang (maks. 64 karakter, batas layar alat)"
	case !modalitasDikenal(p.Modalitas):
		return p, "Pilih modalitas"
	case !aePola.MatchString(p.StationAE):
		return p, "AE Title alat maks. 16 karakter: huruf, angka, titik, strip, garis bawah"
	case utf8.RuneCountInString(p.TemplateTemuan) > 4000 || utf8.RuneCountInString(p.TemplateKesan) > 2000:
		return p, "Template terlalu panjang (temuan maks. 4000, kesan maks. 2000 karakter)"
	}
	return p, ""
}

func (s *Server) pengaturanKatalog(w http.ResponseWriter, r *http.Request, se *session) {
	pakai, err := s.Core.Store.PemakaianPemeriksaan(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	list := s.Core.Katalog()
	type baris struct {
		P     config.Pemeriksaan
		Pakai store.Pemakaian
	}
	rows := make([]baris, 0, len(list))
	jml := map[string]int{"aktif": 0, "nonaktif": 0, "template": 0, "ae": 0}
	modal := map[string]bool{}
	for _, p := range list {
		rows = append(rows, baris{P: p, Pakai: pakai[p.Kode]})
		if p.Nonaktif {
			jml["nonaktif"]++
			continue
		}
		jml["aktif"]++
		modal[p.Modalitas] = true
		if p.TemplateKesan != "" || p.TemplateTemuan != "" {
			jml["template"]++
		}
		if p.StationAE != "" {
			jml["ae"]++
		}
	}
	jml["modalitas"] = len(modal)
	data := s.pengaturanData(r, se, "katalog")
	data["Rows"] = rows
	data["Jml"] = jml
	data["Modalitas"] = daftarModalitasDICOM
	s.render(w, "pengaturan_katalog", "", data)
}

func (s *Server) katalogTambah(w http.ResponseWriter, r *http.Request, se *session) {
	p, pesan := bacaFormPemeriksaan(r, r.PostFormValue("kode"))
	if pesan != "" {
		galat(w, pesan)
		return
	}
	err := s.Core.Store.InsertPemeriksaan(r.Context(), p, se.User)
	if errors.Is(err, store.ErrDuplikat) {
		galat(w, "Kode "+p.Kode+" sudah ada di katalog")
		return
	}
	if !s.katalogSelesai(w, r, err) {
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "KATALOG_TAMBAH", "", p.Kode+" · "+p.Nama+" · "+p.Modalitas)
	sukses(w, p.Nama+" ditambahkan ke katalog")
}

func (s *Server) katalogUbah(w http.ResponseWriter, r *http.Request, se *session) {
	p, pesan := bacaFormPemeriksaan(r, r.PathValue("kode"))
	if pesan != "" {
		galat(w, pesan)
		return
	}
	lama, ada := s.Core.CariPemeriksaan(p.Kode)
	if !ada {
		galat(w, "Kode tidak ditemukan, muat ulang halaman")
		return
	}
	err := s.Core.Store.UpdatePemeriksaan(r.Context(), p, se.User)
	if !s.katalogSelesai(w, r, err) {
		return
	}
	var ubah []string
	if lama.Nama != p.Nama {
		ubah = append(ubah, "nama: "+lama.Nama+" → "+p.Nama)
	}
	if lama.Modalitas != p.Modalitas {
		ubah = append(ubah, "modalitas: "+lama.Modalitas+" → "+p.Modalitas)
	}
	if lama.StationAE != p.StationAE {
		ubah = append(ubah, "AE alat: "+kosongStrip(lama.StationAE)+" → "+kosongStrip(p.StationAE))
	}
	if lama.TemplateTemuan != p.TemplateTemuan || lama.TemplateKesan != p.TemplateKesan {
		ubah = append(ubah, "template")
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "KATALOG_UBAH", "", p.Kode+" · "+strings.Join(ubah, "; "))
	sukses(w, p.Nama+" disimpan. Berlaku untuk order baru.")
}

func kosongStrip(s string) string {
	if s == "" {
		return "(kosong)"
	}
	return s
}

func (s *Server) katalogStatus(w http.ResponseWriter, r *http.Request, se *session) {
	kode := r.PathValue("kode")
	p, ada := s.Core.CariPemeriksaan(kode)
	if !ada {
		galat(w, "Kode tidak ditemukan, muat ulang halaman")
		return
	}
	nonaktif := r.PostFormValue("aktif") != "1"
	if nonaktif && len(s.Core.KatalogAktif()) == 1 && !p.Nonaktif {
		galat(w, "Minimal satu pemeriksaan harus aktif, supaya SIMRS tetap bisa mengirim order")
		return
	}
	err := s.Core.Store.SetNonaktifPemeriksaan(r.Context(), kode, nonaktif, se.User)
	if !s.katalogSelesai(w, r, err) {
		return
	}
	aksi, pesan := "KATALOG_AKTIF", p.Nama+" aktif lagi dan bisa dipesan"
	if nonaktif {
		aksi, pesan = "KATALOG_NONAKTIF", p.Nama+" dinonaktifkan; order baru dengan kode ini ditolak"
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, aksi, "", kode)
	sukses(w, pesan)
}

func (s *Server) katalogHapus(w http.ResponseWriter, r *http.Request, se *session) {
	kode := r.PathValue("kode")
	p, ada := s.Core.CariPemeriksaan(kode)
	if !ada {
		galat(w, "Kode tidak ditemukan, muat ulang halaman")
		return
	}
	n, err := s.Core.Store.JumlahOrderPemeriksaan(r.Context(), kode)
	if err != nil {
		s.fail(w, err)
		return
	}
	if n > 0 {
		galat(w, "Sudah dipakai di order, jadi tidak bisa dihapus. Nonaktifkan saja supaya riwayat tetap utuh.")
		return
	}
	if !p.Nonaktif && len(s.Core.KatalogAktif()) == 1 {
		galat(w, "Ini satu-satunya pemeriksaan aktif, jadi tidak bisa dihapus")
		return
	}
	err = s.Core.Store.DeletePemeriksaan(r.Context(), kode)
	if !s.katalogSelesai(w, r, err) {
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "KATALOG_HAPUS", "", kode+" · "+p.Nama)
	sukses(w, p.Nama+" dihapus dari katalog")
}

// katalogSelesai menangani galat simpan lalu memuat ulang katalog di memori.
func (s *Server) katalogSelesai(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, store.ErrNotFound) {
		galat(w, "Kode tidak ditemukan, muat ulang halaman")
		return false
	}
	if err == nil {
		err = s.Core.MuatKatalog(r.Context())
	}
	if err != nil {
		s.fail(w, err)
		return false
	}
	return true
}

// katalogEkspor mengunduh katalog dalam format pemeriksaan.json (untuk cadangan/pindah server).
func (s *Server) katalogEkspor(w http.ResponseWriter, r *http.Request, se *session) {
	b, _ := json.MarshalIndent(s.Core.Katalog(), "", "  ")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="pemeriksaan-`+time.Now().In(s.Core.Cfg.Location).Format("20060102")+`.json"`)
	_, _ = w.Write(append(b, '\n'))
}
