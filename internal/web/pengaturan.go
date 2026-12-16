package web

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/notify"
	"bridge-radiologi/internal/store"
)

// Halaman Pengaturan (khusus ADMIN): wadah sambungan bridge ke aplikasi lain.
// Bagian pertama: Penyedia API (SIMRS/RME) dan Log API.

type tabPengaturan struct{ Key, Label, Ikon, URL string }

var tabsPengaturan = []tabPengaturan{
	{"api", "Penyedia API", "fa-plug", "/pengaturan/api"},
	{"log", "Log API", "fa-right-left", "/pengaturan/log"},
	{"katalog", "Katalog Pemeriksaan", "fa-list-check", "/pengaturan/katalog"},
	{"worklist", "Format Worklist", "fa-table-list", "/pengaturan/worklist"},
	{"cocok", "Pencocokan Gambar", "fa-link", "/pengaturan/pencocokan"},
	{"dicom", "Identitas DICOM", "fa-network-wired", "/pengaturan/dicom"},
}

// Bagian yang direncanakan (tampil sebagai "segera").
var tabsSegera = []tabPengaturan{}

type endpointAPI struct{ Method, Path, Ket string }

var daftarEndpoint = []endpointAPI{
	{"GET", "/pemeriksaan", "Daftar kode pemeriksaan"},
	{"POST", "/orders", "Kirim order pemeriksaan (masuk worklist alat)"},
	{"GET", "/orders/{accession}", "Status order"},
	{"DELETE", "/orders/{accession}?alasan=", "Batalkan order (selama belum difoto)"},
	{"GET", "/orders/{accession}/preview.jpg?i=0", "Gambar JPG"},
	{"GET", "/orders/{accession}/archive.zip", "File DICOM asli"},
	{"GET", "/orders/{accession}/ekspertise", "Hasil bacaan FINAL"},
}

type eventWebhook struct{ Event, Ket string }

var daftarEvent = []eventWebhook{
	{"order.status", "Pasien mulai/batal difoto (dari alat)"},
	{"study.ready", "Gambar sudah lengkap diterima"},
	{"report.final", "Hasil bacaan dokter final / addendum"},
	{"ping", "Tes koneksi dari halaman ini"},
}

func (s *Server) pengaturanData(r *http.Request, se *session, tab string) map[string]any {
	data := s.pageData(r, se, "pengaturan")
	data["Tab"] = tab
	data["Tabs"] = tabsPengaturan
	data["TabsSegera"] = tabsSegera
	return data
}

