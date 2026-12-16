package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/dcmtk"
	"bridge-radiologi/internal/store"
)

// Nama tag worklist dalam bahasa sehari-hari, untuk pratinjau.
var namaTagWL = map[string][2]string{
	"(0008,0005)": {"Character set", "Specific Character Set"},
	"(0008,0050)": {"Accession number", "Accession Number"},
	"(0008,0090)": {"Dokter pengirim", "Referring Physician"},
	"(0010,0010)": {"Nama pasien", "Patient Name"},
	"(0010,0020)": {"No RM", "Patient ID"},
	"(0010,0030)": {"Tanggal lahir", "Patient Birth Date"},
	"(0010,0040)": {"Jenis kelamin", "Patient Sex"},
	"(0020,000d)": {"Study UID", "Study Instance UID"},
	"(0032,1060)": {"Pemeriksaan", "Requested Procedure Description"},
	"(0038,0010)": {"No registrasi", "Admission ID"},
	"(0008,0060)": {"Modalitas", "Modality"},
	"(0040,0001)": {"AE alat tujuan", "Scheduled Station AE Title"},
	"(0040,0002)": {"Tanggal jadwal", "Scheduled Start Date"},
	"(0040,0003)": {"Jam jadwal", "Scheduled Start Time"},
	"(0040,0006)": {"Radiografer", "Performing Physician"},
	"(0040,0007)": {"Langkah pemeriksaan", "Step Description"},
	"(0040,0009)": {"ID langkah", "Scheduled Procedure Step ID"},
	"(0040,1001)": {"ID pemeriksaan", "Requested Procedure ID"},
}

func bacaFormWorklist(r *http.Request) core.FormatWorklist {
	digit, _ := strconv.Atoi(r.PostFormValue("acc_digit"))
	f := core.FormatWorklist{
		AccPrefix:  r.PostFormValue("acc_prefix"),
		AccTanggal: r.PostFormValue("acc_tanggal"),
		AccDigit:   digit,
		NamaBesar:  r.PostFormValue("nama_besar") == "1",
		NoRM:       r.PostFormValue("no_rm"),
		Deskripsi:  r.PostFormValue("deskripsi"),
		Dokter:     r.PostFormValue("dokter") == "1",
		CharSet:    r.PostFormValue("charset"),
		Modalitas:  map[string]string{},
	}
	_ = r.ParseForm()
	for k, v := range r.PostForm {
		if m, ok := strings.CutPrefix(k, "mod_"); ok && len(v) > 0 {
			f.Modalitas[m] = v[0]
		}
	}
	return f
}

// modalitasKatalog: modalitas yang dipakai pemeriksaan aktif, berurutan.
func (s *Server) modalitasKatalog() []string {
	ada := map[string]bool{}
	var out []string
	for _, p := range s.Core.KatalogAktif() {
		if !ada[p.Modalitas] {
			ada[p.Modalitas] = true
			out = append(out, p.Modalitas)
		}
	}
	return out
}

func (s *Server) pengaturanWorklist(w http.ResponseWriter, r *http.Request, se *session) {
	menunggu, err := s.Core.Store.OrdersMenunggu(r.Context(), "")
	if err != nil {
		s.fail(w, err)
		return
	}
	f := s.Core.Format()
	fj, _ := json.Marshal(f)
	bj, _ := json.Marshal(core.FormatBawaan())
	data := s.pengaturanData(r, se, "worklist")
	data["F"] = f
	data["FJSON"] = string(fj)
	data["BawaanJSON"] = string(bj)
	data["Menunggu"] = len(menunggu)
	data["ModKatalog"] = s.modalitasKatalog()
	mj, _ := json.Marshal(s.modalitasKatalog())
	data["ModJSON"] = string(mj)
	data["Modalitas"] = daftarModalitasDICOM
	data["ContohAcc"] = f.FormatAcc().Contoh(time.Now().In(s.Core.Cfg.Location), 1)
	data["JmlAlias"] = len(f.Modalitas)
	data["UbahDariBawaan"] = string(fj) != string(bj)
	s.render(w, "pengaturan_worklist", "", data)
}

