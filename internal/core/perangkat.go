package core

import (
	"context"
	"time"

	"bridge-radiologi/internal/dcmtk"
	"bridge-radiologi/internal/store"
)

// AEHealthcheck: AE Title yang dipakai healthcheck Docker. Sambungannya (dan
// sambungan ber-AE bridge sendiri) tidak dicatat sebagai perangkat.
const AEHealthcheck = "HEALTHCHECK"

// PencatatKontak mengembalikan fungsi untuk Supervisor.OnKontak. Penyimpanan ke
// database berjalan di goroutine sendiri supaya pembacaan log server DICOM
// tidak pernah tertahan; bila antrean penuh, kontak dibuang (hanya untuk
// pemantauan, tidak memengaruhi gambar/worklist).
func (c *Core) PencatatKontak(ctx context.Context) func(dcmtk.Kontak) {
	ch := make(chan dcmtk.Kontak, 512)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case k := <-ch:
				sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				err := c.Store.CatatKontak(sctx, store.KontakAlat{
					At: k.Waktu, Layanan: k.Layanan, Alamat: k.Alamat, Calling: k.Calling, Called: k.Called,
					Diterima: k.Diterima, Echo: k.Echo, Jumlah: k.Jumlah, Aksi: aksiKontak(k),
				})
				cancel()
				if err != nil {
					c.Log.Warn("catat kontak alat gagal", "ae", k.Calling, "error", err)
				}
			}
		}
	}()
	return func(k dcmtk.Kontak) {
		// healthcheck Docker dan tes C-ECHO bridge ke dirinya sendiri bukan alat
		if k.Calling == AEHealthcheck || k.Calling == c.Cfg.AETitle {
			return
		}
		lvl := c.Log.Info
		if !k.Diterima {
			lvl = c.Log.Warn
		}
		lvl("kontak alat", "layanan", k.Layanan, "alamat", k.Alamat, "ae", k.Calling, "ke", k.Called,
			"diterima", k.Diterima, "echo", k.Echo, "jumlah", k.Jumlah)
		select {
		case ch <- k:
		default:
			c.Log.Warn("antrean catat kontak penuh, kontak dilewati", "ae", k.Calling)
		}
	}
}

func aksiKontak(k dcmtk.Kontak) string {
	switch {
	case k.Aksi != "":
		return k.Aksi
	case k.Echo:
		return "echo"
	case k.Query:
		return "query"
	case k.Layanan == "GAMBAR" && k.Jumlah > 0:
		return "store"
	}
	return ""
}
