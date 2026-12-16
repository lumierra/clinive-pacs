package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// KunciAEAlias: daftar AE Title cadangan di tabel pengaturan.
const KunciAEAlias = "ae_alias"

// AE cadangan dipakai sebagai nama folder worklist, jadi dibatasi huruf/angka/_/-.
var aliasPola = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)

// MaksAEAlias: batas jumlah AE cadangan.
const MaksAEAlias = 10

// AEAlias: AE Title lain yang juga dijawab bridge (mis. AE server lama saat pindah sistem).
func (c *Core) AEAlias(ctx context.Context) ([]string, error) {
	nilai, ada, err := c.Store.Pengaturan(ctx, KunciAEAlias)
	if err != nil || !ada {
		return []string{}, err
	}
	var out []string
	if err := json.Unmarshal([]byte(nilai), &out); err != nil {
		return nil, fmt.Errorf("daftar AE cadangan rusak: %w", err)
	}
	return out, nil
}

// CekAEAlias memeriksa satu AE cadangan baru terhadap daftar yang ada.
func (c *Core) CekAEAlias(ae string, ada []string) error {
	switch {
	case !aliasPola.MatchString(ae):
		return errors.New("AE Title 1–16 karakter: huruf, angka, garis bawah, atau strip (tanpa spasi)")
	case ae == c.Cfg.AETitle:
		return errors.New("itu AE Title utama bridge")
	case len(ada) >= MaksAEAlias:
		return fmt.Errorf("maksimal %d AE cadangan", MaksAEAlias)
	}
	for _, a := range ada {
		if a == ae {
			return errors.New("AE Title itu sudah ada di daftar")
		}
	}
	if fi, err := os.Lstat(filepath.Join(c.worklistRoot(), ae)); err == nil && fi.Mode()&os.ModeSymlink == 0 {
		return errors.New("nama itu sudah dipakai folder worklist lain")
	}
	return nil
}

// SimpanAEAlias menyimpan daftar lalu menyamakan folder worklist.
func (c *Core) SimpanAEAlias(ctx context.Context, list []string, oleh string) error {
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(list)
	if err := c.Store.SetPengaturan(ctx, KunciAEAlias, string(b), oleh); err != nil {
		return err
	}
	return c.SinkronAEAlias(ctx)
}

func (c *Core) worklistRoot() string { return filepath.Dir(c.Cfg.WorklistDir()) }

// SinkronAEAlias: server worklist (wlmscpfs) melayani tiap AE dari folder bernama AE itu.
// Setiap AE cadangan dibuat sebagai tautan ke folder AE utama, sehingga isinya sama.
// Hanya tautan yang disentuh; folder sungguhan tidak pernah dihapus.
func (c *Core) SinkronAEAlias(ctx context.Context) error {
	list, err := c.AEAlias(ctx)
	if err != nil {
		return err
	}
	root := c.worklistRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	mau := map[string]bool{}
	for _, a := range list {
		if !aliasPola.MatchString(a) || a == c.Cfg.AETitle {
			continue
		}
		mau[a] = true
		p := filepath.Join(root, a)
		if tujuan, err := os.Readlink(p); err == nil {
			if tujuan == c.Cfg.AETitle {
				continue
			}
			_ = os.Remove(p) // tautan lama ke AE utama sebelumnya
		} else if _, err := os.Lstat(p); err == nil {
			continue // folder sungguhan: jangan disentuh
		}
		if err := os.Symlink(c.Cfg.AETitle, p); err != nil {
			return fmt.Errorf("AE cadangan %s: %w", a, err)
		}
	}
	isi, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range isi {
		if e.Type()&os.ModeSymlink != 0 && !mau[e.Name()] {
			_ = os.Remove(filepath.Join(root, e.Name()))
		}
	}
	return nil
}
