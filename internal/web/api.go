package web

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/store"
)

func (s *Server) orderJSON(r *http.Request, o *store.Order) map[string]any {
	out := map[string]any{
		"accession":        o.Accession,
		"simrs_order_id":   o.SimrsOrderID,
		"study_uid":        o.StudyUID,
		"no_rm":            o.NoRM,
		"nama":             o.Nama,
		"pemeriksaan":      o.PemeriksaanKode,
		"pemeriksaan_nama": o.PemeriksaanNama,
		"modalitas":        o.Modalitas,
		"no_registrasi":    o.NoRegistrasi,
		"jadwal":           o.Jadwal.In(s.Core.Cfg.Location).Format(time.RFC3339),
		"status":           o.Status,
		"selesai_at":       nil,
		"jumlah_gambar":    0,
	}
	if o.SelesaiAt != nil {
		out["selesai_at"] = o.SelesaiAt.In(s.Core.Cfg.Location).Format(time.RFC3339)
	}
	out["ekspertise_status"] = "BELUM"
	if m, err := s.Core.Store.EksStatusMap(r.Context(), []int64{o.ID}); err == nil && m[o.ID] == "FINAL" {
		out["ekspertise_status"] = "FINAL"
	}
	if s.Core.Cfg.SatusehatHost != "" {
		ss := "BELUM"
		if fw, err := s.Core.Store.ForwardOrder(r.Context(), o.ID); err == nil && len(fw) > 0 {
			ss = fw[len(fw)-1].Status
		}
		out["satusehat_status"] = ss
	}
	if studies, err := s.Core.Store.StudiesForOrder(r.Context(), o.ID); err == nil {
		n := 0
		for _, st := range studies {
			n += st.JumlahGambar
		}
		out["jumlah_gambar"] = n
	}
	return out
}

func (s *Server) apiKatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": s.Core.Cfg.KatalogList})
}

func (s *Server) apiCreateOrder(w http.ResponseWriter, r *http.Request) {
	var in core.OrderInput
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON tidak valid: " + err.Error()})
		return
	}
	o, created, err := s.Core.CreateOrder(r.Context(), in, "SIMRS", "SIMRS")
	var verr core.ValidationError
	switch {
	case errors.As(err, &verr):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "data tidak valid", "fields": verr})
		return
	case errors.Is(err, store.ErrAccessionDipakai):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "accession": in.Accession})
		return
	case err != nil && o == nil:
		s.Log.Error("buat order", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "gagal menyimpan order"})
		return
	case err != nil:
		// order tersimpan tetapi worklist gagal: SIMRS cukup kirim ulang (idempoten)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "accession": o.Accession})
		return
	}
	code := http.StatusCreated
	if !created {
		code = http.StatusOK
	}
	writeJSON(w, code, s.orderJSON(r, o))
}

func (s *Server) apiGetOrder(w http.ResponseWriter, r *http.Request) {
	o, err := s.Core.Store.OrderByAccession(r.Context(), s.Core.Store.Pool, r.PathValue("acc"))
	if s.apiErr(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, s.orderJSON(r, o))
}

func (s *Server) apiCancelOrder(w http.ResponseWriter, r *http.Request) {
	o, err := s.Core.CancelOrder(r.Context(), r.PathValue("acc"), "SIMRS", r.URL.Query().Get("alasan"))
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "hanya order MENUNGGU yang bisa dibatalkan"})
		return
	}
	if s.apiErr(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, s.orderJSON(r, o))
}

func (s *Server) apiErr(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "order tidak ditemukan"})
		return true
	}
	s.Log.Error("api", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "kesalahan server"})
	return true
}

func (s *Server) apiPreview(w http.ResponseWriter, r *http.Request) {
	s.servePreview(w, r, r.PathValue("acc"))
}

func (s *Server) apiArchive(w http.ResponseWriter, r *http.Request) {
	s.serveArchive(w, r, r.PathValue("acc"), "SIMRS")
}

func (s *Server) signedPreview(w http.ResponseWriter, r *http.Request) {
	if s.Core.VerifySigned(r.URL.Path, r.URL.Query().Get("exp"), r.URL.Query().Get("sig")) != nil {
		http.Error(w, "link tidak valid atau kedaluwarsa", http.StatusForbidden)
		return
	}
	s.servePreview(w, r, r.PathValue("acc"))
}

func (s *Server) signedArchive(w http.ResponseWriter, r *http.Request) {
	if s.Core.VerifySigned(r.URL.Path, r.URL.Query().Get("exp"), r.URL.Query().Get("sig")) != nil {
		http.Error(w, "link tidak valid atau kedaluwarsa", http.StatusForbidden)
		return
	}
	s.serveArchive(w, r, r.PathValue("acc"), "LINK:"+clientIP(r))
}

type fileRef struct {
	Study    *store.Study
	Instance *store.Instance
}

// orderFiles mengembalikan semua gambar milik order (urut waktu terima).
func (s *Server) orderFiles(r *http.Request, acc string) ([]fileRef, error) {
	o, err := s.Core.Store.OrderByAccession(r.Context(), s.Core.Store.Pool, acc)
	if err != nil {
		return nil, err
	}
	studies, err := s.Core.Store.StudiesForOrder(r.Context(), o.ID)
	if err != nil {
		return nil, err
	}
	var out []fileRef
	for _, st := range studies {
		ins, err := s.Core.Store.Instances(r.Context(), st.ID)
		if err != nil {
			return nil, err
		}
		for _, in := range ins {
			out = append(out, fileRef{st, in})
		}
	}
	return out, nil
}

func (s *Server) studyPath(st *store.Study, name string) string {
	return filepath.Join(s.Core.Cfg.StudiesDir(), st.Folder, name)
}

// servePreview mengirim JPG gambar ke-i (default 0).
func (s *Server) servePreview(w http.ResponseWriter, r *http.Request, acc string) {
	files, err := s.orderFiles(r, acc)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "kesalahan server", http.StatusInternalServerError)
		return
	}
	i, _ := strconv.Atoi(r.URL.Query().Get("i"))
	if i < 0 || i >= len(files) || files[i].Instance.Preview == "" {
		http.Error(w, "gambar belum tersedia", http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeFile(w, r, s.studyPath(files[i].Study, files[i].Instance.Preview))
}

// serveArchive mengirim ZIP berisi file DICOM asli semua gambar order.
func (s *Server) serveArchive(w http.ResponseWriter, r *http.Request, acc, aktor string) {
	files, err := s.orderFiles(r, acc)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "kesalahan server", http.StatusInternalServerError)
		return
	}
	if len(files) == 0 {
		http.Error(w, "belum ada gambar", http.StatusNotFound)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, aktor, "UNDUH_ZIP", acc, strconv.Itoa(len(files))+" file")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+acc+`.zip"`)
	zw := zip.NewWriter(w)
	for i, f := range files {
		src, err := os.Open(s.studyPath(f.Study, f.Instance.File))
		if err != nil {
			s.Log.Error("zip: file hilang", "file", f.Instance.File, "error", err)
			continue
		}
		hdr := &zip.FileHeader{Name: acc + "/IMG" + strconv.Itoa(i+1) + ".dcm", Method: zip.Store, Modified: time.Now()}
		dst, err := zw.CreateHeader(hdr)
		if err == nil {
			_, err = io.Copy(dst, src)
		}
		src.Close()
		if err != nil {
			s.Log.Error("zip", "error", err)
			return
		}
	}
	_ = zw.Close()
}
