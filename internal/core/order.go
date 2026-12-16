// Package core berisi logika alur RS: order → worklist → gambar masuk → kabari SIMRS.
package core

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"bridge-radiologi/internal/config"
	"bridge-radiologi/internal/dcmtk"
	"bridge-radiologi/internal/store"
)

type Core struct {
	Cfg    *config.Config
	Store  *store.Store
	Engine dcmtk.Engine
	Log    *slog.Logger

	katMu sync.RWMutex
	kat   []config.Pemeriksaan // katalog dari database; nil = belum dimuat
	fmtWL *FormatWorklist      // format worklist; nil = bawaan
	cocok *Pencocokan          // aturan pencocokan otomatis; nil = bawaan
}

// OrderInput adalah isi JSON yang dikirim SIMRS (juga dipakai form order manual).
type OrderInput struct {
	SimrsOrderID   string `json:"simrs_order_id"`
	Accession      string `json:"accession"` // opsional: pakai nomor dari SIMRS (mis. sama dengan ServiceRequest SATUSEHAT)
	NoRM           string `json:"no_rm"`
	Nama           string `json:"nama"`
	TglLahir       string `json:"tgl_lahir"` // YYYY-MM-DD
	JK             string `json:"jk"`        // L/P atau M/F
	Pemeriksaan    string `json:"pemeriksaan"`
	DokterPengirim string `json:"dokter_pengirim"`
	NoRegistrasi   string `json:"no_registrasi"`
	Jadwal         string `json:"jadwal"` // RFC3339, kosong = sekarang
}

// ValidationError berisi pesan per kolom, dikirim balik ke SIMRS sebagai HTTP 422.
type ValidationError map[string]string

func (v ValidationError) Error() string {
	parts := make([]string, 0, len(v))
	for k, m := range v {
		parts = append(parts, k+": "+m)
	}
	return "data tidak valid: " + strings.Join(parts, "; ")
}

