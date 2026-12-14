package web

import (
	"bytes"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bridge-radiologi/internal/config"
	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/store"
	"bridge-radiologi/internal/xlsx"
)

// TestRenderSemuaHalaman memastikan setiap halaman & blok htmx bisa di-render tanpa error.
func TestRenderSemuaHalaman(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Jakarta")
	cfg := &config.Config{Location: loc, AETitle: "BRIDGE", StorePort: 11112, WorklistPort: 11113,
		KatalogList: []config.Pemeriksaan{{Kode: "THORAX_PA", Nama: "Thorax PA", Modalitas: "DX"}}}
	var logs bytes.Buffer
	s, err := New(&core.Core{Cfg: cfg}, nil, slog.New(slog.NewTextHandler(io.MultiWriter(&logs), nil)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m95, m200 := 95.0, 200.0
	id := "SIMRS-1"
	o := &store.Order{Accession: "RAD2612110001", NoRM: "001", Nama: "Budi", Status: "MENUNGGU", Jadwal: now,
		CreatedAt: now, SimrsOrderID: &id, PemeriksaanNama: "Thorax PA", Modalitas: "DX"}
	st := &store.Study{ID: 1, Status: "NYASAR", Alasan: "x", ReceivedAt: now}
	base := map[string]any{"User": "admin", "CSRF": "tok", "Aktif": "order", "Cfg": cfg, "Menu": menuUtama, "Temas": daftarTema,
		"T": normalisasiTampilan([]byte(`{"tema":"laut","menu":"samping"}`)), "TemaCSS": temaCSS, "Nama": "Admin", "Role": "ADMIN",
		"Flash": map[string]string{"Kind": "ok", "Msg": "halo"}}
	with := func(kv ...any) map[string]any {
		m := map[string]any{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	cases := []struct {
		page, block, want string
		data              map[string]any
	}{
		{"login", "", "Masuk", map[string]any{"Error": "salah"}},
		{"beranda", "", "Antrian baca terlama", with("P", periode{Kode: "hari", Label: "Hari ini"}, "Periodes", []periode{{Kode: "hari", Label: "Hari ini"}},
			"R", store.Ringkasan{Order: 5, TungguDihitung: 4, TungguTepat: 3, TungguMedian: &m95, ThoraxRata: &m200, ThoraxDihitung: 2},
			"Bars", []batang{{Label: "1", Total: 4, Selesai: 3, Proses: 1, TinggiSelesai: 75, TinggiProses: 25, HariIni: true}, {Label: "2"}},
			"Modalitas", []barisBar{{Nama: "DX", Sub: "Rontgen", Jumlah: 4, Persen: 100}}, "Pemeriksaan", []barisBar(nil),
			"Antri", []store.AntriBaca{{Accession: "A1", Nama: "Budi", GambarAt: now.Add(-4 * time.Hour)}}, "AntriTotal", 1, "Stats", store.Stats{Nyasar: 1})},
		{"beranda", "", "Belum memenuhi", with("P", periode{Kode: "7"}, "R", store.Ringkasan{ThoraxRata: &m200}, "Stats", store.Stats{})},
		{"laporan", "", "Unduh Excel", with("F", filterLaporan{Jenis: "rincian", Dari: "2026-12-01", Sampai: "2026-12-12"}, "Jenis", jenisLaporan,
			"Modalitas", []string{"DX"}, "R", store.Ringkasan{},
			"L", &laporan{Judul: "Rincian", Periode: "x", Kolom: []xlsx.Kolom{{Nama: "No"}, {Nama: "Nama"}, {Nama: "Menit"}}, Angka: map[int]bool{0: true, 2: true},
				Baris: [][]any{{1, "<b>x</b>", 12.5}}, Total: []any{nil, "TOTAL", nil}, Catatan: []string{"usulan"}},
			"Pratinjau", [][]any{{1, "<b>x</b>", 12.5}})},
		{"laporan", "", "Periode maksimal", with("F", filterLaporan{Jenis: "spm"}, "Jenis", jenisLaporan, "Galat", "Periode maksimal 1 tahun")},

		{"orders", "", "RAD2612110001", with("Orders", []*store.Order{o}, "Katalog", cfg.KatalogList, "Stats", store.Stats{Nyasar: 2, WebhookAntre: 1})},
		{"orders", "orders_table", "Belum ada order", with()},
		{"orders", "stats", "Gambar nyasar", with("Stats", store.Stats{})},
		{"orders", "form_error", "no_rm", map[string]any{"Errors": core.ValidationError{"no_rm": "wajib"}}},
		{"order", "", "Batalkan order", with("O", o, "Files", []fileRef(nil))},
		{"order", "", "Gambar (1)", with("O", o, "Files", []fileRef{{Study: st, Instance: &store.Instance{ID: 3, Preview: "a.jpg"}}})},
		{"nyasar", "", "Cocokkan ke order", with("Rows", []nyasarRow{{S: st, Instances: []*store.Instance{{ID: 9, Preview: "a.jpg"}}}})},
		{"nyasar", "nyasar_pilihan", "Pilih", with("Orders", []*store.Order{o}, "StudyID", "1")},
		{"baca_list", "", "Antrian Baca", with("Rows", []*store.BacaRow{{Order: o, EksStatus: "DRAFT", DraftOleh: "dr. A"}})},
		{"baca_list", "baca_rows", "Tidak ada antrian", with()},
		{"baca", "", "Finalkan", with("B", &bacaCtx{O: o}, "BolehEdit", true, "Role", "DOKTER", "Isi", store.EksInput{Temuan: "<b>x</b>"},
			"Template", config.Pemeriksaan{TemplateKesan: "Normal 'thorax'"}, "Viewer", "http://v/viewer?StudyInstanceUIDs=1")},
		{"baca", "", "Hanya dokter radiologi", with("B", &bacaCtx{O: o}, "BolehEdit", false, "Role", "RADIOGRAFER", "Isi", store.EksInput{})},
		{"baca", "", "Addendum 2", with("B", &bacaCtx{O: o, Final: []*store.Ekspertise{{Versi: 1, Kesan: "a", FinalAt: &now}, {Versi: 2, Kesan: "b", FinalAt: &now}}},
			"BolehEdit", true, "ModeAddendum", true, "Role", "DOKTER", "Isi", store.EksInput{}, "Template", config.Pemeriksaan{})},
		{"baca", "simpan_status", "Tersimpan", map[string]any{"Ok": true, "Rev": 2, "Jam": "10:00"}},
		{"cetak", "", "HASIL PEMERIKSAAN RADIOLOGI", map[string]any{"Cfg": cfg, "Dicetak": now,
			"B": &bacaCtx{O: o, Final: []*store.Ekspertise{{Versi: 1, Kesan: "Cor dan pulmo normal", DokterNama: "dr. Sp.Rad", FinalAt: &now}}}}},
		{"cetak", "", "BELUM FINAL", map[string]any{"Cfg": cfg, "Dicetak": now, "B": &bacaCtx{O: o}}},
		{"order", "", "Sedang difoto", with("O", &store.Order{Accession: "A1", Status: "DIFOTO", Jadwal: now, CreatedAt: now},
			"MPPSAkhir", &store.MPPS{Status: "IN PROGRESS", CreatedAt: now}, "Forward", []*store.Forward{{Status: "GAGAL", LastError: "koneksi ditolak"}},
			"Files", []fileRef{{Study: st, Instance: &store.Instance{ID: 3}}})},
		{"order", "", "media.iso", with("O", o, "Files", []fileRef{{Study: st, Instance: &store.Instance{ID: 3}}})},
		{"cetak", "", "PDKQ7XYZ2345", map[string]any{"Cfg": cfg, "Dicetak": now, "Kode": "PDKQ7XYZ2345", "VerURL": "http://x/v/PDKQ7XYZ2345",
			"QR": qrDataURL("http://x/v/PDKQ7XYZ2345"),
			"B":  &bacaCtx{O: o, Final: []*store.Ekspertise{{Versi: 1, Kesan: "normal", FinalAt: &now}}}}},
		{"verifikasi", "", "Dokumen asli", map[string]any{"Cfg": cfg, "Kode": "K", "Utuh": true, "Nama": samarkan("Budi Santoso"), "RM": samarkanRM("001234"),
			"V": &store.Verifikasi{Kode: "K", O: o, E: &store.Ekspertise{Versi: 1, Kesan: "normal", FinalAt: &now}}}},
		{"verifikasi", "", "Kode tidak terdaftar", map[string]any{"Cfg": cfg, "Kode": "SALAH"}},
		{"log", "", "Kirim ulang", with("Audit", []*store.AuditEntry{}, "Outbox", []*store.OutboxItem{}, "Forward", []*store.Forward{{ID: 2, Status: "GAGAL", Accession: "A1"}})},
		{"pengguna", "", "Reset password Dr. Ani", with("Menu", menuUntuk("ADMIN"), "Roles", daftarRole,
			"Jml", map[string]int{"total": 3, "aktif": 2, "ADMIN": 1, "DOKTER": 1},
			"Users", []store.UserRow{
				{User: store.User{Username: "admin", Nama: "Admin Radiologi", Role: "ADMIN", Aktif: true}, LoginTerakhir: &now},
				{User: store.User{Username: "drani", Nama: "Dr. Ani, Sp.Rad", Role: "DOKTER", SIP: "SIP-1", Aktif: true}, JmlEkspertise: 4},
				{User: store.User{Username: "rafi", Nama: "Ébert O'Neil", Role: "RADIOGRAFER"}},
			})},
		{"pengguna", "", "Kelola akun", with("Menu", menuUntuk("ADMIN"), "Roles", daftarRole, "Jml", map[string]int{}, "Users", []store.UserRow{})},
		{"log", "", "Log audit", with("Audit", []*store.AuditEntry{{At: now, Aksi: "LOGIN"}}, "Outbox", []*store.OutboxItem{{ID: 1, NextAt: now}})},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		s.render(rec, c.page, c.block, c.data)
		if logs.Len() > 0 {
			t.Fatalf("%s/%s: %s", c.page, c.block, logs.String())
		}
		if strings.Contains(rec.Body.String(), "<b>x</b>") {
			t.Errorf("%s/%s: teks ekspertise tidak di-escape", c.page, c.block)
		}
		if !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s/%s: tidak memuat %q", c.page, c.block, c.want)
		}
	}
}

func TestSamarkan(t *testing.T) {
	if got := samarkan("Budi Santoso"); got != "B*** S******" {
		t.Errorf("samarkan = %q", got)
	}
	if got := samarkanRM("001234"); got != "***234" {
		t.Errorf("samarkanRM = %q", got)
	}
	if !strings.HasPrefix(string(qrDataURL("http://x/v/ABC")), "data:image/png;base64,") {
		t.Error("QR bukan data URL PNG")
	}
}
