package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/store"
)

// Pengaturan › Pencocokan Gambar: aturan mencocokkan gambar ke order lewat No RM.

func bacaFormCocok(r *http.Request) core.Pencocokan {
	j, _ := strconv.Atoi(r.PostFormValue("jendela_jam"))
	return core.Pencocokan{
		Aktif:        r.PostFormValue("aktif") == "1",
		JendelaJam:   j,
		CekModalitas: r.PostFormValue("cek_modalitas") == "1",
		NolDepan:     r.PostFormValue("abaikan_nol_depan") == "1",
	}
}

func (s *Server) pengaturanCocok(w http.ResponseWriter, r *http.Request, se *session) {
	ctx := r.Context()
	nyasar, err := s.Core.Store.StudiesNyasar(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	sejak := time.Now().AddDate(0, 0, -30)
	otomatis, err := s.Core.Store.HitungAudit(ctx, "COCOK_OTOMATIS_RM", sejak)
	if err != nil {
		s.fail(w, err)
		return
	}
	manual, err := s.Core.Store.HitungAudit(ctx, "COCOK_MANUAL", sejak)
	if err != nil {
		s.fail(w, err)
		return
	}
	p := s.Core.AturanPencocokan()
	pj, _ := json.Marshal(p)
	bj, _ := json.Marshal(core.PencocokanBawaan())
	data := s.pengaturanData(r, se, "cocok")
	data["P"] = p
	data["PJSON"] = string(pj)
	data["BawaanJSON"] = string(bj)
	data["Nyasar"] = len(nyasar)
	data["Otomatis"] = otomatis
	data["Manual"] = manual
	data["Modalitas"] = daftarModalitasDICOM
	s.render(w, "pengaturan_cocok", "", data)
}

func (s *Server) cocokSimpan(w http.ResponseWriter, r *http.Request, se *session) {
	p := bacaFormCocok(r)
	if err := p.Rapikan(); err != nil {
		galat(w, err.Error())
		return
	}
	lama, _ := json.Marshal(s.Core.AturanPencocokan())
	if err := s.Core.SimpanPencocokan(r.Context(), p, se.User); err != nil {
		s.fail(w, err)
		return
	}
	baru, _ := json.Marshal(p)
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "PENCOCOKAN_ATURAN", "", string(lama)+" → "+string(baru))
	sukses(w, "Aturan pencocokan disimpan, berlaku untuk gambar berikutnya")
}

func (s *Server) cocokBawaan(w http.ResponseWriter, r *http.Request, se *session) {
	if err := s.Core.Store.HapusPengaturan(r.Context(), core.KunciPencocokan); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Core.MuatPencocokan(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "PENCOCOKAN_ATURAN", "", "kembali ke bawaan")
	sukses(w, "Aturan pencocokan kembali ke bawaan")
}

// cocokSimulasi: apa yang terjadi bila sekarang masuk gambar dengan No RM &
// modalitas ini, memakai aturan di form (belum disimpan). Tidak mengubah data.
func (s *Server) cocokSimulasi(w http.ResponseWriter, r *http.Request, se *session) {
	p := bacaFormCocok(r)
	if err := p.Rapikan(); err != nil {
		galat(w, err.Error())
		return
	}
	rm := strings.TrimSpace(r.PostFormValue("sim_rm"))
	mod := strings.ToUpper(strings.TrimSpace(r.PostFormValue("sim_mod")))
	if rm == "" {
		galat(w, "Isi No RM seperti yang tertulis di gambar/alat")
		return
	}
	type kand struct{ Accession, Nama, NoRM, Pemeriksaan, Modalitas, Jadwal, Status string }
	var list []kand
	hasil, warna := "", ""
	if !p.Aktif {
		hasil, warna = "Pencocokan lewat No RM dimatikan: gambar tanpa Study UID/accession bridge selalu masuk Gambar Nyasar.", "abu"
	} else {
		cands, err := s.Core.Kandidat(r.Context(), p, rm, mod, time.Now())
		if err != nil {
			s.fail(w, err)
			return
		}
		loc := s.Core.Cfg.Location
		for _, o := range cands {
			list = append(list, kand{o.Accession, o.Nama, o.NoRM, o.PemeriksaanNama, o.Modalitas, o.Jadwal.In(loc).Format("02/01/2006 15:04"), o.Status})
		}
		switch len(cands) {
		case 0:
			hasil, warna = fmt.Sprintf("Tidak ada order aktif dengan No RM ini dalam ±%d jam: gambar masuk Gambar Nyasar. Bila order dibuat kemudian, gambar dicocokkan otomatis saat itu.", p.JendelaJam), "amber"
			if p.CekModalitas {
				tanpa := p
				tanpa.CekModalitas = false
				if lain, err := s.Core.Kandidat(r.Context(), tanpa, rm, mod, time.Now()); err == nil && len(lain) > 0 {
					hasil = fmt.Sprintf("No RM cocok dengan %d order, tetapi modalitasnya lain (order %s, gambar %s): gambar masuk Gambar Nyasar.", len(lain), lain[0].Modalitas, mod)
				}
			}
		case 1:
			hasil, warna = "Gambar akan dicocokkan otomatis ke order "+cands[0].Accession+" ("+cands[0].PemeriksaanNama+").", "hijau"
		default:
			hasil, warna = fmt.Sprintf("Ada %d order yang cocok: gambar masuk Gambar Nyasar dan petugas memilih order yang benar.", len(cands)), "amber"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hasil": hasil, "warna": warna, "kandidat": list,
		"norm": core.NormRM(rm, p.NolDepan)})
}
