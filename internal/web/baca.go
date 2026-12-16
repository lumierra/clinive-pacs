package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/store"
)

// viewerLink membuka semua studi milik order di OHIF.
func (s *Server) viewerLink(studies []*store.Study) string {
	if s.Core.Cfg.ViewerAddr == "" || len(studies) == 0 {
		return ""
	}
	uids := make([]string, 0, len(studies))
	for _, st := range studies {
		uids = append(uids, st.StudyUID)
	}
	return s.Core.Cfg.ViewerURL + "/viewer?StudyInstanceUIDs=" + url.QueryEscape(strings.Join(uids, ","))
}

func (s *Server) bacaList(w http.ResponseWriter, r *http.Request, se *session) {
	tab := r.URL.Query().Get("tab")
	dari, sampai, tgl := s.dayRange(r)
	rows, err := s.Core.Store.AntrianBaca(r.Context(), tab != "selesai", dari, sampai)
	if err != nil {
		s.fail(w, err)
		return
	}
	data := s.pageData(r, se, "baca")
	data["Rows"], data["Tab"], data["Tgl"] = rows, tab, tgl
	if r.Header.Get("HX-Request") == "true" {
		s.render(w, "baca_list", "baca_rows", data)
		return
	}
	s.render(w, "baca_list", "", data)
}

type bacaCtx struct {
	O       *store.Order
	Studies []*store.Study
	Files   []fileRef
	Versi   []*store.Ekspertise
	Final   []*store.Ekspertise
	Draft   *store.Ekspertise
}

func (s *Server) loadBaca(r *http.Request, acc string) (*bacaCtx, error) {
	o, err := s.Core.Store.OrderByAccession(r.Context(), s.Core.Store.Pool, acc)
	if err != nil {
		return nil, err
	}
	studies, err := s.Core.Store.StudiesForOrder(r.Context(), o.ID)
	if err != nil {
		return nil, err
	}
	files, err := s.orderFiles(r, acc)
	if err != nil {
		return nil, err
	}
	versi, err := s.Core.Store.EkspertiseOrder(r.Context(), o.ID)
	if err != nil {
		return nil, err
	}
	b := &bacaCtx{O: o, Studies: studies, Files: files, Versi: versi}
	for _, e := range versi {
		if e.Status == "FINAL" {
			b.Final = append(b.Final, e)
		} else {
			b.Draft = e
		}
	}
	return b, nil
}

func (s *Server) bacaForm(w http.ResponseWriter, r *http.Request, se *session) {
	b, err := s.loadBaca(r, r.PathValue("acc"))
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	data := s.pageData(r, se, "baca")
	data["B"] = b
	data["Viewer"] = s.viewerLink(b.Studies)
	data["Template"] = s.Core.PemeriksaanTemplate(b.O.PemeriksaanKode)
	// isi awal form: draft, atau (untuk addendum) laporan final terakhir sebagai titik awal
	isi := store.EksInput{}
	switch {
	case b.Draft != nil:
		isi = store.EksInput{Temuan: b.Draft.Temuan, Kesan: b.Draft.Kesan, Saran: b.Draft.Saran, Rev: b.Draft.Rev}
	case len(b.Final) > 0:
		last := b.Final[len(b.Final)-1]
		isi = store.EksInput{Temuan: last.Temuan, Kesan: last.Kesan, Saran: last.Saran}
	}
	data["Isi"] = isi
	data["BolehEdit"] = se.U.Role == "DOKTER" && b.O.Status == "SELESAI"
	data["ModeAddendum"] = len(b.Final) > 0
	s.render(w, "baca", "", data)
}

func eksInput(r *http.Request) store.EksInput {
	rev, _ := strconv.Atoi(r.PostFormValue("rev"))
	return store.EksInput{Temuan: r.PostFormValue("temuan"), Kesan: r.PostFormValue("kesan"),
		Saran: r.PostFormValue("saran"), Rev: rev}
}

