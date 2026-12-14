package web

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/store"
)

// ---------- login ----------

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.getSession(r); ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, "login", "", map[string]any{"RSNama": s.Core.Cfg.RSNama, "Next": r.URL.Query().Get("next")})
}

// safeNext hanya mengizinkan kembali ke halaman bridge sendiri atau viewer, bukan situs lain.
func (s *Server) safeNext(next string) string {
	switch {
	case next == "":
		return "/"
	case strings.HasPrefix(next, "/") && !strings.HasPrefix(next, "//") && !strings.HasPrefix(next, "/\\"):
		return next
	case s.Core.Cfg.ViewerURL != "" && strings.HasPrefix(next, s.Core.Cfg.ViewerURL+"/"):
		return next
	}
	return "/"
}

// dummyHash dipakai saat username tidak ada, supaya waktu respons sama (tidak membocorkan username).
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("bukan-password"), bcrypt.DefaultCost)

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if s.tooManyFailures(ip) {
		w.WriteHeader(http.StatusTooManyRequests)
		s.render(w, "login", "", map[string]any{"RSNama": s.Core.Cfg.RSNama, "Error": "Terlalu banyak percobaan. Coba lagi 10 menit lagi."})
		return
	}
	user := strings.TrimSpace(r.PostFormValue("username"))
	pass := r.PostFormValue("password")
	u, err := s.Core.Store.UserByUsername(r.Context(), user)
	hash := dummyHash
	if err == nil {
		hash = []byte(u.PasswordHash)
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(pass)) != nil || err != nil {
		s.recordFailure(ip)
		_ = store.Audit(r.Context(), s.Core.Store.Pool, user, "LOGIN_GAGAL", ip, "")
		w.WriteHeader(http.StatusUnauthorized)
		s.render(w, "login", "", map[string]any{"RSNama": s.Core.Cfg.RSNama, "Error": "Username atau password salah.", "Username": user, "Next": r.PostFormValue("next")})
		return
	}
	if !u.Aktif {
		_ = store.Audit(r.Context(), s.Core.Store.Pool, u.Username, "LOGIN_NONAKTIF", ip, "")
		w.WriteHeader(http.StatusForbidden)
		s.render(w, "login", "", map[string]any{"RSNama": s.Core.Cfg.RSNama, "Error": "Akun ini dinonaktifkan. Hubungi admin radiologi.", "Username": user})
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, u.Username, "LOGIN", ip, "")
	s.setSession(w, r, u)
	http.Redirect(w, r, s.safeNext(r.PostFormValue("next")), http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, se *session) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// ---------- dashboard ----------

func (s *Server) dayRange(r *http.Request) (time.Time, time.Time, string) {
	loc := s.Core.Cfg.Location
	tgl := r.URL.Query().Get("tgl")
	d, err := time.ParseInLocation("2006-01-02", tgl, loc)
	if err != nil {
		now := time.Now().In(loc)
		d = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	}
	return d, d.AddDate(0, 0, 1), d.Format("2006-01-02")
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request, se *session) {
	data := s.pageData(r, se, "order")
	if err := s.fillOrders(r, data); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.fillStats(r, data); err != nil {
		s.fail(w, err)
		return
	}
	data["Katalog"] = s.Core.Cfg.KatalogList
	s.render(w, "orders", "", data)
}

func (s *Server) fillOrders(r *http.Request, data map[string]any) error {
	dari, sampai, tgl := s.dayRange(r)
	q := r.URL.Query()
	orders, err := s.Core.Store.ListOrders(r.Context(), store.OrderFilter{
		Dari: dari, Sampai: sampai, Status: q.Get("status"), Q: q.Get("q"),
	})
	data["Orders"], data["Tgl"], data["Status"], data["Q"] = orders, tgl, q.Get("status"), q.Get("q")
	if err != nil {
		return err
	}
	ids := make([]int64, 0, len(orders))
	for _, o := range orders {
		ids = append(ids, o.ID)
	}
	data["Eks"], err = s.Core.Store.EksStatusMap(r.Context(), ids)
	return err
}

func (s *Server) fillStats(r *http.Request, data map[string]any) error {
	now := time.Now().In(s.Core.Cfg.Location)
	st, err := s.Core.Store.Stats(r.Context(), time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()))
	data["Stats"] = st
	data["Procs"] = s.Sup.Status()
	return err
}

func (s *Server) ordersTable(w http.ResponseWriter, r *http.Request, se *session) {
	data := s.pageData(r, se, "order")
	if err := s.fillOrders(r, data); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, "orders", "orders_table", data)
}

func (s *Server) statsPartial(w http.ResponseWriter, r *http.Request, se *session) {
	data := s.pageData(r, se, "order")
	if err := s.fillStats(r, data); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, "orders", "stats", data)
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.Log.Error("dashboard", "error", err)
	http.Error(w, "terjadi kesalahan, coba muat ulang", http.StatusInternalServerError)
}

// toast menyimpan pesan singkat (flash) yang tampil sekali di halaman berikutnya.
func toast(w http.ResponseWriter, kind, msg string) {
	http.SetCookie(w, &http.Cookie{Name: "bridge_flash", Path: "/", MaxAge: 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Value: base64.RawURLEncoding.EncodeToString([]byte(kind + "|" + msg))})
}

