package web

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bridge-radiologi/internal/store"
	"bridge-radiologi/internal/xlsx"
)

// Laporan: petugas memilih jenis + periode, melihat pratinjau, lalu mengunduh Excel/CSV.

var jenisLaporan = []struct{ Kode, Nama, Ikon, Ket string }{
	{"rincian", "Rincian pemeriksaan", "fa-list", "Satu baris per order: pasien, pemeriksaan, waktu, dokter pembaca, kesan"},
	{"harian", "Rekap harian", "fa-calendar-days", "Jumlah order, selesai, dibaca, batal per tanggal"},
	{"pemeriksaan", "Rekap per pemeriksaan", "fa-x-ray", "Jumlah per jenis pemeriksaan dan modalitas"},
	{"dokter", "Rekap per dokter pembaca", "fa-user-doctor", "Jumlah laporan & waktu baca tiap dokter"},
	{"spm", "Waktu tunggu hasil (SPM)", "fa-stopwatch", "Indikator waktu tunggu hasil thorax foto ≤ 3 jam"},
}

const maksPratinjau = 100

type laporan struct {
	Jenis, Judul, Periode string
	Kolom                 []xlsx.Kolom
	Angka                 map[int]bool // kolom rata kanan
	Baris                 [][]any
	Total                 []any // baris total (opsional)
	Catatan               []string
}

type filterLaporan struct {
	Jenis, Dari, Sampai, Modalitas, Status string
	dari, sampai                           time.Time // sampai eksklusif
}

func (s *Server) bacaFilterLaporan(r *http.Request) (filterLaporan, string) {
	loc := s.Core.Cfg.Location
	q := r.URL.Query()
	f := filterLaporan{Jenis: q.Get("jenis"), Dari: q.Get("dari"), Sampai: q.Get("sampai"),
		Modalitas: q.Get("modalitas"), Status: q.Get("status")}
	ok := false
	for _, j := range jenisLaporan {
		ok = ok || j.Kode == f.Jenis
	}
	if !ok {
		f.Jenis = "rincian"
	}
	now := time.Now().In(loc)
	if f.Dari == "" {
		f.Dari = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc).Format("2006-01-02")
	}
	if f.Sampai == "" {
		f.Sampai = now.Format("2006-01-02")
	}
	d1, e1 := time.ParseInLocation("2006-01-02", f.Dari, loc)
	d2, e2 := time.ParseInLocation("2006-01-02", f.Sampai, loc)
	switch {
	case e1 != nil || e2 != nil:
		return f, "Tanggal tidak valid"
	case d2.Before(d1):
		return f, "Tanggal sampai harus sama atau setelah tanggal dari"
	case d2.Sub(d1) > 366*24*time.Hour:
		return f, "Periode maksimal 1 tahun"
	}
	f.dari, f.sampai = d1, d2.AddDate(0, 0, 1)
	return f, ""
}

func labelStatus(st string) string {
	switch st {
	case "MENUNGGU":
		return "Menunggu"
	case "DIFOTO":
		return "Sedang difoto"
	case "SELESAI":
		return "Selesai"
	case "DIBATALKAN":
		return "Dibatalkan"
	}
	return st
}

func menitBulat(v *float64) any {
	if v == nil || *v < 0 {
		return nil
	}
	return math.Round(*v*10) / 10
}

