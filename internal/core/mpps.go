package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"bridge-radiologi/internal/store"
)

// mppsEvent adalah isi file yang ditulis server MPPS (mpps/mpps_scp.py).
type mppsEvent struct {
	Event             string `json:"event"` // create / set
	SOPUID            string `json:"sop_uid"`
	Status            string `json:"status"`
	Accession         string `json:"accession"`
	StudyUID          string `json:"study_uid"`
	PatientID         string `json:"patient_id"`
	CallingAE         string `json:"calling_ae"`
	DiscontinueReason string `json:"discontinue_reason"`
}

// SweepMPPS memproses kejadian MPPS secara berurutan (nama file diawali waktu nanodetik).
func (c *Core) SweepMPPS(ctx context.Context) {
	dir := filepath.Join(c.Cfg.MPPSDir(), "events")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	names := []string{}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := c.applyMPPS(ctx, p); err != nil {
			c.Log.Error("gagal memproses MPPS, dicoba lagi nanti", "file", n, "error", err)
			return // jaga urutan: jangan lompati kejadian
		}
		_ = os.Remove(p)
	}
}

func (c *Core) applyMPPS(ctx context.Context, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var ev mppsEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		c.Log.Error("file MPPS rusak, dibuang", "file", path, "error", err)
		return nil
	}
	// cari order: Study UID dari worklist, lalu Accession
	var o *store.Order
	if ev.StudyUID != "" {
		o, err = c.Store.OrderByStudyUID(ctx, c.Store.Pool, ev.StudyUID)
	}
	if (o == nil || errors.Is(err, store.ErrNotFound)) && ev.Accession != "" {
		o, err = c.Store.OrderByAccession(ctx, c.Store.Pool, ev.Accession)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	m := &store.MPPS{SOPUID: ev.SOPUID, Status: ev.Status, Accession: ev.Accession, StudyUID: ev.StudyUID,
		CallingAE: ev.CallingAE, Alasan: ev.DiscontinueReason}
	if o != nil {
		m.OrderID = &o.ID
	}
	return c.Store.SimpanMPPS(ctx, m, raw, func(tx pgx.Tx) error {
		if o == nil {
			return store.Audit(ctx, tx, "ALAT", "MPPS_TANPA_ORDER", ev.SOPUID,
				fmt.Sprintf("%s · accession %q · RM %s", ev.Status, ev.Accession, ev.PatientID))
		}
		var dari, ke, aksi string
		switch ev.Status {
		case "IN PROGRESS":
			dari, ke, aksi = "MENUNGGU", "DIFOTO", "MPPS_MULAI"
		case "DISCONTINUED":
			dari, ke, aksi = "DIFOTO", "MENUNGGU", "MPPS_BATAL"
		case "COMPLETED":
			aksi = "MPPS_SELESAI" // status SELESAI tetap menunggu gambar benar-benar diterima
		default:
			return nil
		}
		if ke != "" {
			ok, err := c.Store.SetStatusOrder(ctx, tx, o.ID, dari, ke)
			if err != nil {
				return err
			}
			if ok {
				if err := c.enqueueStatus(ctx, tx, o, ke); err != nil {
					return err
				}
			}
		}
		detail := ev.CallingAE
		if ev.DiscontinueReason != "" {
			detail += " · alasan: " + ev.DiscontinueReason
		}
		return store.Audit(ctx, tx, "ALAT", aksi, o.Accession, detail)
	})
}

// enqueueStatus mengabari SIMRS perubahan status order (mis. sedang difoto).
func (c *Core) enqueueStatus(ctx context.Context, tx pgx.Tx, o *store.Order, status string) error {
	if c.WebhookURL(ctx) == "" {
		return nil
	}
	return c.Store.Enqueue(ctx, tx, "order.status", map[string]any{
		"event": "order.status", "accession": o.Accession, "simrs_order_id": o.SimrsOrderID,
		"no_rm": o.NoRM, "status": status, "waktu": time.Now().In(c.Cfg.Location).Format(time.RFC3339),
	})
}

// ---------- teruskan ke DICOM Router SATUSEHAT ----------

const tujuanSatusehat = "SATUSEHAT"

func (c *Core) satusehatAktif() bool { return c.Cfg.SatusehatHost != "" }

// antreSatusehat dipanggil dalam transaksi saat studi cocok dengan order.
func (c *Core) antreSatusehat(ctx context.Context, tx pgx.Tx, studyID int64) error {
	if !c.satusehatAktif() {
		return nil
	}
	return c.Store.AntreForward(ctx, tx, studyID, tujuanSatusehat)
}

// RunForward mengirim antrean ke DICOM Router; gagal dicoba ulang (10 dtk … 30 mnt, maks 40x).
func (c *Core) RunForward(ctx context.Context) {
	if !c.satusehatAktif() {
		return
	}
	c.Log.Info("penerusan ke DICOM Router SATUSEHAT aktif", "tujuan",
		fmt.Sprintf("%s@%s:%d", c.Cfg.SatusehatAE, c.Cfg.SatusehatHost, c.Cfg.SatusehatPort))
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		items, err := c.Store.ClaimForward(ctx, 3, 15*time.Minute)
		if err != nil {
			c.Log.Error("ambil antrean SATUSEHAT", "error", err)
			continue
		}
		for _, f := range items {
			dir := filepath.Join(c.Cfg.StudiesDir(), f.Folder)
			err := c.Engine.Send(ctx, dir, c.Cfg.AETitle, c.Cfg.SatusehatAE, c.Cfg.SatusehatHost, c.Cfg.SatusehatPort)
			if err != nil {
				berhenti := f.Attempts+1 >= 40
				d := backoff(f.Attempts + 1)
				c.Log.Warn("kirim ke DICOM Router gagal", "accession", f.Accession, "percobaan", f.Attempts+1, "error", err)
				_ = c.Store.ForwardGagal(ctx, f.ID, time.Now().Add(d), err.Error(), berhenti)
				continue
			}
			_ = c.Store.ForwardSelesai(ctx, f.ID)
			_ = store.Audit(ctx, c.Store.Pool, "SISTEM", "KIRIM_SATUSEHAT", f.Accession, "terkirim ke DICOM Router")
			c.Log.Info("terkirim ke DICOM Router", "accession", f.Accession)
		}
	}
}

func backoff(attempt int) time.Duration {
	d := 10 * time.Second
	for i := 1; i < attempt && d < 30*time.Minute; i++ {
		d *= 2
	}
	return min(d, 30*time.Minute)
}