// bacaSimpan: simpan draft (dipanggil autosave & tombol). Balasan: status kecil + rev baru (OOB).
func (s *Server) bacaSimpan(w http.ResponseWriter, r *http.Request, se *session) {
	o, err := s.Core.Store.OrderByAccession(r.Context(), s.Core.Store.Pool, r.PathValue("acc"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	e, err := s.Core.SimpanEkspertise(r.Context(), o, eksInput(r), se.U)
	data := map[string]any{}
	switch {
	case err == nil:
		data["Ok"], data["Rev"], data["Jam"] = true, e.Rev, time.Now().In(s.Core.Cfg.Location).Format("15:04:05")
	case errors.Is(err, store.ErrStale), errors.Is(err, core.ErrBukanDokter), errors.Is(err, core.ErrBelumAdaFoto),
		errors.Is(err, core.ErrTerlaluPanjang):
		data["Err"] = err.Error()
	default:
		s.Log.Error("simpan ekspertise", "error", err)
		data["Err"] = "gagal menyimpan, coba lagi"
	}
	s.render(w, "baca", "simpan_status", data)
}

func (s *Server) bacaFinal(w http.ResponseWriter, r *http.Request, se *session) {
	acc := r.PathValue("acc")
	o, err := s.Core.Store.OrderByAccession(r.Context(), s.Core.Store.Pool, acc)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	e, err := s.Core.FinalkanEkspertise(r.Context(), o, eksInput(r), se.U)
	switch {
	case err == nil:
		kind := "Ekspertise"
		if e.Versi > 1 {
			kind = "Addendum"
		}
		toast(w, "ok", kind+" "+acc+" final dan dikirim ke SIMRS")
		w.Header().Set("HX-Redirect", "/baca")
	case errors.Is(err, store.ErrStale), errors.Is(err, core.ErrBukanDokter), errors.Is(err, core.ErrBelumAdaFoto),
		errors.Is(err, core.ErrKesanKosong), errors.Is(err, core.ErrTerlaluPanjang):
		s.render(w, "baca", "simpan_status", map[string]any{"Err": err.Error()})
	default:
		s.Log.Error("finalisasi ekspertise", "error", err)
		s.render(w, "baca", "simpan_status", map[string]any{"Err": "gagal finalisasi, coba lagi"})
	}
}

func (s *Server) bacaHapusDraft(w http.ResponseWriter, r *http.Request, se *session) {
	acc := r.PathValue("acc")
	if se.U.Role != "DOKTER" {
		http.Error(w, core.ErrBukanDokter.Error(), http.StatusForbidden)
		return
	}
	o, err := s.Core.Store.OrderByAccession(r.Context(), s.Core.Store.Pool, acc)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.Core.Store.HapusDraft(r.Context(), o.ID, se.User); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	toast(w, "ok", "Draft dihapus")
	w.Header().Set("HX-Redirect", "/baca/"+acc)
}

// ---------- cetak ----------

func (s *Server) renderCetak(w http.ResponseWriter, r *http.Request, acc string) {
	b, err := s.loadBaca(r, acc)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	data := map[string]any{"B": b, "Cfg": s.Core.Cfg, "Dicetak": time.Now().In(s.Core.Cfg.Location)}
	if n := len(b.Final); n > 0 && b.Final[n-1].KodeVerifikasi != nil {
		kode := *b.Final[n-1].KodeVerifikasi
		url := s.Core.Cfg.PublicURL + "/v/" + kode
		data["Kode"], data["VerURL"], data["QR"] = kode, url, qrDataURL(url)
	}
	s.render(w, "cetak", "", data)
}

func (s *Server) bacaCetak(w http.ResponseWriter, r *http.Request, se *session) {
	s.renderCetak(w, r, r.PathValue("acc"))
}

func (s *Server) signedCetak(w http.ResponseWriter, r *http.Request) {
	if s.Core.VerifySigned(r.URL.Path, r.URL.Query().Get("exp"), r.URL.Query().Get("sig")) != nil {
		http.Error(w, "link tidak valid atau kedaluwarsa", http.StatusForbidden)
		return
	}
	s.renderCetak(w, r, r.PathValue("acc"))
}

// ---------- API ----------

func eksJSON(s *Server, e *store.Ekspertise) map[string]any {
	m := map[string]any{"versi": e.Versi, "status": e.Status, "addendum": e.Versi > 1,
		"temuan": e.Temuan, "kesan": e.Kesan, "saran": e.Saran,
		"dokter_nama": e.DokterNama, "dokter_sip": e.DokterSIP, "final_at": nil}
	if e.FinalAt != nil {
		m["final_at"] = e.FinalAt.In(s.Core.Cfg.Location).Format(time.RFC3339)
	}
	return m
}

// apiEkspertise: hanya laporan FINAL yang dikirim ke SIMRS (draft tidak pernah keluar).
func (s *Server) apiEkspertise(w http.ResponseWriter, r *http.Request) {
	acc := r.PathValue("acc")
	o, err := s.Core.Store.OrderByAccession(r.Context(), s.Core.Store.Pool, acc)
	if s.apiErr(w, err) {
		return
	}
	versi, err := s.Core.Store.EkspertiseOrder(r.Context(), o.ID)
	if s.apiErr(w, err) {
		return
	}
	list := []map[string]any{}
	for _, e := range versi {
		if e.Status == "FINAL" {
			list = append(list, eksJSON(s, e))
		}
	}
	status := "BELUM"
	if len(list) > 0 {
		status = "FINAL"
	}
	writeJSON(w, http.StatusOK, map[string]any{"accession": acc, "status": status, "laporan": list,
		"cetak_url": s.Core.SignedURL("/files/"+acc+"/ekspertise", 24*time.Hour)})
}
