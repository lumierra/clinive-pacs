package web

import (
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode"

	qrcode "github.com/skip2/go-qrcode"

	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/store"
)

// ---------- CD / USB pasien ----------

func (s *Server) mediaZip(w http.ResponseWriter, r *http.Request, se *session) {
	acc := r.PathValue("acc")
	m, err := s.Core.BuildMedia(r.Context(), acc)
	if s.mediaErr(w, r, err) {
		return
	}
	defer m.Cleanup()
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "UNDUH_CD_ZIP", acc, "")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="CD-`+acc+`.zip"`)
	if err := m.WriteZip(w, "CD-"+acc); err != nil {
		s.Log.Error("zip media", "error", err)
	}
}

func (s *Server) mediaISO(w http.ResponseWriter, r *http.Request, se *session) {
	acc := r.PathValue("acc")
	m, err := s.Core.BuildMedia(r.Context(), acc)
	if s.mediaErr(w, r, err) {
		return
	}
	defer m.Cleanup()
	iso := m.Dir + ".iso"
	defer os.Remove(iso)
	if err := m.WriteISO(r.Context(), iso, "RAD_"+strings.ToUpper(acc)); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "UNDUH_CD_ISO", acc, "")
	w.Header().Set("Content-Type", "application/x-iso9660-image")
	w.Header().Set("Content-Disposition", `attachment; filename="CD-`+acc+`.iso"`)
	http.ServeFile(w, r, iso)
}

func (s *Server) mediaErr(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "order tidak ada atau belum punya gambar", http.StatusNotFound)
		return true
	}
	s.fail(w, err)
	return true
}

// ---------- verifikasi keaslian laporan ----------

// qrDataURL membuat gambar QR (PNG) sebagai data URL untuk ditempel di halaman cetak.
func qrDataURL(text string) template.URL {
	png, err := qrcode.Encode(text, qrcode.Medium, 180)
	if err != nil {
		return ""
	}
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(png))
}

// samarkan menyembunyikan sebagian nama untuk halaman publik: "Budi Santoso" → "B*** S******".
func samarkan(s string) string {
	parts := strings.Fields(s)
	for i, p := range parts {
		rs := []rune(p)
		for j := 1; j < len(rs); j++ {
			if unicode.IsLetter(rs[j]) || unicode.IsDigit(rs[j]) {
				rs[j] = '*'
			}
		}
		parts[i] = string(rs)
	}
	return strings.Join(parts, " ")
}

func samarkanRM(rm string) string {
	if len(rm) <= 3 {
		return strings.Repeat("*", len(rm))
	}
	return strings.Repeat("*", len(rm)-3) + rm[len(rm)-3:]
}

// verifikasiPage: halaman publik dari QR di laporan cetak. Tidak butuh login,
// jadi data pasien disamarkan; isi kesan ditampilkan agar bisa dicocokkan dengan kertas.
func (s *Server) verifikasiPage(w http.ResponseWriter, r *http.Request) {
	kode := strings.ToUpper(strings.TrimSpace(r.PathValue("kode")))
	data := map[string]any{"Cfg": s.Core.Cfg, "Kode": kode}
	v, err := s.Core.Store.CariVerifikasi(r.Context(), kode)
	switch {
	case errors.Is(err, store.ErrNotFound):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
	case err != nil:
		s.fail(w, err)
		return
	default:
		data["V"] = v
		data["Nama"], data["RM"] = samarkan(v.O.Nama), samarkanRM(v.O.NoRM)
		data["Utuh"] = core.HashLaporan(v.O, v.E) == v.Hash
		// addendum yang lebih baru membuat versi ini bukan versi terakhir
		semua, err := s.Core.Store.EkspertiseOrder(r.Context(), v.O.ID)
		if err == nil {
			last := 0
			for _, e := range semua {
				if e.Status == "FINAL" && e.Versi > last {
					last = e.Versi
				}
			}
			data["AdaVersiBaru"] = last > v.E.Versi
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	s.render(w, "verifikasi", "", data)
}

// ---------- antrean SATUSEHAT ----------

func (s *Server) forwardUlang(w http.ResponseWriter, r *http.Request, se *session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.Core.Store.ForwardUlang(r.Context(), id); err != nil {
		toast(w, "warn", "Data tidak ditemukan")
	} else {
		_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "SATUSEHAT_ULANG", strconv.FormatInt(id, 10), "")
		toast(w, "ok", "Dijadwalkan kirim ulang ke DICOM Router")
	}
	w.Header().Set("HX-Redirect", "/log")
}
