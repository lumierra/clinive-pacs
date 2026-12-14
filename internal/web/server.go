// Package web berisi API untuk SIMRS dan dashboard (Go html/template + htmx + Alpine + Tailwind).
package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/dcmtk"
	"bridge-radiologi/internal/store"
)

//go:embed templates/*.html
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

type Server struct {
	Core  *core.Core
	Sup   *dcmtk.Supervisor
	Log   *slog.Logger
	pages map[string]*template.Template

	loginMu   sync.Mutex
	loginFail map[string][]time.Time
}

func New(c *core.Core, sup *dcmtk.Supervisor, log *slog.Logger) (*Server, error) {
	s := &Server{Core: c, Sup: sup, Log: log, loginFail: map[string][]time.Time{}}
	if err := s.loadTemplates(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Server) loadTemplates() error {
	loc := s.Core.Cfg.Location
	funcs := template.FuncMap{
		"tgl":     func(t time.Time) string { return t.In(loc).Format("02/01/2006 15:04") },
		"jam":     func(t time.Time) string { return t.In(loc).Format("15:04") },
		"dec":     func(n int) int { return n - 1 },
		"jsonstr": func(s string) string { b, _ := json.Marshal(s); return string(b) },
		"nl": func(s string) template.HTML {
			return template.HTML(strings.ReplaceAll(template.HTMLEscapeString(s), "\n", "<br>"))
		},
		"tglp": func(t *time.Time) string {
			if t == nil {
				return "—"
			}
			return t.In(loc).Format("02/01/2006 15:04")
		},
		"lahir": func(t *time.Time) string {
			if t == nil {
				return "—"
			}
			return t.Format("02/01/2006")
		},
		"jk": func(s string) string {
			switch s {
			case "M":
				return "Laki-laki"
			case "F":
				return "Perempuan"
			case "O":
				return "Lainnya"
			}
			return "—"
		},
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"worklistKet": func(o *store.Order) string {
			switch {
			case o.Status == "DIBATALKAN":
				return "dihapus (batal)"
			case o.StationAE == "":
				return "semua alat " + o.Modalitas
			}
			return o.StationAE
		},
		"mppsKet": func(m any, status string) string {
			if mp, ok := m.(*store.MPPS); ok && mp != nil {
				if mp.Status == "DISCONTINUED" {
					return "dibatalkan alat " + mp.UpdatedAt.In(loc).Format("02/01/2006 15:04")
				}
				return "mulai " + mp.CreatedAt.In(loc).Format("02/01/2006 15:04")
			}
			if status == "SELESAI" {
				return "selesai"
			}
			return "alat belum lapor (MPPS)"
		},
		"antre": func(n int) string {
			if n == 0 {
				return ""
			}
			return fmt.Sprintf("· %d antre", n)
		},
		"rolenama": func(r string) string {
			switch r {
			case "ADMIN":
				return "Admin"
			case "DOKTER":
				return "Dokter Radiologi"
			case "RADIOGRAFER":
				return "Radiografer"
			}
			return r
		},
		"lama":   lamaMenit,
		"qs":     qsLaporan,
		"tambah": func(a, b int) int { return a + b },
		"pctf":   pct,
		"rasio":  pct,
		"tinggi": func(b batang) float64 { return b.TinggiSelesai + b.TinggiProses + b.TinggiBatal },
		"deref64": func(p *float64) float64 {
			if p == nil {
				return 0
			}
			return *p
		},
		"menitSejak": func(t time.Time) float64 { return time.Since(t).Minutes() },
		"sejak": func(t time.Time) string {
			m := time.Since(t).Minutes()
			return lamaMenit(&m)
		},
		"persen":  persenDari,
		"stlabel": labelStatus,
		"modnama": namaModalitas,
		"sel": func(v any) string {
			switch x := v.(type) {
			case nil:
				return ""
			case float64:
				return strings.Replace(fmt.Sprintf("%.1f", x), ".", ",", 1)
			}
			return fmt.Sprint(v)
		},
		"inisial": func(s string) string {
			for _, r := range strings.TrimSpace(s) {
				return strings.ToUpper(string(r))
			}
			return "?"
		},
		"deref": func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		},
	}
	all, err := fs.Glob(templatesFS, "templates/*.html")
	if err != nil {
		return err
	}
	var partials []string
	for _, f := range all {
		if strings.HasPrefix(f, "templates/_") {
			partials = append(partials, f)
		}
	}
	s.pages = map[string]*template.Template{}
	for _, f := range all {
		if strings.HasPrefix(f, "templates/_") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(f, "templates/"), ".html")
		files := append([]string{f}, partials...)
		t, err := template.New(name).Funcs(funcs).ParseFS(templatesFS, files...)
		if err != nil {
			return fmt.Errorf("template %s: %w", name, err)
		}
		s.pages[name] = t
	}
	return nil
}