func (s *Server) susunLaporan(r *http.Request, f filterLaporan) (*laporan, error) {
	ctx := r.Context()
	loc := s.Core.Cfg.Location
	jam := func(t *time.Time) any {
		if t == nil {
			return nil
		}
		return t.In(loc).Format("02/01/2006 15:04")
	}
	L := &laporan{Jenis: f.Jenis, Angka: map[int]bool{},
		Periode: tglID(f.dari) + " s/d " + tglID(f.sampai.AddDate(0, 0, -1))}
	for _, j := range jenisLaporan {
		if j.Kode == f.Jenis {
			L.Judul = j.Nama
		}
	}
	kolom := func(nama ...string) {
		for _, n := range nama {
			L.Kolom = append(L.Kolom, xlsx.Kolom{Nama: n})
		}
	}
	angka := func(idx ...int) {
		for _, i := range idx {
			L.Angka[i] = true
		}
	}
	catatanTunggu := "Waktu tunggu hasil = mulai difoto (laporan MPPS alat; bila alat tidak lapor, saat gambar pertama diterima) s/d ekspertise awal difinalkan. Definisi hitung ini usulan, belum dikonfirmasi unit."

	switch f.Jenis {
	case "rincian":
		rows, err := s.Core.Store.RincianOrder(ctx, store.RincianFilter{Dari: f.dari, Sampai: f.sampai, Modalitas: f.Modalitas, Status: f.Status})
		if err != nil {
			return nil, err
		}
		kolom("No", "Tanggal", "Jam Order", "Accession", "No RM", "Nama Pasien", "JK", "Tgl Lahir", "Umur (th)", "No Registrasi",
			"Pemeriksaan", "Modalitas", "Dokter Pengirim", "Sumber", "Status", "Mulai Difoto", "Gambar Diterima", "Jml Gambar",
			"Ekspertise Final", "Dokter Pembaca", "Tunggu Hasil (menit)", "Hasil ≤ 3 Jam", "Kesan")
		L.Kolom[22].Lebar = 60
		angka(0, 8, 17, 20)
		for i, o := range rows {
			jad := o.Jadwal.In(loc)
			var lahir, umur, jml, tepat any
			if o.TglLahir != nil {
				lahir = o.TglLahir.Format("02/01/2006")
				u := jad.Year() - o.TglLahir.Year()
				if jad.YearDay() < o.TglLahir.YearDay() {
					u--
				}
				umur = u
			}
			if o.JmlGambar != nil {
				jml = *o.JmlGambar
			}
			if o.Tunggu != nil {
				tepat = map[bool]string{true: "Ya", false: "Tidak"}[*o.Tunggu <= 180]
			}
			L.Baris = append(L.Baris, []any{i + 1, jad.Format("02/01/2006"), jad.Format("15:04"), o.Accession, o.NoRM, o.Nama,
				map[string]string{"M": "L", "F": "P", "O": "Lain"}[o.JK], lahir, umur, o.NoRegistrasi, o.PemeriksaanNama, o.Modalitas,
				o.DokterPengirim, o.Sumber, labelStatus(o.Status), jam(o.FotoAt), jam(o.GambarAt), jml, jam(o.FinalAt), o.DokterNama,
				menitBulat(o.Tunggu), tepat, strings.Join(strings.Fields(o.Kesan), " ")})
		}
		L.Catatan = append(L.Catatan, catatanTunggu)

	case "harian":
		hs, err := s.Core.Store.Harian(ctx, f.dari, f.sampai, loc)
		if err != nil {
			return nil, err
		}
		kolom("Tanggal", "Order", "Selesai", "Sudah Dibaca", "Dibatalkan", "Masih Proses", "Median Tunggu Hasil (menit)")
		angka(1, 2, 3, 4, 5, 6)
		var t [5]int
		for _, h := range hs {
			L.Baris = append(L.Baris, []any{h.Tgl.Format("02/01/2006"), h.Order, h.Selesai, h.Dibaca, h.Batal, h.Proses, menitBulat(h.TungguMedian)})
			for i, v := range []int{h.Order, h.Selesai, h.Dibaca, h.Batal, h.Proses} {
				t[i] += v
			}
		}
		L.Total = []any{"TOTAL", t[0], t[1], t[2], t[3], t[4], nil}

	case "pemeriksaan":
		ks, err := s.Core.Store.PerPemeriksaan(ctx, f.dari, f.sampai)
		if err != nil {
			return nil, err
		}
		kolom("No", "Pemeriksaan", "Modalitas", "Jumlah Order", "Selesai", "Sudah Dibaca", "Dibatalkan", "Hasil ≤ 3 Jam", "Median Tunggu Hasil (menit)")
		angka(0, 3, 4, 5, 6, 7, 8)
		var t [5]int
		for i, k := range ks {
			L.Baris = append(L.Baris, []any{i + 1, k.Nama, k.Modalitas, k.Jumlah, k.Selesai, k.Dibaca, k.Batal, k.Tepat, menitBulat(k.MedianMenit)})
			for j, v := range []int{k.Jumlah, k.Selesai, k.Dibaca, k.Batal, k.Tepat} {
				t[j] += v
			}
		}
		L.Total = []any{nil, "TOTAL", nil, t[0], t[1], t[2], t[3], t[4], nil}
		L.Catatan = append(L.Catatan, catatanTunggu)

	case "dokter":
		ks, err := s.Core.Store.PerDokter(ctx, f.dari, f.sampai)
		if err != nil {
			return nil, err
		}
		kolom("No", "Dokter Pembaca", "Username", "Jumlah Laporan", "Hasil ≤ 3 Jam", "Median Waktu Baca (menit)")
		angka(0, 3, 4, 5)
		var t [2]int
		for i, k := range ks {
			L.Baris = append(L.Baris, []any{i + 1, k.Nama, k.Kunci, k.Jumlah, k.Tepat, menitBulat(k.MedianMenit)})
			t[0] += k.Jumlah
			t[1] += k.Tepat
		}
		L.Total = []any{nil, "TOTAL", nil, t[0], t[1], nil}
		L.Catatan = append(L.Catatan, "Dihitung dari laporan awal (bukan addendum) untuk order dalam periode. Waktu baca = gambar pertama diterima s/d laporan difinalkan.")

	case "spm":
		rk, err := s.Core.Store.Ringkasan(ctx, f.dari, f.sampai)
		if err != nil {
			return nil, err
		}
		kolom("Indikator", "Pasien Dihitung", "Total Waktu Tunggu (menit)", "Rata-rata (menit)", "Standar", "Capaian", "Pasien ≤ 3 Jam", "% ≤ 3 Jam")
		L.Kolom[0].Lebar = 48
		angka(1, 2, 3, 6)
		baris := func(nama string, n, tepat int, total float64, rata *float64) {
			capai := "Belum ada data"
			if rata != nil {
				capai = map[bool]string{true: "Memenuhi", false: "Belum memenuhi"}[*rata <= 180]
			}
			L.Baris = append(L.Baris, []any{nama, n, math.Round(total*10) / 10, menitBulat(rata), "≤ 180 menit (3 jam)", capai, tepat, persenDari(tepat, n)})
		}
		baris("Waktu tunggu hasil pelayanan thorax foto", rk.ThoraxDihitung, rk.ThoraxTepat, rk.ThoraxTotalMenit, rk.ThoraxRata)
		baris("Waktu tunggu hasil, semua pemeriksaan (pembanding)", rk.TungguDihitung, rk.TungguTepat, rk.TungguTotalMenit, rk.TungguRata)
		L.Catatan = append(L.Catatan,
			"Rumus SPM: jumlah kumulatif waktu tunggu hasil ÷ jumlah pasien yang difoto (dan sudah ada ekspertise final). Standar ≤ 3 jam.",
			"Pemeriksaan thorax dikenali dari nama pemeriksaan yang memuat kata \"thorax\"/\"toraks\".",
			catatanTunggu)
	}
	return L, nil
}

