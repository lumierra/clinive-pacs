package core

import (
	"context"

	"bridge-radiologi/internal/config"
)

// Katalog pemeriksaan disimpan di database dan disalin ke memori supaya validasi
// order cepat. Setiap perubahan dari layar memanggil MuatKatalog.

// MuatKatalog membaca katalog dari database. Bila tabel masih kosong, diisi dulu
// dari pemeriksaan.json (Cfg.KatalogList).
func (c *Core) MuatKatalog(ctx context.Context) error {
	if n, err := c.Store.IsiAwalPemeriksaan(ctx, c.Cfg.KatalogList); err != nil {
		return err
	} else if n > 0 && c.Log != nil {
		c.Log.Info("katalog pemeriksaan diisi dari pemeriksaan.json", "jumlah", n)
	}
	list, err := c.Store.ListPemeriksaan(ctx)
	if err != nil {
		return err
	}
	if list == nil {
		list = []config.Pemeriksaan{}
	}
	c.katMu.Lock()
	c.kat = list
	c.katMu.Unlock()
	return nil
}

// Katalog: semua pemeriksaan (termasuk nonaktif), sesuai urutan.
func (c *Core) Katalog() []config.Pemeriksaan {
	c.katMu.RLock()
	defer c.katMu.RUnlock()
	if c.kat == nil { // belum dimuat (mis. di tes): pakai isi file
		if c.Cfg.KatalogList != nil {
			return append([]config.Pemeriksaan(nil), c.Cfg.KatalogList...)
		}
		out := make([]config.Pemeriksaan, 0, len(c.Cfg.Katalog))
		for _, p := range c.Cfg.Katalog {
			out = append(out, p)
		}
		return out
	}
	return append([]config.Pemeriksaan(nil), c.kat...)
}

// KatalogAktif: pemeriksaan yang boleh dipesan.
func (c *Core) KatalogAktif() []config.Pemeriksaan {
	out := []config.Pemeriksaan{}
	for _, p := range c.Katalog() {
		if !p.Nonaktif {
			out = append(out, p)
		}
	}
	return out
}

// CariPemeriksaan mencari berdasarkan kode (termasuk yang nonaktif).
func (c *Core) CariPemeriksaan(kode string) (config.Pemeriksaan, bool) {
	for _, p := range c.Katalog() {
		if p.Kode == kode {
			return p, true
		}
	}
	return config.Pemeriksaan{}, false
}

// PemeriksaanTemplate: data katalog untuk tombol "Template normal" (kosong bila kode tidak ada).
func (c *Core) PemeriksaanTemplate(kode string) config.Pemeriksaan {
	p, _ := c.CariPemeriksaan(kode)
	return p
}