// Handler menyusun semua route.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheStatic(http.FileServerFS(static))))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })

	// API untuk SIMRS (Bearer token)
	mux.Handle("GET /api/v1/pemeriksaan", s.api(s.apiKatalog))
	mux.Handle("POST /api/v1/orders", s.api(s.apiCreateOrder))
	mux.Handle("GET /api/v1/orders/{acc}", s.api(s.apiGetOrder))
	mux.Handle("DELETE /api/v1/orders/{acc}", s.api(s.apiCancelOrder))
	mux.Handle("GET /api/v1/orders/{acc}/preview.jpg", s.api(s.apiPreview))
	mux.Handle("GET /api/v1/orders/{acc}/archive.zip", s.api(s.apiArchive))
	mux.Handle("GET /api/v1/orders/{acc}/ekspertise", s.api(s.apiEkspertise))

	// link bertanda tangan untuk dibuka dari browser SIMRS
	mux.HandleFunc("GET /files/{acc}/preview.jpg", s.signedPreview)
	mux.HandleFunc("GET /files/{acc}/archive.zip", s.signedArchive)
	mux.HandleFunc("GET /files/{acc}/ekspertise", s.signedCetak)
	// verifikasi publik dari QR di laporan cetak
	mux.HandleFunc("GET /v/{kode}", s.verifikasiPage)

	// dashboard
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.loginSubmit)
	mux.Handle("POST /logout", s.ui(s.logout))
	mux.Handle("GET /{$}", s.ui(s.beranda))
	mux.Handle("GET /order", s.ui(s.dashboard))
	mux.Handle("GET /laporan", s.ui(s.laporanPage))
	mux.Handle("GET /laporan/unduh", s.ui(s.laporanUnduh))
	mux.Handle("GET /ui/orders", s.ui(s.ordersTable))
	mux.Handle("GET /ui/stats", s.ui(s.statsPartial))
	mux.Handle("POST /orders", s.ui(s.manualOrder))
	mux.Handle("GET /orders/{acc}", s.ui(s.orderDetail))
	mux.Handle("POST /orders/{acc}/batal", s.ui(s.cancelOrderUI))
	mux.Handle("GET /orders/{acc}/archive.zip", s.ui(s.archiveUI))
	mux.Handle("GET /img/{id}", s.ui(s.instancePreview))
	mux.Handle("GET /nyasar", s.ui(s.nyasarPage))
	mux.Handle("GET /ui/nyasar/{id}/cari", s.ui(s.nyasarCari))
	mux.Handle("POST /nyasar/{id}/cocokkan", s.ui(s.nyasarCocokkan))
	mux.Handle("GET /log", s.ui(s.logPage))
	mux.Handle("GET /baca", s.ui(s.bacaList))
	mux.Handle("GET /baca/{acc}", s.ui(s.bacaForm))
	mux.Handle("POST /baca/{acc}/simpan", s.ui(s.bacaSimpan))
	mux.Handle("POST /baca/{acc}/final", s.ui(s.bacaFinal))
	mux.Handle("POST /baca/{acc}/hapus-draft", s.ui(s.bacaHapusDraft))
	mux.Handle("GET /baca/{acc}/cetak", s.ui(s.bacaCetak))
	mux.Handle("POST /outbox/{id}/ulang", s.ui(s.outboxUlang))
	mux.Handle("POST /forward/{id}/ulang", s.ui(s.forwardUlang))
	mux.Handle("POST /tampilan", s.ui(s.simpanTampilan))
	mux.Handle("POST /akun/password", s.ui(s.gantiPassword))
	mux.Handle("GET /pengguna", s.admin(s.penggunaPage))
	mux.Handle("POST /pengguna", s.admin(s.penggunaTambah))
	mux.Handle("POST /pengguna/{u}/ubah", s.admin(s.penggunaUbah))
	mux.Handle("POST /pengguna/{u}/password", s.admin(s.penggunaPassword))
	mux.Handle("POST /pengguna/{u}/status", s.admin(s.penggunaStatus))
	mux.Handle("POST /pengguna/{u}/hapus", s.admin(s.penggunaHapus))
	mux.Handle("GET /orders/{acc}/media.zip", s.ui(s.mediaZip))
	mux.Handle("GET /orders/{acc}/media.iso", s.ui(s.mediaISO))

	return s.recoverer(securityHeaders(mux))
}

