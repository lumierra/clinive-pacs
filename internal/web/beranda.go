package web

import (
	"fmt"
	"math"
	"net/http"
	"time"

	"bridge-radiologi/internal/store"
)

// Dashboard (halaman pertama setelah login): rekap singkat pelayanan radiologi.

type periode struct {
	Kode, Label string
	Dari        time.Time
	Sampai      time.Time // eksklusif
}

func (s *Server) periodeDashboard(kode string) periode {
	loc := s.Core.Cfg.Location
	now := time.Now().In(loc)
	hari := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	besok := hari.AddDate(0, 0, 1)
	switch kode {
	case "7":
		return periode{"7", "7 hari terakhir", hari.AddDate(0, 0, -6), besok}
	case "bulan":
		return periode{"bulan", "Bulan " + bulanID(now.Month()) + " " + fmt.Sprint(now.Year()),
			time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc), besok}
	}
	return periode{"hari", "Hari ini, " + tglID(hari), hari, besok}
}

var namaBulan = [...]string{"Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli", "Agustus", "September", "Oktober", "November", "Desember"}

func bulanID(m time.Month) string { return namaBulan[m-1] }
func tglID(t time.Time) string    { return fmt.Sprintf("%d %s %d", t.Day(), bulanID(t.Month()), t.Year()) }

// batang: satu batang grafik harian (persen tinggi terhadap hari tersibuk).
type batang struct {
	Label, Tgl                               string
	Total, Selesai, Proses, Batal            int
	TinggiSelesai, TinggiProses, TinggiBatal float64
	HariIni                                  bool
}

type barisBar struct {
	Nama, Sub string
	Jumlah    int
	Persen    float64
}

func (s *Server) beranda(w http.ResponseWriter, r *http.Request, se *session) {
	ctx := r.Context()
	loc := s.Core.Cfg.Location
	p := s.periodeDashboard(r.URL.Query().Get("p"))
	data := s.pageData(r, se, "beranda")
	data["P"] = p
	data["Periodes"] = []periode{{Kode: "hari", Label: "Hari ini"}, {Kode: "7", Label: "7 hari"}, {Kode: "bulan", Label: "Bulan ini"}}

	rk, err := s.Core.Store.Ringkasan(ctx, p.Dari, p.Sampai)
	if err != nil {
		s.fail(w, err)
		return
	}
	data["R"] = rk

	// grafik 14 hari terakhir (selalu, apa pun periodenya)
	akhir := s.periodeDashboard("hari").Sampai
	harian, err := s.Core.Store.Harian(ctx, akhir.AddDate(0, 0, -14), akhir, loc)
	if err != nil {
		s.fail(w, err)
		return
	}
	maks := 1
	for _, h := range harian {
		maks = max(maks, h.Order)
	}
	var bars []batang
	for i, h := range harian {
		lain := h.Order - h.Selesai - h.Batal
		bars = append(bars, batang{
			Label: fmt.Sprint(h.Tgl.Day()), Tgl: tglID(h.Tgl), Total: h.Order, Selesai: h.Selesai, Proses: lain, Batal: h.Batal,
			TinggiSelesai: pct(h.Selesai, maks), TinggiProses: pct(lain, maks), TinggiBatal: pct(h.Batal, maks),
			HariIni: i == len(harian)-1,
		})
	}
	data["Bars"], data["BarMaks"] = bars, maks

	mod, err := s.Core.Store.PerModalitas(ctx, p.Dari, p.Sampai)
	if err != nil {
		s.fail(w, err)
		return
	}
	data["Modalitas"] = keBar(mod, 6, func(k store.Kelompok) (string, string) { return k.Kunci, namaModalitas(k.Kunci) })

	per, err := s.Core.Store.PerPemeriksaan(ctx, p.Dari, p.Sampai)
	if err != nil {
		s.fail(w, err)
		return
	}
	data["Pemeriksaan"] = keBar(per, 5, func(k store.Kelompok) (string, string) { return k.Nama, k.Modalitas })

	antri, total, err := s.Core.Store.AntrianTerlama(ctx, 5)
	if err != nil {
		s.fail(w, err)
		return
	}
	data["Antri"], data["AntriTotal"] = antri, total

	if err := s.fillStats(r, data); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, "beranda", "", data)
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return math.Round(float64(a)*1000/float64(b)) / 10
}

func keBar(ks []store.Kelompok, n int, nama func(store.Kelompok) (string, string)) []barisBar {
	maks := 1
	for _, k := range ks {
		maks = max(maks, k.Jumlah)
	}
	var out []barisBar
	for i, k := range ks {
		if i == n {
			break
		}
		a, b := nama(k)
		out = append(out, barisBar{Nama: a, Sub: b, Jumlah: k.Jumlah, Persen: pct(k.Jumlah, maks)})
	}
	return out
}

func namaModalitas(m string) string {
	switch m {
	case "DX", "CR":
		return "Rontgen (X-ray)"
	case "CT":
		return "CT Scan"
	case "US":
		return "USG"
	case "MG":
		return "Mammografi"
	case "MR":
		return "MRI"
	case "RF":
		return "Fluoroskopi"
	}
	return m
}

// menit → "1 j 25 m" / "45 m" / "—"
func lamaMenit(v *float64) string {
	if v == nil {
		return "—"
	}
	m := int(math.Round(*v))
	switch {
	case m < 0:
		return "—"
	case m < 60:
		return fmt.Sprintf("%d m", m)
	case m < 60*24:
		return fmt.Sprintf("%d j %d m", m/60, m%60)
	}
	return fmt.Sprintf("%d h %d j", m/(60*24), m%(60*24)/60)
}

// persen a dari b → "87%" / "—"
func persenDari(a, b int) string {
	if b == 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", float64(a)*100/float64(b))
}
