package web

// DICOMweb minimal (read-only) untuk viewer OHIF:
//   QIDO-RS  GET /dicomweb/studies?StudyInstanceUID=…|PatientID=…
//            GET /dicomweb/studies/{study}/series
//            GET /dicomweb/studies/{study}/series/{series}/instances
//   WADO-RS  GET /dicomweb/studies/{study}/metadata
//            GET /dicomweb/studies/{study}/series/{series}/metadata
//            GET /dicomweb/studies/{study}/series/{series}/instances/{sop}   (multipart application/dicom)
//   WADO-URI GET /dicomweb/wado?requestType=WADO&studyUID=…&seriesUID=…&objectUID=…
// Hanya studi yang tercatat di bridge yang bisa dibuka; semua akses wajib login.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"bridge-radiologi/internal/store"
)

type dicomJSON = map[string]any

var metaLocks sync.Map // satu pembuatan metadata per file pada satu waktu

// instanceMeta membaca metadata DICOM JSON gambar; dibuat & di-cache saat pertama diminta.
func (s *Server) instanceMeta(r *http.Request, st *store.Study, in *store.Instance) (dicomJSON, error) {
	src := s.studyPath(st, in.File)
	dst := strings.TrimSuffix(src, ".dcm") + ".json"
	if _, err := os.Stat(dst); err != nil {
		mu, _ := metaLocks.LoadOrStore(dst, &sync.Mutex{})
		mu.(*sync.Mutex).Lock()
		if _, err := os.Stat(dst); err != nil {
			if err := s.Core.Engine.Metadata(r.Context(), src, dst); err != nil {
				mu.(*sync.Mutex).Unlock()
				return nil, err
			}
		}
		mu.(*sync.Mutex).Unlock()
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		return nil, err
	}
	var m dicomJSON
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("metadata %s rusak: %w", dst, err)
	}
	return m, nil
}

// pick mengambil sebagian tag (untuk respons QIDO).
func pick(m dicomJSON, tags ...string) dicomJSON {
	out := dicomJSON{}
	for _, t := range tags {
		if v, ok := m[t]; ok {
			out[t] = v
		}
	}
	return out
}

func attr(vr string, vals ...any) dicomJSON {
	if len(vals) == 0 {
		return dicomJSON{"vr": vr}
	}
	return dicomJSON{"vr": vr, "Value": vals}
}

func writeDicomJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/dicom+json")
	w.Header().Set("Cache-Control", "private, no-store")
	_ = json.NewEncoder(w).Encode(v)
}

type studyBundle struct {
	Study     *store.Study
	Instances []*store.Instance
}

func (s *Server) loadStudy(r *http.Request, uid string) (*studyBundle, error) {
	st, err := s.Core.Store.StudyByUID(r.Context(), s.Core.Store.Pool, uid)
	if err != nil {
		return nil, err
	}
	ins, err := s.Core.Store.Instances(r.Context(), st.ID)
	if err != nil {
		return nil, err
	}
	return &studyBundle{st, ins}, nil
}

func (s *Server) dwErr(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "tidak ditemukan", http.StatusNotFound)
		return true
	}
	s.Log.Error("dicomweb", "error", err)
	http.Error(w, "kesalahan server", http.StatusInternalServerError)
	return true
}

// studyAttrs menyusun atribut tingkat studi dari gambar pertama + hitungan.
func (s *Server) studyAttrs(r *http.Request, b *studyBundle) (dicomJSON, error) {
	if len(b.Instances) == 0 {
		return nil, store.ErrNotFound
	}
	m, err := s.instanceMeta(r, b.Study, b.Instances[0])
	if err != nil {
		return nil, err
	}
	out := pick(m, "00080020", "00080030", "00080050", "00080090", "00100010", "00100020", "00100030",
		"00100040", "0020000D", "00200010", "00081030")
	series := map[string]bool{}
	mods := map[string]bool{}
	for _, in := range b.Instances {
		series[in.SeriesUID] = true
	}
	if b.Study.Modalitas != "" {
		mods[b.Study.Modalitas] = true
	}
	var modList []any
	for k := range mods {
		modList = append(modList, k)
	}
	out["00080061"] = attr("CS", modList...)
	out["00201206"] = attr("IS", len(series))
	out["00201208"] = attr("IS", len(b.Instances))
	return out, nil
}

