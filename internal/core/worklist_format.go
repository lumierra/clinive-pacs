package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"bridge-radiologi/internal/dcmtk"
	"bridge-radiologi/internal/store"
)

// KunciFormatWorklist: kunci di tabel pengaturan.
const KunciFormatWorklist = "worklist_format"

// FormatWorklist mengatur isi data yang dikirim ke alat lewat worklist.
type FormatWorklist struct {
	AccPrefix  string            `json:"acc_prefix"`  // awalan accession otomatis, mis. RAD
	AccTanggal string            `json:"acc_tanggal"` // YYMMDD | YYYYMMDD
	AccDigit   int               `json:"acc_digit"`   // panjang nomor urut harian (3–6)
	NamaBesar  bool              `json:"nama_besar"`  // nama pasien huruf besar
	NoRM       string            `json:"no_rm"`       // asli | tanpa_strip
	Deskripsi  string            `json:"deskripsi"`   // nama | kode_nama
	Dokter     bool              `json:"dokter"`      // kirim dokter pengirim
	CharSet    string            `json:"charset"`     // "ISO_IR 100" | "" (ASCII)
	Modalitas  map[string]string `json:"modalitas"`   // modalitas katalog → kode yang dikirim ke alat
}

// FormatBawaan sama persis dengan perilaku sebelum halaman ini ada.
func FormatBawaan() FormatWorklist {
	return FormatWorklist{AccPrefix: "RAD", AccTanggal: "YYMMDD", AccDigit: 4, NamaBesar: true,
		NoRM: "asli", Deskripsi: "nama", Dokter: true, CharSet: "ISO_IR 100", Modalitas: map[string]string{}}
}

var (
	prefixPola    = regexp.MustCompile(`^[A-Z0-9]{0,6}$`)
	modalitasPola = regexp.MustCompile(`^[A-Z]{2}$`)
)

// Rapikan menormalkan isian lalu memeriksa apakah valid.
func (f *FormatWorklist) Rapikan() error {
	f.AccPrefix = strings.ToUpper(strings.TrimSpace(f.AccPrefix))
	if f.Modalitas == nil {
		f.Modalitas = map[string]string{}
	}
	for k, v := range f.Modalitas {
		v = strings.ToUpper(strings.TrimSpace(v))
		if v == "" || v == k {
			delete(f.Modalitas, k)
			continue
		}
		if !modalitasPola.MatchString(k) || !modalitasPola.MatchString(v) {
			return fmt.Errorf("kode modalitas %s → %s tidak valid", k, v)
		}
		f.Modalitas[k] = v
	}
	switch {
	case !prefixPola.MatchString(f.AccPrefix):
		return errors.New("awalan accession maks. 6 huruf besar/angka")
	case f.AccTanggal != "YYMMDD" && f.AccTanggal != "YYYYMMDD":
		return errors.New("format tanggal accession tidak dikenal")
	case f.AccDigit < 3 || f.AccDigit > 6:
		return errors.New("panjang nomor urut 3–6 digit")
	case len(f.AccPrefix)+len(f.AccTanggal)+f.AccDigit > 16:
		return errors.New("accession terlalu panjang: awalan + tanggal + nomor urut maks. 16 karakter (batas DICOM)")
	case f.NoRM != "asli" && f.NoRM != "tanpa_strip":
		return errors.New("pilihan No RM tidak dikenal")
	case f.Deskripsi != "nama" && f.Deskripsi != "kode_nama":
		return errors.New("pilihan deskripsi tidak dikenal")
	case f.CharSet != "ISO_IR 100" && f.CharSet != "":
		return errors.New("character set tidak dikenal")
	}
	return nil
}

// FormatAcc: aturan accession otomatis untuk store.
func (f FormatWorklist) FormatAcc() store.FormatAcc {
	return store.FormatAcc{Prefix: f.AccPrefix, Tanggal: f.AccTanggal, Digit: f.AccDigit}
}

// MuatFormatWorklist membaca format dari database (bawaan bila belum pernah diatur).
func (c *Core) MuatFormatWorklist(ctx context.Context) error {
	f := FormatBawaan()
	nilai, ada, err := c.Store.Pengaturan(ctx, KunciFormatWorklist)
	if err != nil {
		return err
	}
	if ada {
		if err := json.Unmarshal([]byte(nilai), &f); err != nil {
			return fmt.Errorf("format worklist tersimpan rusak: %w", err)
		}
		if err := f.Rapikan(); err != nil {
			return fmt.Errorf("format worklist tersimpan tidak valid: %w", err)
		}
	}
	c.katMu.Lock()
	c.fmtWL = &f
	c.katMu.Unlock()
	return nil
}

// Format: format worklist yang berlaku sekarang.
func (c *Core) Format() FormatWorklist {
	c.katMu.RLock()
	defer c.katMu.RUnlock()
	if c.fmtWL == nil {
		return FormatBawaan()
	}
	f := *c.fmtWL
	f.Modalitas = map[string]string{}
	for k, v := range c.fmtWL.Modalitas {
		f.Modalitas[k] = v
	}
	return f
}

// SimpanFormatWorklist menyimpan format, lalu menulis ulang worklist semua order MENUNGGU.
func (c *Core) SimpanFormatWorklist(ctx context.Context, f FormatWorklist, oleh string) (int, error) {
	if err := f.Rapikan(); err != nil {
		return 0, err
	}
	b, _ := json.Marshal(f)
	if err := c.Store.SetPengaturan(ctx, KunciFormatWorklist, string(b), oleh); err != nil {
		return 0, err
	}
	if err := c.MuatFormatWorklist(ctx); err != nil {
		return 0, err
	}
	return c.TulisUlangWorklist(ctx)
}

// TulisUlangWorklist menulis ulang file worklist semua order MENUNGGU dengan format terbaru.
func (c *Core) TulisUlangWorklist(ctx context.Context) (int, error) {
	orders, err := c.Store.OrdersMenunggu(ctx, "")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range orders {
		if err := c.Engine.WriteWorklist(ctx, c.worklistItem(o)); err != nil {
			return n, fmt.Errorf("worklist %s: %w", o.Accession, err)
		}
		n++
	}
	return n, nil
}

// WorklistItemDengan menyusun isi worklist sebuah order memakai format f
// (dipakai juga untuk pratinjau di halaman Pengaturan).
func (c *Core) WorklistItemDengan(o *store.Order, f FormatWorklist) dcmtk.WorklistItem {
	nama := o.Nama
	if f.NamaBesar {
		nama = strings.ToUpper(nama)
	}
	rm := o.NoRM
	if f.NoRM == "tanpa_strip" {
		rm = strings.NewReplacer("-", "", ".", "", "/", "").Replace(rm)
	}
	desc := o.PemeriksaanNama
	if f.Deskripsi == "kode_nama" && o.PemeriksaanKode != "" {
		desc = o.PemeriksaanKode + " " + desc
	}
	mod := o.Modalitas
	if alias, ok := f.Modalitas[mod]; ok {
		mod = alias
	}
	dokter := o.DokterPengirim
	if !f.Dokter {
		dokter = ""
	}
	return dcmtk.WorklistItem{
		Accession: o.Accession, StudyUID: o.StudyUID, NoRM: rm, Nama: nama, TglLahir: o.TglLahir,
		JK: o.JK, Pemeriksaan: desc, Modalitas: mod, StationAE: o.StationAE,
		DokterPengirim: dokter, NoRegistrasi: o.NoRegistrasi, Jadwal: o.Jadwal.In(c.Cfg.Location),
		CharSet: f.CharSet,
	}
}