var noRMPattern = regexp.MustCompile(`^[A-Za-z0-9.\-/]{1,30}$`)
var accPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,16}$`)

func (c *Core) validate(in *OrderInput) (*store.Order, error) {
	errs := ValidationError{}
	in.NoRM = strings.TrimSpace(in.NoRM)
	in.Nama = strings.TrimSpace(in.Nama)
	in.Pemeriksaan = strings.ToUpper(strings.TrimSpace(in.Pemeriksaan))

	if !noRMPattern.MatchString(in.NoRM) {
		errs["no_rm"] = "wajib diisi, huruf/angka, maks 30 karakter"
	}
	if dcmtk.Clean(in.Nama, 64) == "" {
		errs["nama"] = "wajib diisi"
	}
	p, ok := c.CariPemeriksaan(in.Pemeriksaan)
	if !ok {
		errs["pemeriksaan"] = "kode tidak dikenal; lihat GET /api/v1/pemeriksaan"
	} else if p.Nonaktif {
		errs["pemeriksaan"] = "pemeriksaan ini sedang nonaktif di katalog bridge"
	}
	var lahir *time.Time
	if s := strings.TrimSpace(in.TglLahir); s != "" {
		t, err := time.ParseInLocation("2006-01-02", s, c.Cfg.Location)
		if err != nil || t.After(time.Now()) {
			errs["tgl_lahir"] = "format YYYY-MM-DD dan tidak boleh di masa depan"
		} else {
			lahir = &t
		}
	}
	jk := strings.ToUpper(strings.TrimSpace(in.JK))
	switch jk {
	case "", "M", "F", "O":
	case "L":
		jk = "M"
	case "P":
		jk = "F"
	default:
		errs["jk"] = "isi L/P (atau M/F)"
	}
	jadwal := time.Now()
	if s := strings.TrimSpace(in.Jadwal); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			errs["jadwal"] = "format RFC3339, mis. 2026-12-11T09:30:00+07:00"
		} else {
			jadwal = t
		}
	}
	in.Accession = strings.TrimSpace(in.Accession)
	if in.Accession != "" && !accPattern.MatchString(in.Accession) {
		errs["accession"] = "huruf/angka saja, maks 16 karakter"
	}
	if len(errs) > 0 {
		return nil, errs
	}
	o := &store.Order{
		Accession:       in.Accession,
		StudyUID:        NewUID(),
		NoRM:            in.NoRM,
		Nama:            in.Nama,
		TglLahir:        lahir,
		JK:              jk,
		PemeriksaanKode: p.Kode,
		PemeriksaanNama: p.Nama,
		Modalitas:       p.Modalitas,
		StationAE:       p.StationAE,
		DokterPengirim:  strings.TrimSpace(in.DokterPengirim),
		NoRegistrasi:    strings.TrimSpace(in.NoRegistrasi),
		Jadwal:          jadwal,
		Sumber:          "SIMRS",
	}
	if id := strings.TrimSpace(in.SimrsOrderID); id != "" {
		o.SimrsOrderID = &id
	}
	return o, nil
}

// CreateOrder menyimpan order lalu memasukkannya ke worklist alat.
func (c *Core) CreateOrder(ctx context.Context, in OrderInput, aktor, sumber string) (*store.Order, bool, error) {
	o, err := c.validate(&in)
	if err != nil {
		return nil, false, err
	}
	o.Sumber = sumber
	saved, created, err := c.Store.CreateOrder(ctx, o, c.Cfg.Location, c.Format().FormatAcc(), aktor)
	if err != nil {
		return nil, false, err
	}
	if saved.Status == "MENUNGGU" {
		// juga dijalankan untuk kiriman ulang, supaya file worklist yang sempat gagal ditulis ulang
		if err := c.Engine.WriteWorklist(ctx, c.worklistItem(saved)); err != nil {
			c.Log.Error("gagal menulis worklist", "accession", saved.Accession, "error", err)
			return saved, created, fmt.Errorf("order tersimpan (%s) tetapi worklist gagal ditulis: %w", saved.Accession, err)
		}
		if created {
			// pasien mungkin sudah difoto sebelum order dibuat (gambar nyasar)
			go func(o *store.Order) {
				bctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				c.CocokkanNyasarUntukOrder(bctx, o)
			}(saved)
		}
	}
	return saved, created, nil
}

func (c *Core) worklistItem(o *store.Order) dcmtk.WorklistItem {
	return c.WorklistItemDengan(o, c.Format())
}

// CancelOrder membatalkan order dan menghapusnya dari worklist alat.
func (c *Core) CancelOrder(ctx context.Context, acc, aktor, alasan string) (*store.Order, error) {
	o, err := c.Store.CancelOrder(ctx, acc, aktor, alasan)
	if err != nil {
		return nil, err
	}
	if err := c.Engine.RemoveWorklist(acc); err != nil {
		c.Log.Error("gagal menghapus worklist", "accession", acc, "error", err)
	}
	return o, nil
}

// ResyncWorklist menulis ulang worklist semua order MENUNGGU (dipanggil saat start),
// dan menghapus file worklist yang ordernya sudah tidak menunggu.
func (c *Core) ResyncWorklist(ctx context.Context, wlDir string, list func() ([]string, error)) error {
	orders, err := c.Store.OrdersMenunggu(ctx, "")
	if err != nil {
		return err
	}
	aktif := map[string]bool{}
	for _, o := range orders {
		aktif[o.Accession] = true
		if err := c.Engine.WriteWorklist(ctx, c.worklistItem(o)); err != nil {
			return err
		}
	}
	files, err := list()
	if err != nil {
		return err
	}
	for _, acc := range files {
		if !aktif[acc] {
			_ = c.Engine.RemoveWorklist(acc)
		}
	}
	return nil
}

// NewUID membuat DICOM UID unik tanpa perlu mendaftar root OID (format 2.25.<UUID desimal>).
func NewUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // UUID v4
	b[8] = (b[8] & 0x3f) | 0x80
	return "2.25." + new(big.Int).SetBytes(b).String()
}

// ---------- link bertanda tangan (untuk dibuka dari browser SIMRS tanpa token) ----------

func (c *Core) sign(path string, exp int64) string {
	m := hmac.New(sha256.New, []byte(c.Cfg.Secret))
	fmt.Fprintf(m, "%s|%d", path, exp)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// SignedURL membuat link yang berlaku selama ttl.
func (c *Core) SignedURL(path string, ttl time.Duration) string {
	exp := time.Now().Add(ttl).Unix()
	return fmt.Sprintf("%s%s?exp=%d&sig=%s", c.Cfg.PublicURL, path, exp, c.sign(path, exp))
}

var ErrLinkInvalid = errors.New("link tidak valid atau kedaluwarsa")

func (c *Core) VerifySigned(path, expStr, sig string) error {
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return ErrLinkInvalid
	}
	if !hmac.Equal([]byte(sig), []byte(c.sign(path, exp))) {
		return ErrLinkInvalid
	}
	return nil
}
