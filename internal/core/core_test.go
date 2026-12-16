package core

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"bridge-radiologi/internal/config"
	"bridge-radiologi/internal/dcmtk"
	"bridge-radiologi/internal/notify"
	"bridge-radiologi/internal/store"
)

func testCore() *Core {
	loc, _ := time.LoadLocation("Asia/Jakarta")
	return &Core{Cfg: &config.Config{Location: loc, Secret: strings.Repeat("s", 32), PublicURL: "http://bridge",
		Katalog: map[string]config.Pemeriksaan{"THORAX_PA": {Kode: "THORAX_PA", Nama: "Thorax PA", Modalitas: "DX", StationAE: "DR1"}}}}
}

func TestNewUID(t *testing.T) {
	a, b := NewUID(), NewUID()
	if a == b || !strings.HasPrefix(a, "2.25.") || len(a) > 64 {
		t.Fatalf("UID tidak valid: %s %s", a, b)
	}
}

func TestClean(t *testing.T) {
	cases := map[string]string{
		"Budi   Santoso":      "Budi Santoso",
		"Ñurul Aïni":          "Nurul Aini",
		"A^B=C[D]\\E":         "A B C D E",
		"Nama\tdengan\nbaris": "Nama dengan baris",
	}
	for in, want := range cases {
		if got := dcmtk.Clean(in, 64); got != want {
			t.Errorf("Clean(%q)=%q, mau %q", in, got, want)
		}
	}
	if got := dcmtk.Clean(strings.Repeat("x", 100), 16); len(got) != 16 {
		t.Errorf("panjang tidak dipotong: %d", len(got))
	}
}

func TestValidate(t *testing.T) {
	c := testCore()
	o, err := c.validate(&OrderInput{NoRM: " 001234 ", Nama: "Budi", Pemeriksaan: "thorax_pa", JK: "p", TglLahir: "1980-05-12"})
	if err != nil {
		t.Fatal(err)
	}
	if o.NoRM != "001234" || o.JK != "F" || o.Modalitas != "DX" || o.StationAE != "DR1" || o.TglLahir == nil {
		t.Fatalf("hasil validasi salah: %+v", o)
	}
	_, err = c.validate(&OrderInput{NoRM: "a b", Pemeriksaan: "X", JK: "Z", TglLahir: "2999-01-01", Jadwal: "besok"})
	var verr ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("harus ValidationError: %v", err)
	}
	for _, f := range []string{"no_rm", "nama", "pemeriksaan", "jk", "tgl_lahir", "jadwal"} {
		if _, ok := verr[f]; !ok {
			t.Errorf("kolom %s harus ditolak", f)
		}
	}
}

func TestSignedURL(t *testing.T) {
	c := testCore()
	u, _ := url.Parse(c.SignedURL("/files/RAD1/preview.jpg", time.Hour))
	q := u.Query()
	if err := c.VerifySigned(u.Path, q.Get("exp"), q.Get("sig")); err != nil {
		t.Fatal("link asli harus valid:", err)
	}
	if c.VerifySigned("/files/RAD2/preview.jpg", q.Get("exp"), q.Get("sig")) == nil {
		t.Fatal("link untuk accession lain harus ditolak")
	}
	if c.VerifySigned(u.Path, "1", q.Get("sig")) == nil {
		t.Fatal("link kedaluwarsa harus ditolak")
	}
}

func TestBackoff(t *testing.T) {
	if notify.Backoff(1) != 10*time.Second || notify.Backoff(2) != 20*time.Second || notify.Backoff(50) != 30*time.Minute {
		t.Fatal("backoff tidak sesuai")
	}
}