func (s *Server) qidoStudies(w http.ResponseWriter, r *http.Request, se *session) {
	q := r.URL.Query()
	var studies []*store.Study
	switch {
	case q.Get("StudyInstanceUID") != "":
		for _, uid := range strings.Split(q.Get("StudyInstanceUID"), ",") {
			st, err := s.Core.Store.StudyByUID(r.Context(), s.Core.Store.Pool, strings.TrimSpace(uid))
			if err == nil {
				studies = append(studies, st)
			} else if !errors.Is(err, store.ErrNotFound) {
				s.dwErr(w, err)
				return
			}
		}
	case q.Get("PatientID") != "" || q.Get("00100020") != "":
		pid := q.Get("PatientID")
		if pid == "" {
			pid = q.Get("00100020")
		}
		var err error
		if studies, err = s.Core.Store.StudiesPasien(r.Context(), pid); s.dwErr(w, err) {
			return
		}
	default:
		// sengaja tidak mendukung "tampilkan semua studi" demi privasi pasien
		writeDicomJSON(w, []any{})
		return
	}
	out := []any{}
	for _, st := range studies {
		ins, err := s.Core.Store.Instances(r.Context(), st.ID)
		if s.dwErr(w, err) {
			return
		}
		a, err := s.studyAttrs(r, &studyBundle{st, ins})
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if s.dwErr(w, err) {
			return
		}
		out = append(out, a)
	}
	writeDicomJSON(w, out)
}

func (s *Server) qidoSeries(w http.ResponseWriter, r *http.Request, se *session) {
	b, err := s.loadStudy(r, r.PathValue("study"))
	if s.dwErr(w, err) {
		return
	}
	type agg struct {
		first dicomJSON
		n     int
	}
	order := []string{}
	m := map[string]*agg{}
	for _, in := range b.Instances {
		a, ok := m[in.SeriesUID]
		if !ok {
			meta, err := s.instanceMeta(r, b.Study, in)
			if s.dwErr(w, err) {
				return
			}
			a = &agg{first: meta}
			m[in.SeriesUID] = a
			order = append(order, in.SeriesUID)
		}
		a.n++
	}
	out := []any{}
	for _, uid := range order {
		a := m[uid]
		row := pick(a.first, "0020000D", "0020000E", "00080060", "00200011", "0008103E", "00080021", "00080031")
		row["00201209"] = attr("IS", a.n)
		out = append(out, row)
	}
	writeDicomJSON(w, out)
}

func (s *Server) seriesInstances(r *http.Request, b *studyBundle, series string) []*store.Instance {
	var out []*store.Instance
	for _, in := range b.Instances {
		if series == "" || in.SeriesUID == series {
			out = append(out, in)
		}
	}
	return out
}

func (s *Server) qidoInstances(w http.ResponseWriter, r *http.Request, se *session) {
	b, err := s.loadStudy(r, r.PathValue("study"))
	if s.dwErr(w, err) {
		return
	}
	out := []any{}
	for _, in := range s.seriesInstances(r, b, r.PathValue("series")) {
		meta, err := s.instanceMeta(r, b.Study, in)
		if s.dwErr(w, err) {
			return
		}
		out = append(out, pick(meta, "0020000D", "0020000E", "00080016", "00080018", "00200013", "00280010", "00280011", "00280008"))
	}
	writeDicomJSON(w, out)
}