func (s *Server) pengaturanAPI(w http.ResponseWriter, r *http.Request, se *session) {
	ctx := r.Context()
	klien, err := s.Core.Store.ListAPIKlien(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	data := s.pengaturanData(r, se, "api")
	data["Klien"] = klien
	aktif := 0
	for _, k := range klien {
		if k.Aktif {
			aktif++
		}
	}
	if s.Core.Cfg.APIToken != "" {
		aktif++
		t, n, _ := s.Core.Store.TerakhirDipakai(ctx, KlienEnv)
		data["EnvToken"] = map[string]any{"Awal": s.Core.Cfg.APIToken[:min(4, len(s.Core.Cfg.APIToken))], "Terakhir": t, "Jumlah": n}
	}
	data["JmlKlienAktif"] = aktif
	hariIni := time.Now().Add(-24 * time.Hour)
	rk, _ := s.Core.Store.RingkasAPILog(ctx, store.APILogFilter{Dari: hariIni, Sampai: time.Now().Add(time.Minute)})
	data["Ringkas24"] = rk
	data["BaseURL"] = strings.TrimRight(s.Core.Cfg.PublicURL, "/") + "/api/v1"
	data["Endpoint"] = daftarEndpoint
	data["Event"] = daftarEvent

	// webhook
	urlWH := s.Core.WebhookURL(ctx)
	_, adaLayar, _ := s.Core.Store.Pengaturan(ctx, core.KunciWebhookURL)
	sumber := ".env"
	if adaLayar {
		sumber = "layar"
	}
	_, khusus := s.Core.WebhookSecret(ctx)
	antre, gagal, _ := s.Core.Store.RingkasOutbox(ctx)
	terakhir, _, _ := s.Core.Store.ListAPILog(ctx, store.APILogFilter{Dari: time.Now().AddDate(0, 0, -90), Sampai: time.Now().Add(time.Minute), Arah: "KELUAR", Limit: 1})
	wh := map[string]any{"URL": urlWH, "Sumber": sumber, "SecretKhusus": khusus, "Antre": antre, "Gagal": gagal}
	if len(terakhir) > 0 {
		wh["Terakhir"] = terakhir[0]
	}
	data["Webhook"] = wh
	s.render(w, "pengaturan_api", "", data)
}

// ---------- klien API ----------

func bacaFormKlien(r *http.Request) (nama, ket, pesan string) {
	nama = strings.Join(strings.Fields(r.PostFormValue("nama")), " ")
	ket = strings.TrimSpace(r.PostFormValue("keterangan"))
	switch {
	case nama == "":
		pesan = "Nama aplikasi wajib diisi, mis. RME SIMRS"
	case utf8.RuneCountInString(nama) > 60:
		pesan = "Nama terlalu panjang (maks. 60 karakter)"
	case utf8.RuneCountInString(ket) > 200:
		pesan = "Keterangan terlalu panjang (maks. 200 karakter)"
	case nama == KlienEnv || nama == notify.KlienWebhook || strings.HasPrefix(nama, "("):
		pesan = "Nama itu dipakai sistem, pilih nama lain"
	}
	return
}

func (s *Server) klienTambah(w http.ResponseWriter, r *http.Request, se *session) {
	nama, ket, pesan := bacaFormKlien(r)
	if pesan != "" {
		galat(w, pesan)
		return
	}
	token, awal := buatToken()
	id, err := s.Core.Store.InsertAPIKlien(r.Context(), nama, ket, hashToken(token), awal, se.User)
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "KLIEN_API_TAMBAH", strconv.FormatInt(id, 10), nama)
	toast(w, "ok", "Klien API "+nama+" dibuat")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "nama": nama, "token": token})
}

func (s *Server) targetKlien(w http.ResponseWriter, r *http.Request) *store.APIKlien {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	k, err := s.Core.Store.APIKlienByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Klien tidak ditemukan, muat ulang halaman"})
		return nil
	}
	if err != nil {
		s.fail(w, err)
		return nil
	}
	return k
}

func (s *Server) klienUbah(w http.ResponseWriter, r *http.Request, se *session) {
	k := s.targetKlien(w, r)
	if k == nil {
		return
	}
	nama, ket, pesan := bacaFormKlien(r)
	if pesan != "" {
		galat(w, pesan)
		return
	}
	if err := s.Core.Store.UbahAPIKlien(r.Context(), k.ID, nama, ket); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "KLIEN_API_UBAH", strconv.FormatInt(k.ID, 10), k.Nama+" → "+nama)
	sukses(w, "Klien "+nama+" disimpan")
}

func (s *Server) klienToken(w http.ResponseWriter, r *http.Request, se *session) {
	k := s.targetKlien(w, r)
	if k == nil {
		return
	}
	token, awal := buatToken()
	if err := s.Core.Store.GantiTokenAPIKlien(r.Context(), k.ID, hashToken(token), awal); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "KLIEN_API_TOKEN_BARU", strconv.FormatInt(k.ID, 10), k.Nama)
	toast(w, "ok", "Token baru untuk "+k.Nama+" dibuat; token lama tidak berlaku")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "nama": k.Nama, "token": token})
}

func (s *Server) klienStatus(w http.ResponseWriter, r *http.Request, se *session) {
	k := s.targetKlien(w, r)
	if k == nil {
		return
	}
	aktif := r.PostFormValue("aktif") == "1"
	if err := s.Core.Store.SetAktifAPIKlien(r.Context(), k.ID, aktif); err != nil {
		s.fail(w, err)
		return
	}
	if aktif {
		_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "KLIEN_API_AKTIF", strconv.FormatInt(k.ID, 10), k.Nama)
		sukses(w, k.Nama+" diaktifkan; tokennya berlaku lagi")
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "KLIEN_API_NONAKTIF", strconv.FormatInt(k.ID, 10), k.Nama)
	sukses(w, k.Nama+" dinonaktifkan; request dengan tokennya ditolak")
}