func TestValidateKatalogNonaktif(t *testing.T) {
	c := testCore()
	c.kat = []config.Pemeriksaan{{Kode: "THORAX_PA", Nama: "Thorax PA", Modalitas: "DX"}, {Kode: "LAMA", Nama: "Lama", Modalitas: "DX", Nonaktif: true}}
	if _, err := c.validate(&OrderInput{NoRM: "1", Nama: "Budi", Pemeriksaan: "thorax_pa"}); err != nil {
		t.Fatalf("kode aktif harus diterima: %v", err)
	}
	_, err := c.validate(&OrderInput{NoRM: "1", Nama: "Budi", Pemeriksaan: "LAMA"})
	var verr ValidationError
	if !errors.As(err, &verr) || !strings.Contains(verr["pemeriksaan"], "nonaktif") {
		t.Fatalf("kode nonaktif harus ditolak: %v", err)
	}
	if n := len(c.KatalogAktif()); n != 1 {
		t.Fatalf("KatalogAktif = %d, mau 1", n)
	}
	if p := c.PemeriksaanTemplate("LAMA"); p.Nama != "Lama" {
		t.Fatal("template kode nonaktif tetap harus bisa dibaca untuk order lama")
	}
}

func TestFormatWorklist(t *testing.T) {
	c := testCore()
	o := &store.Order{Accession: "A1", NoRM: "0-12-34-56", Nama: "Teuku Ahmad", PemeriksaanKode: "THORAX_PA",
		PemeriksaanNama: "Thorax PA", Modalitas: "DX", DokterPengirim: "dr. X", Jadwal: time.Now()}
	b := c.WorklistItemDengan(o, FormatBawaan())
	if b.Nama != "TEUKU AHMAD" || b.NoRM != "0-12-34-56" || b.Modalitas != "DX" || b.Pemeriksaan != "Thorax PA" || b.CharSet != "ISO_IR 100" || b.DokterPengirim != "dr. X" {
		t.Fatalf("bawaan salah: %+v", b)
	}
	f := FormatBawaan()
	f.NamaBesar, f.NoRM, f.Deskripsi, f.Dokter, f.CharSet = false, "tanpa_strip", "kode_nama", false, ""
	f.Modalitas = map[string]string{"DX": "cr", "CT": "CT"}
	if err := f.Rapikan(); err != nil {
		t.Fatal(err)
	}
	if len(f.Modalitas) != 1 || f.Modalitas["DX"] != "CR" {
		t.Fatalf("alias modalitas tidak dirapikan: %v", f.Modalitas)
	}
	x := c.WorklistItemDengan(o, f)
	if x.Nama != "Teuku Ahmad" || x.NoRM != "0123456" || x.Modalitas != "CR" || x.Pemeriksaan != "THORAX_PA Thorax PA" || x.CharSet != "" || x.DokterPengirim != "" {
		t.Fatalf("format diubah salah: %+v", x)
	}
	for _, salah := range []FormatWorklist{
		{AccPrefix: "RADIOLOGI", AccTanggal: "YYMMDD", AccDigit: 4, NoRM: "asli", Deskripsi: "nama"},
		{AccPrefix: "RADIO", AccTanggal: "YYYYMMDD", AccDigit: 6, NoRM: "asli", Deskripsi: "nama"}, // 19 karakter
		{AccPrefix: "RAD", AccTanggal: "DDMMYY", AccDigit: 4, NoRM: "asli", Deskripsi: "nama"},
		{AccPrefix: "RAD", AccTanggal: "YYMMDD", AccDigit: 2, NoRM: "asli", Deskripsi: "nama"},
		{AccPrefix: "RAD", AccTanggal: "YYMMDD", AccDigit: 4, NoRM: "asli", Deskripsi: "nama", CharSet: "UTF8"},
	} {
		if err := salah.Rapikan(); err == nil {
			t.Errorf("harus ditolak: %+v", salah)
		}
	}
	hari := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	if a := (store.FormatAcc{Prefix: "RO", Tanggal: "YYYYMMDD", Digit: 5}).Contoh(hari, 7); a != "RO2026121700007" {
		t.Fatalf("contoh accession = %s", a)
	}
	if a := FormatBawaan().FormatAcc().Contoh(hari, 1); a != "RAD2612170001" {
		t.Fatalf("accession bawaan berubah: %s", a)
	}
}