func (s *Server) manualOrder(w http.ResponseWriter, r *http.Request, se *session) {
	in := core.OrderInput{
		NoRM: r.PostFormValue("no_rm"), Nama: r.PostFormValue("nama"), TglLahir: r.PostFormValue("tgl_lahir"),
		JK: r.PostFormValue("jk"), Pemeriksaan: r.PostFormValue("pemeriksaan"),
		DokterPengirim: r.PostFormValue("dokter_pengirim"), NoRegistrasi: r.PostFormValue("no_registrasi"),
	}
	o, _, err := s.Core.CreateOrder(r.Context(), in, se.User, "MANUAL")
	var verr core.ValidationError
	if errors.As(err, &verr) {
		w.Header().Set("HX-Retarget", "#form-error")
		w.Header().Set("HX-Reswap", "innerHTML")
		s.render(w, "orders", "form_error", map[string]any{"Errors": verr})
		return
	}
	if err != nil && o == nil {
		s.fail(w, err)
		return
	}
	if err != nil {
		toast(w, "warn", err.Error())
	} else {
		toast(w, "ok", "Order "+o.Accession+" dibuat dan masuk worklist alat")
	}
	w.Header().Set("HX-Redirect", "/order")
}

// ---------- detail order ----------

func (s *Server) orderDetail(w http.ResponseWriter, r *http.Request, se *session) {
	acc := r.PathValue("acc")
	o, err := s.Core.Store.OrderByAccession(r.Context(), s.Core.Store.Pool, acc)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	files, err := s.orderFiles(r, acc)
	if err != nil {
		s.fail(w, err)
		return
	}
	studies, err := s.Core.Store.StudiesForOrder(r.Context(), o.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	mpps, err := s.Core.Store.MPPSOrder(r.Context(), o.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	fwd, err := s.Core.Store.ForwardOrder(r.Context(), o.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	data := s.pageData(r, se, "order")
	data["O"], data["Files"], data["Viewer"] = o, files, s.viewerLink(studies)
	data["MPPS"], data["Forward"] = mpps, fwd
	if len(mpps) > 0 {
		data["MPPSAkhir"] = mpps[len(mpps)-1]
	}
	s.render(w, "order", "", data)
}

func (s *Server) cancelOrderUI(w http.ResponseWriter, r *http.Request, se *session) {
	acc := r.PathValue("acc")
	_, err := s.Core.CancelOrder(r.Context(), acc, se.User, r.PostFormValue("alasan"))
	if errors.Is(err, store.ErrConflict) {
		toast(w, "warn", "Order sudah tidak berstatus MENUNGGU")
	} else if err != nil {
		s.fail(w, err)
		return
	} else {
		toast(w, "ok", "Order "+acc+" dibatalkan")
	}
	w.Header().Set("HX-Redirect", "/orders/"+acc)
}

func (s *Server) archiveUI(w http.ResponseWriter, r *http.Request, se *session) {
	s.serveArchive(w, r, r.PathValue("acc"), se.User)
}

func (s *Server) instancePreview(w http.ResponseWriter, r *http.Request, se *session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	in, err := s.Core.Store.InstanceByID(r.Context(), id)
	if err != nil || in.Preview == "" {
		http.NotFound(w, r)
		return
	}
	st, err := s.Core.Store.StudyByID(r.Context(), s.Core.Store.Pool, in.StudyID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeFile(w, r, s.studyPath(st, in.Preview))
}

// ---------- gambar nyasar ----------

type nyasarRow struct {
	S         *store.Study
	Instances []*store.Instance
}

func (s *Server) nyasarPage(w http.ResponseWriter, r *http.Request, se *session) {
	list, err := s.Core.Store.StudiesNyasar(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	rows := make([]nyasarRow, 0, len(list))
	for _, st := range list {
		ins, err := s.Core.Store.Instances(r.Context(), st.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		rows = append(rows, nyasarRow{st, ins})
	}
	data := s.pageData(r, se, "nyasar")
	data["Rows"] = rows
	s.render(w, "nyasar", "", data)
}

func (s *Server) nyasarCari(w http.ResponseWriter, r *http.Request, se *session) {
	orders, err := s.Core.Store.OrdersMenunggu(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		s.fail(w, err)
		return
	}
	data := s.pageData(r, se, "nyasar")
	data["Orders"], data["StudyID"] = orders, r.PathValue("id")
	s.render(w, "nyasar", "nyasar_pilihan", data)
}

func (s *Server) nyasarCocokkan(w http.ResponseWriter, r *http.Request, se *session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	acc := r.PostFormValue("accession")
	err = s.Core.MatchManual(r.Context(), id, acc, se.User)
	switch {
	case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrNotFound):
		toast(w, "warn", "Tidak bisa dicocokkan: "+err.Error())
	case err != nil:
		s.Log.Error("cocok manual", "error", err)
		toast(w, "err", "Gagal: "+err.Error())
	default:
		toast(w, "ok", "Gambar dicocokkan ke order "+acc)
	}
	w.Header().Set("HX-Redirect", "/nyasar")
}

// ---------- log ----------

func (s *Server) logPage(w http.ResponseWriter, r *http.Request, se *session) {
	audit, err := s.Core.Store.ListAudit(r.Context(), 200)
	if err != nil {
		s.fail(w, err)
		return
	}
	outbox, err := s.Core.Store.ListOutbox(r.Context(), 100)
	if err != nil {
		s.fail(w, err)
		return
	}
	fwd, err := s.Core.Store.ListForward(r.Context(), 100)
	if err != nil {
		s.fail(w, err)
		return
	}
	data := s.pageData(r, se, "log")
	data["Audit"], data["Outbox"], data["Forward"] = audit, outbox, fwd
	s.render(w, "log", "", data)
}

func (s *Server) outboxUlang(w http.ResponseWriter, r *http.Request, se *session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.Core.Store.RetryNow(r.Context(), id); err != nil {
		toast(w, "warn", "Pesan tidak ditemukan atau sudah terkirim")
	} else {
		_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "WEBHOOK_ULANG", strconv.FormatInt(id, 10), "")
		toast(w, "ok", "Pesan dijadwalkan kirim ulang")
	}
	w.Header().Set("HX-Redirect", "/log")
}