func (s *Server) laporanPage(w http.ResponseWriter, r *http.Request, se *session) {
	f, pesan := s.bacaFilterLaporan(r)
	data := s.pageData(r, se, "laporan")
	data["F"], data["Jenis"], data["Galat"] = f, jenisLaporan, pesan
	data["Modalitas"] = s.daftarModalitas()
	if pesan == "" {
		L, err := s.susunLaporan(r, f)
		if err != nil {
			s.fail(w, err)
			return
		}
		data["L"] = L
		pratinjau := L.Baris
		if len(pratinjau) > maksPratinjau {
			pratinjau = pratinjau[:maksPratinjau]
		}
		data["Pratinjau"] = pratinjau
		rk, err := s.Core.Store.Ringkasan(r.Context(), f.dari, f.sampai)
		if err != nil {
			s.fail(w, err)
			return
		}
		data["R"] = rk
	}
	s.render(w, "laporan", "", data)
}

func (s *Server) daftarModalitas() []string {
	ada := map[string]bool{}
	var out []string
	for _, k := range s.Core.Cfg.KatalogList {
		if !ada[k.Modalitas] {
			ada[k.Modalitas] = true
			out = append(out, k.Modalitas)
		}
	}
	return out
}

func (s *Server) laporanUnduh(w http.ResponseWriter, r *http.Request, se *session) {
	f, pesan := s.bacaFilterLaporan(r)
	if pesan != "" {
		http.Error(w, pesan, http.StatusBadRequest)
		return
	}
	L, err := s.susunLaporan(r, f)
	if err != nil {
		s.fail(w, err)
		return
	}
	baris := L.Baris
	if L.Total != nil {
		baris = append(append([][]any{}, baris...), L.Total)
	}
	nama := fmt.Sprintf("laporan-radiologi-%s-%s_sd_%s", f.Jenis, f.Dari, f.Sampai)
	format := r.URL.Query().Get("format")
	var buf bytes.Buffer
	switch format {
	case "csv":
		buf.WriteString("\uFEFF") // BOM: Excel membaca UTF-8 dengan benar
		cw := csv.NewWriter(&buf)
		cw.Comma = ';' // Excel berbahasa Indonesia memakai ; sebagai pemisah
		var hdr []string
		for _, k := range L.Kolom {
			hdr = append(hdr, k.Nama)
		}
		_ = cw.Write(hdr)
		for _, b := range baris {
			rec := make([]string, len(b))
			for i, v := range b {
				rec[i] = selCSV(v)
			}
			_ = cw.Write(rec)
		}
		cw.Flush()
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		nama += ".csv"
	default:
		format = "xlsx"
		judul := fmt.Sprintf("%s — %s · %s", L.Judul, s.Core.Cfg.RSNama, L.Periode)
		if err := xlsx.Tulis(&buf, L.Judul, judul, L.Kolom, baris); err != nil {
			s.fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		nama += ".xlsx"
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "LAPORAN_UNDUH", f.Jenis,
		fmt.Sprintf("%s s/d %s · %s · %d baris", f.Dari, f.Sampai, format, len(L.Baris)))
	w.Header().Set("Content-Disposition", `attachment; filename="`+nama+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

// selCSV: angka desimal pakai koma (format Indonesia); teks yang diawali = + - @ diberi ' supaya
// tidak dijalankan sebagai rumus oleh Excel (CSV injection).
func selCSV(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case float64:
		return strings.Replace(fmt.Sprintf("%.1f", x), ".", ",", 1)
	case string:
		if x != "" && strings.ContainsRune("=+-@\t\r", rune(x[0])) {
			return "'" + x
		}
		return x
	}
	return fmt.Sprint(v)
}

// qsLaporan: query string filter yang sama untuk tombol unduh.
func qsLaporan(f filterLaporan, format string) string {
	v := url.Values{"jenis": {f.Jenis}, "dari": {f.Dari}, "sampai": {f.Sampai}, "format": {format}}
	if f.Modalitas != "" {
		v.Set("modalitas", f.Modalitas)
	}
	if f.Status != "" {
		v.Set("status", f.Status)
	}
	return v.Encode()
}
