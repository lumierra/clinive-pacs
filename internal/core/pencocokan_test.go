package core

import (
	"testing"
	"time"

	"bridge-radiologi/internal/config"
)

func TestNormRM(t *testing.T) {
	cases := []struct {
		in  string
		nol bool
		mau string
	}{
		{"0-12-34-56", true, "123456"},
		{"0123456", true, "123456"},
		{"12-34-56", true, "123456"},
		{" 0.12 34-56 ", true, "123456"},
		{"0-12-34-56", false, "0123456"},
		{"00-00", true, "0"},
		{"", true, ""},
		{"rm-a12", true, "RMA12"},
	}
	for _, c := range cases {
		if got := NormRM(c.in, c.nol); got != c.mau {
			t.Errorf("NormRM(%q,%v) = %q, mau %q", c.in, c.nol, got, c.mau)
		}
	}
	p := PencocokanBawaan()
	if !p.SamaRM("0-12-34-56", "123456") || p.SamaRM("0-12-34-56", "0-12-34-57") || p.SamaRM("", "") {
		t.Error("SamaRM salah")
	}
}

func TestModalitasSerasi(t *testing.T) {
	for _, c := range []struct {
		g, o string
		mau  bool
	}{{"DX", "DX", true}, {"DX", "CR", true}, {"CR", "DX", true}, {"DX", "CT", false}, {"US", "CT", false}, {"", "CT", true}, {"OT", "DX", true}} {
		if ModalitasSerasi(c.g, c.o) != c.mau {
			t.Errorf("ModalitasSerasi(%s,%s) != %v", c.g, c.o, c.mau)
		}
	}
}

func TestWaktuFoto(t *testing.T) {
	loc := time.FixedZone("WIB", 7*3600)
	c := &Core{Cfg: &config.Config{Location: loc}}
	if got := c.waktuFoto("20261216", "163512.123"); !got.Equal(time.Date(2026, 12, 16, 16, 35, 12, 0, loc)) {
		t.Errorf("waktuFoto = %v", got)
	}
	if got := c.waktuFoto("20261216", "1635"); !got.Equal(time.Date(2026, 12, 16, 16, 35, 0, 0, loc)) {
		t.Errorf("waktuFoto jam pendek = %v", got)
	}
	if got := c.waktuFoto("20261216", ""); !got.Equal(time.Date(2026, 12, 16, 12, 0, 0, 0, loc)) {
		t.Errorf("waktuFoto tanpa jam = %v", got)
	}
	if got := c.waktuFoto("", ""); time.Since(got) > time.Minute {
		t.Errorf("waktuFoto kosong harus sekarang, dapat %v", got)
	}
	var p Pencocokan = PencocokanBawaan()
	p.JendelaJam = 5
	if p.Rapikan() == nil {
		t.Error("jendela 5 jam harus ditolak")
	}
}