func cacheStatic(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		h.ServeHTTP(w, r)
	})
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) recoverer(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.Log.Error("panic", "path", r.URL.Path, "error", v)
				http.Error(w, "terjadi kesalahan server", http.StatusInternalServerError)
			}
		}()
		h.ServeHTTP(w, r)
	})
}

// ---------- API auth ----------

func (s *Server) api(h http.HandlerFunc) http.Handler {
	want := []byte("Bearer " + s.Core.Cfg.APIToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "token API tidak valid"})
			return
		}
		h(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// ---------- session dashboard ----------

const cookieName = "bridge_sesi"
const sessionTTL = 12 * time.Hour

type session struct {
	User string
	Exp  int64
	U    *store.User
}

func (s *Server) mac(parts ...string) string {
	m := hmac.New(sha256.New, []byte(s.Core.Cfg.Secret))
	m.Write([]byte(strings.Join(parts, "|")))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// setSession: tanda tangan cookie ikut memuat hash password, jadi ganti/reset password
// otomatis mengeluarkan sesi lama di perangkat lain.
func (s *Server) setSession(w http.ResponseWriter, r *http.Request, u *store.User) {
	exp := time.Now().Add(sessionTTL).Unix()
	val := base64.RawURLEncoding.EncodeToString([]byte(u.Username)) + "." + strconv.FormatInt(exp, 10)
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: val + "." + s.mac("sesi", val, u.PasswordHash), Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil, MaxAge: int(sessionTTL.Seconds()),
	})
}

// getSession memeriksa cookie dan memuat user. Akun yang dihapus, dinonaktifkan,
// atau sudah ganti password dianggap belum login.
func (s *Server) getSession(r *http.Request) (*session, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 {
		return nil, false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return nil, false
	}
	name, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false
	}
	u, err := s.Core.Store.UserByUsername(r.Context(), string(name))
	if err != nil || !u.Aktif {
		return nil, false
	}
	val := parts[0] + "." + parts[1]
	if !hmac.Equal([]byte(parts[2]), []byte(s.mac("sesi", val, u.PasswordHash))) {
		return nil, false
	}
	return &session{User: u.Username, Exp: exp, U: u}, true
}

func (s *Server) csrfToken(se *session) string {
	return s.mac("csrf", se.User, strconv.FormatInt(se.Exp, 10))
}