func (s *Server) klienHapus(w http.ResponseWriter, r *http.Request, se *session) {
	k := s.targetKlien(w, r)
	if k == nil {
		return
	}
	if err := s.Core.Store.DeleteAPIKlien(r.Context(), k.ID); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "KLIEN_API_HAPUS", strconv.FormatInt(k.ID, 10), k.Nama)
	sukses(w, "Klien "+k.Nama+" dihapus; riwayat log-nya tetap tersimpan")
}

// ---------- webhook ----------

func cekURLWebhook(v string) string {
	if v == "" {
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "Alamat harus lengkap, diawali http:// atau https://"
	}
	if len(v) > 500 {
		return "Alamat terlalu panjang"
	}
	return ""
}

func (s *Server) webhookSimpan(w http.ResponseWriter, r *http.Request, se *session) {
	v := strings.TrimSpace(r.PostFormValue("url"))
	if pesan := cekURLWebhook(v); pesan != "" {
		galat(w, pesan)
		return
	}
	if err := s.Core.Store.SetPengaturan(r.Context(), core.KunciWebhookURL, v, se.User); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "WEBHOOK_URL", "", v)
	if v == "" {
		sukses(w, "Webhook dinonaktifkan; hasil tidak dikirim otomatis ke SIMRS")
		return
	}
	sukses(w, "Alamat webhook disimpan dan langsung berlaku")
}

func (s *Server) webhookSecretBaru(w http.ResponseWriter, r *http.Request, se *session) {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	secret := "whsec_" + hex.EncodeToString(b)
	if err := s.Core.Store.SetPengaturan(r.Context(), core.KunciWebhookSecret, secret, se.User); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "WEBHOOK_SECRET_BARU", "", "")
	toast(w, "ok", "Secret webhook baru dibuat; berikan ke tim SIMRS")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "secret": secret})
}

// webhookSecretLihat: hanya secret khusus webhook yang bisa dilihat, bukan BRIDGE_SECRET.
func (s *Server) webhookSecretLihat(w http.ResponseWriter, r *http.Request, se *session) {
	secret, khusus := s.Core.WebhookSecret(r.Context())
	if !khusus {
		galat(w, "Webhook masih memakai secret bawaan .env yang tidak ditampilkan. Buat secret khusus dulu.")
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "WEBHOOK_SECRET_LIHAT", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "secret": secret})
}

