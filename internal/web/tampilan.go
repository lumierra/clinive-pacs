package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"bridge-radiologi/internal/store"
)

// Pengaturan Tampilan mengikuti konsep Clinive RME: tema warna, posisi menu, ukuran huruf, lebar konten.
// Disimpan per user (users.tampilan) sehingga ikut di semua perangkat.

type Tampilan struct {
	Lebar string `json:"lebar"` // normal | penuh
	Menu  string `json:"menu"`  // atas | samping
	Huruf string `json:"huruf"` // kecil | sedang | besar
	Tema  string `json:"tema"`
}

var tampilanBawaan = Tampilan{Lebar: "normal", Menu: "atas", Huruf: "kecil", Tema: "clinive"}

var pilihanTampilan = map[string][]string{
	"lebar": {"normal", "penuh"},
	"menu":  {"atas", "samping"},
	"huruf": {"kecil", "sedang", "besar"},
}

type Tema struct {
	Kunci, Nama, Primary, Secondary string
	Skala                           map[int]string // shade → "r g b"; nil = warna asli (Clinive)
}

var shades = []int{50, 100, 200, 300, 400, 500, 600, 700, 800, 900, 950}

func skala(v ...string) map[int]string {
	m := map[int]string{}
	for i, s := range v {
		m[shades[i]] = s
	}
	return m
}

// daftarTema: sama dengan PengaturanTampilan::TEMA di Clinive RME.
var daftarTema = []Tema{
	{"clinive", "Clinive", "#104837", "#EC9800", nil},
	{"laut", "Laut Dalam", "#0E4A5C", "#E8664A", skala("237 249 253", "214 242 250", "173 228 245", "119 211 238", "60 191 231", "25 163 204", "22 136 170", "19 114 142", "16 94 117", "14 74 92", "8 41 51")},
	{"plum", "Plum", "#4A2545", "#C28E0A", skala("249 241 248", "241 223 239", "227 191 222", "209 148 201", "189 101 177", "161 69 148", "135 59 124", "113 51 105", "93 44 86", "74 37 69", "41 20 38")},
	{"malam", "Malam", "#1E293B", "#0891B2", skala("241 244 249", "223 230 241", "191 205 227", "149 171 208", "102 135 188", "70 104 160", "58 85 130", "48 69 104", "39 55 81", "30 41 59", "16 23 32")},
	{"terakota", "Terakota", "#7A3324", "#C98A2E", skala("251 240 238", "247 222 217", "239 190 179", "228 146 129", "217 99 74", "190 66 40", "170 62 39", "153 58 38", "137 54 37", "122 51 36", "67 28 20")},
	{"lumut", "Lumut", "#3F4A1C", "#E07A1F", skala("248 250 239", "239 244 220", "222 234 184", "200 220 137", "176 205 86", "147 177 53", "122 146 46", "101 120 39", "81 97 34", "63 74 28", "35 41 15")},
	{"sakura", "Sakura", "#7A2348", "#E9824A", skala("252 238 244", "247 217 230", "240 179 205", "229 128 171", "218 72 134", "191 38 103", "170 37 94", "153 36 86", "137 36 79", "122 35 72", "67 19 40")},
	{"kobalt", "Kobalt", "#1E3A8A", "#E08A00", skala("237 241 253", "214 224 250", "174 192 245", "119 150 238", "61 105 230", "26 72 203", "27 68 184", "28 64 167", "29 61 152", "30 58 138", "16 32 76")},
	{"teh", "Teh", "#5B3A29", "#6E9A4A", skala("249 243 240", "242 229 222", "230 202 188", "213 167 144", "195 129 96", "167 98 63", "144 86 56", "125 76 51", "108 67 46", "91 58 41", "50 32 23")},
	{"lavender", "Lavender", "#312E81", "#A855F7", skala("239 239 251", "220 219 245", "185 183 235", "138 135 222", "87 83 208", "54 49 180", "52 48 165", "51 47 152", "50 47 140", "49 46 129", "27 25 71")},
	{"arang", "Arang", "#27272A", "#EF4444", skala("244 244 245", "231 231 233", "207 207 211", "176 176 181", "141 141 149", "110 110 119", "89 89 96", "71 71 77", "55 55 59", "39 39 42", "21 21 23")},
	{"tosca", "Tosca", "#0F5E5A", "#D99A00", skala("237 253 252", "214 250 248", "173 245 241", "119 238 232", "60 231 222", "25 204 195", "22 171 164", "20 144 137", "17 118 113", "15 94 90", "8 52 50")},
}