// wadoMetadata: metadata lengkap (tanpa Pixel Data) setiap gambar, untuk studi atau satu series.
func (s *Server) wadoMetadata(w http.ResponseWriter, r *http.Request, se *session) {
	b, err := s.loadStudy(r, r.PathValue("study"))
	if s.dwErr(w, err) {
		return
	}
	out := []any{}
	for _, in := range s.seriesInstances(r, b, r.PathValue("series")) {
		meta, err := s.instanceMeta(r, b.Study, in)
		if s.dwErr(w, err) {
			return
		}
		out = append(out, meta)
	}
	if len(out) == 0 {
		http.Error(w, "tidak ditemukan", http.StatusNotFound)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "BUKA_VIEWER", b.Study.Accession, b.Study.StudyUID)
	writeDicomJSON(w, out)
}

// instanceFile mencari file gambar dan memastikan UID studi/series cocok.
func (s *Server) instanceFile(r *http.Request, studyUID, seriesUID, sop string) (string, error) {
	in, err := s.Core.Store.InstanceBySOP(r.Context(), sop)
	if err != nil {
		return "", err
	}
	st, err := s.Core.Store.StudyByID(r.Context(), s.Core.Store.Pool, in.StudyID)
	if err != nil {
		return "", err
	}
	if (studyUID != "" && st.StudyUID != studyUID) || (seriesUID != "" && in.SeriesUID != seriesUID) {
		return "", store.ErrNotFound
	}
	return s.studyPath(st, in.File), nil
}

func (s *Server) wadoURI(w http.ResponseWriter, r *http.Request, se *session) {
	q := r.URL.Query()
	if q.Get("requestType") != "WADO" || q.Get("objectUID") == "" {
		http.Error(w, "requestType=WADO dan objectUID wajib", http.StatusBadRequest)
		return
	}
	if ct := q.Get("contentType"); ct != "" && ct != "application/dicom" {
		http.Error(w, "hanya contentType=application/dicom", http.StatusNotAcceptable)
		return
	}
	path, err := s.instanceFile(r, q.Get("studyUID"), q.Get("seriesUID"), q.Get("objectUID"))
	if s.dwErr(w, err) {
		return
	}
	w.Header().Set("Content-Type", "application/dicom")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, path)
}

func (s *Server) wadoInstance(w http.ResponseWriter, r *http.Request, se *session) {
	path, err := s.instanceFile(r, r.PathValue("study"), r.PathValue("series"), r.PathValue("sop"))
	if s.dwErr(w, err) {
		return
	}
	f, err := os.Open(path)
	if s.dwErr(w, err) {
		return
	}
	defer f.Close()
	rb := make([]byte, 12)
	_, _ = rand.Read(rb)
	boundary := "bridge-" + hex.EncodeToString(rb)
	w.Header().Set("Content-Type", `multipart/related; type="application/dicom"; boundary=`+boundary)
	fmt.Fprintf(w, "--%s\r\nContent-Type: application/dicom\r\nContent-Location: %s\r\n\r\n", boundary, filepath.Base(path))
	_, _ = io.Copy(w, f)
	fmt.Fprintf(w, "\r\n--%s--\r\n", boundary)
}

// registerDicomWeb memasang route DICOMweb ke mux.
func (s *Server) registerDicomWeb(mux *http.ServeMux) {
	mux.Handle("GET /dicomweb/studies", s.ui(s.qidoStudies))
	mux.Handle("GET /dicomweb/studies/{study}/series", s.ui(s.qidoSeries))
	mux.Handle("GET /dicomweb/studies/{study}/instances", s.ui(s.qidoInstances))
	mux.Handle("GET /dicomweb/studies/{study}/series/{series}/instances", s.ui(s.qidoInstances))
	mux.Handle("GET /dicomweb/studies/{study}/metadata", s.ui(s.wadoMetadata))
	mux.Handle("GET /dicomweb/studies/{study}/series/{series}/metadata", s.ui(s.wadoMetadata))
	mux.Handle("GET /dicomweb/studies/{study}/series/{series}/instances/{sop}", s.ui(s.wadoInstance))
	mux.Handle("GET /dicomweb/wado", s.ui(s.wadoURI))
}