func (s *Server) webhookTes(w http.ResponseWriter, r *http.Request, se *session) {
	urlWH, secret := s.Core.WebhookConf(r.Context())
	if urlWH == "" {
		galat(w, "Isi dan simpan alamat webhook dulu")
		return
	}
	payload, _ := json.Marshal(map[string]any{
		"event": "ping", "pesan": "Tes koneksi dari Bridge Radiologi",
		"waktu": time.Now().In(s.Core.Cfg.Location).Format(time.RFC3339), "oleh": se.User,
	})
	h := notify.Kirim(r.Context(), &http.Client{Timeout: 15 * time.Second}, urlWH, secret, "ping",
		"tes-"+strconv.FormatInt(time.Now().Unix(), 10), payload)
	notify.CatatLog(r.Context(), s.Core.Store, s.Log, urlWH, "ping", payload, h)
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "WEBHOOK_TES", "", strconv.Itoa(h.Status))
	out := map[string]any{"ok": h.Err == nil, "status": h.Status, "durasi_ms": h.Durasi.Milliseconds(),
		"respon": strings.TrimSpace(h.Respon)}
	if h.Err != nil {
		out["error"] = h.Err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- log API ----------

func (s *Server) pengaturanLog(w http.ResponseWriter, r *http.Request, se *session) {
	q := r.URL.Query()
	loc := s.Core.Cfg.Location
	hariIni := time.Now().In(loc).Format("2006-01-02")
	dariS, sampaiS := q.Get("dari"), q.Get("sampai")
	if dariS == "" {
		dariS = hariIni
	}
	if sampaiS == "" {
		sampaiS = hariIni
	}
	dari, err1 := time.ParseInLocation("2006-01-02", dariS, loc)
	sampai, err2 := time.ParseInLocation("2006-01-02", sampaiS, loc)
	pesan := ""
	if err1 != nil || err2 != nil {
		pesan = "Format tanggal tidak dikenali, ditampilkan hari ini"
		dari, _ = time.ParseInLocation("2006-01-02", hariIni, loc)
		sampai, dariS, sampaiS = dari, hariIni, hariIni
	} else if sampai.Before(dari) {
		dari, sampai = sampai, dari
		dariS, sampaiS = sampaiS, dariS
	}
	arah := q.Get("arah")
	if arah != "MASUK" && arah != "KELUAR" {
		arah = ""
	}
	hasil := q.Get("hasil")
	if hasil != "ok" && hasil != "gagal" {
		hasil = ""
	}
	hal, _ := strconv.Atoi(q.Get("hal"))
	if hal < 1 {
		hal = 1
	}
	const perHal = 50
	f := store.APILogFilter{Dari: dari, Sampai: sampai.AddDate(0, 0, 1), Arah: arah, Hasil: hasil,
		Klien: q.Get("klien"), Cari: strings.TrimSpace(q.Get("q")), Limit: perHal, Offset: (hal - 1) * perHal}
	rows, total, err := s.Core.Store.ListAPILog(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	rk, _ := s.Core.Store.RingkasAPILog(r.Context(), f)
	klien, _ := s.Core.Store.KlienDiLog(r.Context())
	data := s.pengaturanData(r, se, "log")
	data["Rows"] = rows
	data["Total"] = total
	data["Ringkas"] = rk
	data["KlienLog"] = klien
	data["F"] = map[string]string{"dari": dariS, "sampai": sampaiS, "arah": arah, "hasil": hasil, "klien": f.Klien, "q": f.Cari}
	data["Hal"] = hal
	data["JmlHal"] = (total + perHal - 1) / perHal
	data["Awal"] = f.Offset + 1
	data["Akhir"] = f.Offset + len(rows)
	data["Pesan"] = pesan
	data["QS"] = func(halBaru int) string {
		v := url.Values{}
		for k, x := range map[string]string{"dari": dariS, "sampai": sampaiS, "arah": arah, "hasil": hasil, "klien": f.Klien, "q": f.Cari} {
			if x != "" {
				v.Set(k, x)
			}
		}
		if halBaru > 1 {
			v.Set("hal", strconv.Itoa(halBaru))
		}
		return v.Encode()
	}
	s.render(w, "pengaturan_log", "", data)
}

// rapikanJSON: JSON ditampilkan berindentasi supaya mudah dibaca; teks lain apa adanya.
func rapikanJSON(s string) string {
	t := strings.TrimSpace(s)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return s
	}
	var b bytes.Buffer
	if json.Indent(&b, []byte(t), "", "  ") != nil {
		return s
	}
	return b.String()
}

func (s *Server) pengaturanLogDetail(w http.ResponseWriter, r *http.Request, se *session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	l, err := s.Core.Store.APILogByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Log tidak ditemukan (mungkin sudah lewat 90 hari)"})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": l.ID, "waktu": l.At.In(s.Core.Cfg.Location).Format("02/01/2006 15:04:05"), "arah": l.Arah,
		"klien": l.Klien, "method": l.Method, "url": l.URL, "event": l.Event, "accession": l.Accession,
		"status": l.Status, "durasi_ms": l.DurasiMS, "ip": l.IP, "sukses": l.Sukses(),
		"req": rapikanJSON(l.ReqBody), "resp": rapikanJSON(l.RespBody), "galat": l.Galat,
	})
}