func (s *Server) worklistSimpan(w http.ResponseWriter, r *http.Request, se *session) {
	f := bacaFormWorklist(r)
	if err := f.Rapikan(); err != nil {
		galat(w, err.Error())
		return
	}
	lama, _ := json.Marshal(s.Core.Format())
	n, err := s.Core.SimpanFormatWorklist(r.Context(), f, se.User)
	if err != nil {
		s.fail(w, err)
		return
	}
	baru, _ := json.Marshal(f)
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "WORKLIST_FORMAT", "", string(lama)+" → "+string(baru))
	sukses(w, "Format worklist disimpan. "+strconv.Itoa(n)+" order menunggu ditulis ulang ke worklist alat.")
}

func (s *Server) worklistBawaan(w http.ResponseWriter, r *http.Request, se *session) {
	if err := s.Core.Store.HapusPengaturan(r.Context(), core.KunciFormatWorklist); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Core.MuatFormatWorklist(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	n, err := s.Core.TulisUlangWorklist(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "WORKLIST_FORMAT", "", "kembali ke bawaan")
	sukses(w, "Format worklist kembali ke bawaan. "+strconv.Itoa(n)+" order menunggu ditulis ulang.")
}

// worklistPratinjau: isi worklist untuk pasien contoh memakai format di form (belum disimpan).
func (s *Server) worklistPratinjau(w http.ResponseWriter, r *http.Request, se *session) {
	f := bacaFormWorklist(r)
	if err := f.Rapikan(); err != nil {
		galat(w, err.Error())
		return
	}
	loc := s.Core.Cfg.Location
	now := time.Now().In(loc)
	lahir := time.Date(1985, 3, 12, 0, 0, 0, 0, loc)
	o := &store.Order{NoRM: "0-12-34-56", Nama: "Teuku Ahmad Fauzi", TglLahir: &lahir, JK: "M",
		PemeriksaanKode: "THORAX_PA", PemeriksaanNama: "Thorax PA", Modalitas: "DX",
		DokterPengirim: "dr. Rina, Sp.P", NoRegistrasi: "RJ-0042", Jadwal: now, StudyUID: "2.25.(dibuat otomatis per order)"}
	if mod := r.PostFormValue("contoh_mod"); mod != "" {
		for _, p := range s.Core.KatalogAktif() {
			if p.Modalitas == mod {
				o.PemeriksaanKode, o.PemeriksaanNama, o.Modalitas, o.StationAE = p.Kode, p.Nama, p.Modalitas, p.StationAE
				break
			}
		}
	} else if ps := s.Core.KatalogAktif(); len(ps) > 0 {
		o.PemeriksaanKode, o.PemeriksaanNama, o.Modalitas, o.StationAE = ps[0].Kode, ps[0].Nama, ps[0].Modalitas, ps[0].StationAE
	}
	o.Accession = f.FormatAcc().Contoh(now, 1)
	b := core.FormatBawaan()
	ob := *o
	ob.Accession = b.FormatAcc().Contoh(now, 1)
	bawaan := map[string]string{}
	for _, t := range dcmtk.WorklistTags(s.Core.WorklistItemDengan(&ob, b)) {
		bawaan[t.Tag] = t.Nilai
	}
	type baris struct {
		Tag, VR, Nama, NamaDICOM, Nilai string
		Level                           int
		Berubah                         bool
	}
	var out []baris
	for _, t := range dcmtk.WorklistTags(s.Core.WorklistItemDengan(o, f)) {
		n := namaTagWL[t.Tag]
		out = append(out, baris{t.Tag, t.VR, n[0], n[1], t.Nilai, t.Level, t.Nilai != bawaan[t.Tag]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": out, "accession": o.Accession, "pemeriksaan": o.PemeriksaanNama})
}