func temaAda(k string) bool {
	return slices.ContainsFunc(daftarTema, func(t Tema) bool { return t.Kunci == k })
}

// normalisasiTampilan membuang nilai yang tidak dikenal; yang salah memakai bawaan.
func normalisasiTampilan(raw []byte) Tampilan {
	t := tampilanBawaan
	var in Tampilan
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return t
	}
	if slices.Contains(pilihanTampilan["lebar"], in.Lebar) {
		t.Lebar = in.Lebar
	}
	if slices.Contains(pilihanTampilan["menu"], in.Menu) {
		t.Menu = in.Menu
	}
	if slices.Contains(pilihanTampilan["huruf"], in.Huruf) {
		t.Huruf = in.Huruf
	}
	if temaAda(in.Tema) {
		t.Tema = in.Tema
	}
	return t
}

func hexRGB(h string) string {
	var r, g, b int
	fmt.Sscanf(strings.TrimPrefix(h, "#"), "%02x%02x%02x", &r, &g, &b)
	return fmt.Sprintf("%d %d %d", r, g, b)
}

// temaCSS: html[data-tema="..."] { --tema-*: r g b } untuk setiap tema selain bawaan.
var temaCSS = func() template.CSS {
	var b strings.Builder
	for _, t := range daftarTema {
		if t.Skala == nil {
			continue
		}
		fmt.Fprintf(&b, `html[data-tema="%s"]{`, t.Kunci)
		for _, sh := range shades {
			fmt.Fprintf(&b, "--tema-%d:%s;", sh, t.Skala[sh])
		}
		fmt.Fprintf(&b, "--tema-primary:%s;--tema-primary-light:%s;--tema-secondary:%s}\n",
			hexRGB(t.Primary), t.Skala[800], hexRGB(t.Secondary))
	}
	return template.CSS(b.String())
}()

// simpanTampilan: POST /tampilan (JSON), dipanggil modal Pengaturan Tampilan.
func (s *Server) simpanTampilan(w http.ResponseWriter, r *http.Request, se *session) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2048))
	if err != nil {
		http.Error(w, "data tidak terbaca", http.StatusBadRequest)
		return
	}
	t := normalisasiTampilan(raw)
	js, _ := json.Marshal(t)
	if err := s.Core.Store.SetTampilan(r.Context(), se.User, js); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// gantiPassword: POST /akun/password dari menu profil.
func (s *Server) gantiPassword(w http.ResponseWriter, r *http.Request, se *session) {
	lama, baru, ulang := r.PostFormValue("lama"), r.PostFormValue("baru"), r.PostFormValue("ulang")
	pesan := ""
	switch {
	case bcrypt.CompareHashAndPassword([]byte(se.U.PasswordHash), []byte(lama)) != nil:
		pesan = "Password lama salah"
	case utf8.RuneCountInString(baru) < 10:
		pesan = "Password baru minimal 10 karakter"
	case len(baru) > 72:
		pesan = "Password baru terlalu panjang"
	case baru != ulang:
		pesan = "Ulangi password baru belum sama"
	case baru == lama:
		pesan = "Password baru harus berbeda"
	}
	if pesan != "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": pesan})
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(baru), bcrypt.DefaultCost)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Core.Store.SetPassword(r.Context(), se.User, string(hash)); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "GANTI_PASSWORD", se.User, "")
	// sesi perangkat lain otomatis keluar; sesi ini diperbarui supaya tetap login
	se.U.PasswordHash = string(hash)
	s.setSession(w, r, se.U)
	writeJSON(w, http.StatusOK, map[string]string{"ok": "Password berhasil diganti"})
}
