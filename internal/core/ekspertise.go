package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"bridge-radiologi/internal/store"
)

var (
	ErrBukanDokter    = errors.New("hanya dokter radiologi yang boleh mengisi/menfinalkan ekspertise")
	ErrBelumAdaFoto   = errors.New("order belum punya gambar")
	ErrKesanKosong    = errors.New("kesan wajib diisi sebelum finalisasi")
	ErrTerlaluPanjang = errors.New("teks ekspertise terlalu panjang (maks 20.000 karakter per kolom)")
)

func cleanEks(in store.EksInput) (store.EksInput, error) {
	norm := func(s string) string {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		return strings.TrimSpace(s)
	}
	in.Temuan, in.Kesan, in.Saran = norm(in.Temuan), norm(in.Kesan), norm(in.Saran)
	for _, s := range []string{in.Temuan, in.Kesan, in.Saran} {
		if len(s) > 20000 {
			return in, ErrTerlaluPanjang
		}
	}
	return in, nil
}

// SimpanEkspertise menyimpan draft milik dokter.
func (c *Core) SimpanEkspertise(ctx context.Context, o *store.Order, in store.EksInput, u *store.User) (*store.Ekspertise, error) {
	if u.Role != "DOKTER" {
		return nil, ErrBukanDokter
	}
	if o.Status != "SELESAI" {
		return nil, ErrBelumAdaFoto
	}
	in, err := cleanEks(in)
	if err != nil {
		return nil, err
	}
	return c.Store.SimpanDraft(ctx, o.ID, in, u)
}

// FinalkanEkspertise menyimpan isi terakhir lalu mengunci laporan dan mengabari SIMRS.
func (c *Core) FinalkanEkspertise(ctx context.Context, o *store.Order, in store.EksInput, u *store.User) (*store.Ekspertise, error) {
	in, err := cleanEks(in)
	if err != nil {
		return nil, err
	}
	if in.Kesan == "" {
		return nil, ErrKesanKosong
	}
	draft, err := c.SimpanEkspertise(ctx, o, in, u)
	if err != nil {
		return nil, err
	}
	return c.Store.Finalisasi(ctx, draft.ID, draft.Rev, u, func(tx pgx.Tx, e *store.Ekspertise) error {
		kode := KodeVerifikasi()
		e.KodeVerifikasi, e.Hash = &kode, HashLaporan(o, e)
		if err := c.Store.SetVerifikasi(ctx, tx, e.ID, kode, e.Hash); err != nil {
			return err
		}
		return c.enqueueReport(ctx, tx, o, e)
	})
}

// KodeVerifikasi: 12 karakter acak (60 bit), mudah diketik, tanpa huruf yang mirip (0/O, 1/I).
func KodeVerifikasi() string {
	const abjad = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = abjad[int(b[i])%len(abjad)]
	}
	return string(b)
}

// HashLaporan: sidik SHA-256 isi laporan saat final, untuk memastikan isi tidak diubah diam-diam.
func HashLaporan(o *store.Order, e *store.Ekspertise) string {
	final := ""
	if e.FinalAt != nil {
		final = e.FinalAt.UTC().Format(time.RFC3339)
	}
	h := sha256.New()
	for _, part := range []string{o.Accession, o.NoRM, strconv.Itoa(e.Versi), e.Temuan, e.Kesan, e.Saran,
		e.DokterNama, e.DokterSIP, final} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (c *Core) enqueueReport(ctx context.Context, tx pgx.Tx, o *store.Order, e *store.Ekspertise) error {
	if c.WebhookURL(ctx) == "" {
		return nil
	}
	ttl := 30 * 24 * time.Hour
	return c.Store.Enqueue(ctx, tx, "report.final", map[string]any{
		"event":           "report.final",
		"accession":       o.Accession,
		"simrs_order_id":  o.SimrsOrderID,
		"no_rm":           o.NoRM,
		"no_registrasi":   o.NoRegistrasi,
		"pemeriksaan":     o.PemeriksaanKode,
		"versi":           e.Versi,
		"addendum":        e.Versi > 1,
		"temuan":          e.Temuan,
		"kesan":           e.Kesan,
		"saran":           e.Saran,
		"dokter_nama":     e.DokterNama,
		"dokter_sip":      e.DokterSIP,
		"final_at":        e.FinalAt.In(c.Cfg.Location).Format(time.RFC3339),
		"cetak_url":       c.SignedURL("/files/"+o.Accession+"/ekspertise", ttl),
		"kode_verifikasi": *e.KodeVerifikasi,
		"verifikasi_url":  c.Cfg.PublicURL + "/v/" + *e.KodeVerifikasi,
		"link_berlaku_s":  int(ttl.Seconds()),
	})
}