// ui melindungi halaman dashboard: wajib login, dan POST wajib token CSRF.
func (s *Server) ui(h func(http.ResponseWriter, *http.Request, *session)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		se, ok := s.getSession(r)
		if !ok {
			if strings.HasPrefix(r.URL.Path, "/dicomweb/") {
				http.Error(w, "sesi habis, silakan login ulang", http.StatusUnauthorized)
				return
			}
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost {
			tok := r.Header.Get("X-CSRF-Token")
			if tok == "" {
				tok = r.PostFormValue("csrf")
			}
			if !hmac.Equal([]byte(tok), []byte(s.csrfToken(se))) {
				http.Error(w, "token formulir tidak valid, muat ulang halaman", http.StatusForbidden)
				return
			}
		}
		h(w, r, se)
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// tooManyFailures membatasi 5 kali salah password per 10 menit per IP.
func (s *Server) tooManyFailures(ip string) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	cut := time.Now().Add(-10 * time.Minute)
	keep := s.loginFail[ip][:0]
	for _, t := range s.loginFail[ip] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	s.loginFail[ip] = keep
	return len(keep) >= 5
}

func (s *Server) recordFailure(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	s.loginFail[ip] = append(s.loginFail[ip], time.Now())
}

// render menampilkan halaman penuh, atau hanya blok tertentu bila block != "".
func (s *Server) render(w http.ResponseWriter, page, block string, data map[string]any) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "halaman tidak ada", http.StatusInternalServerError)
		return
	}
	name := page + ".html"
	if block != "" {
		name = block
	}
	if data["Flash"] != nil {
		http.SetCookie(w, &http.Cookie{Name: "bridge_flash", Path: "/", MaxAge: -1})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, name, data); err != nil {
		s.Log.Error("render", "page", page, "block", block, "error", err)
	}
}

func (s *Server) pageData(r *http.Request, se *session, aktif string) map[string]any {
	var flash map[string]string
	if c, err := r.Cookie("bridge_flash"); err == nil {
		if b, err := base64.RawURLEncoding.DecodeString(c.Value); err == nil {
			if kind, msg, ok := strings.Cut(string(b), "|"); ok {
				flash = map[string]string{"Kind": kind, "Msg": msg}
			}
		}
	}
	data := map[string]any{
		"Role":    se.U.Role,
		"Nama":    se.U.Nama,
		"User":    se.User,
		"CSRF":    s.csrfToken(se),
		"Aktif":   aktif,
		"Path":    r.URL.Path,
		"Cfg":     s.Core.Cfg,
		"Procs":   s.Sup.Status(),
		"T":       normalisasiTampilan(se.U.Tampilan),
		"Menu":    menuUntuk(se.U.Role),
		"Temas":   daftarTema,
		"TemaCSS": temaCSS,
	}
	if flash != nil && r.Header.Get("HX-Request") != "true" {
		data["Flash"] = flash
	}
	return data
}

type menuItem struct{ Key, Label, Ikon, URL, Deskripsi string }

// menuUtama: dipakai topbar, sidebar, dan menu HP.
var menuUtama = []menuItem{
	{"beranda", "Dashboard", "fa-chart-pie", "/", "Rekap pelayanan radiologi"},
	{"order", "Order", "fa-clipboard-list", "/order", "Order foto dari SIMRS & status alat"},
	{"baca", "Baca", "fa-user-doctor", "/baca", "Antrian ekspertise dokter radiologi"},
	{"nyasar", "Gambar Nyasar", "fa-compass", "/nyasar", "Gambar yang belum cocok dengan order"},
	{"log", "Log & Kirim", "fa-clock-rotate-left", "/log", "Kiriman ke SIMRS, SATUSEHAT & audit"},
	{"laporan", "Laporan", "fa-file-excel", "/laporan", "Tarik data ke Excel"},
}

var menuAdmin = menuItem{"pengguna", "Pengguna", "fa-users-gear", "/pengguna", "Kelola akun & hak akses"}

// menuUntuk: menu Pengguna hanya tampil untuk ADMIN.
func menuUntuk(role string) []menuItem {
	if role != "ADMIN" {
		return menuUtama
	}
	return append(append([]menuItem{}, menuUtama...), menuAdmin)
}
