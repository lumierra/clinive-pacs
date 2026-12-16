// Package notify mengirim antrean (outbox) ke webhook SIMRS dan mencoba ulang bila gagal.
// Setiap percobaan kirim dicatat di log API (arah KELUAR).
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"bridge-radiologi/internal/store"
)

const maxAttempts = 30 // ±12 jam mencoba, setelah itu ditandai GAGAL dan tampil di dashboard

// MaksLogBody: isi request/balasan yang disimpan di log API dipotong sepanjang ini.
const MaksLogBody = 16 << 10

// KlienWebhook: nama tujuan di log API untuk kiriman webhook.
const KlienWebhook = "Webhook SIMRS"

type Worker struct {
	Store *store.Store
	// Conf dibaca setiap putaran, jadi URL/secret yang diubah dari halaman
	// Pengaturan langsung berlaku tanpa restart.
	Conf   func(ctx context.Context) (url, secret string)
	Log    *slog.Logger
	Client *http.Client
}

func (w *Worker) Run(ctx context.Context) {
	if w.Client == nil {
		w.Client = &http.Client{Timeout: 15 * time.Second}
	}
	url, _ := w.Conf(ctx)
	if url == "" {
		w.Log.Warn("webhook SIMRS belum diatur: hasil tidak dikirim (atur di Pengaturan › Penyedia API; SIMRS tetap bisa cek lewat API)")
	}
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.tick(ctx)
		}
	}
}

func (w *Worker) tick(ctx context.Context) {
	url, secret := w.Conf(ctx)
	if url == "" {
		return
	}
	items, err := w.Store.ClaimDue(ctx, 10, 2*time.Minute)
	if err != nil {
		w.Log.Error("ambil antrean webhook", "error", err)
		return
	}
	for _, it := range items {
		h := Kirim(ctx, w.Client, url, secret, it.Event, strconv.FormatInt(it.ID, 10), it.Payload)
		CatatLog(ctx, w.Store, w.Log, url, it.Event, it.Payload, h)
		if h.Err != nil {
			next := time.Now().Add(Backoff(it.Attempts + 1))
			gagal := it.Attempts+1 >= maxAttempts
			w.Log.Warn("webhook gagal", "id", it.ID, "percobaan", it.Attempts+1, "error", h.Err, "berhenti", gagal)
			_ = w.Store.MarkRetry(ctx, it.ID, next, h.Err.Error(), gagal)
			continue
		}
		_ = w.Store.MarkSent(ctx, it.ID)
		w.Log.Info("webhook terkirim", "id", it.ID, "event", it.Event)
	}
}

// Backoff: 10 dtk, 20, 40, ... maks 30 menit.
func Backoff(attempt int) time.Duration {
	d := 10 * time.Second
	for i := 1; i < attempt && d < 30*time.Minute; i++ {
		d *= 2
	}
	if d > 30*time.Minute {
		d = 30 * time.Minute
	}
	return d
}

// Sign menghasilkan header X-Bridge-Signature agar SIMRS bisa memastikan pesan asli dari bridge.
func Sign(secret string, ts string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "."))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// Hasil satu kali kirim webhook.
type Hasil struct {
	Status int
	Respon string
	Durasi time.Duration
	Err    error
}

// Kirim mengirim satu pesan webhook bertanda tangan. Status 2xx = berhasil.
func Kirim(ctx context.Context, client *http.Client, url, secret, event, delivery string, payload []byte) Hasil {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	mulai := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return Hasil{Err: err}
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Bridge-Event", event)
	req.Header.Set("X-Bridge-Delivery", delivery)
	req.Header.Set("X-Bridge-Timestamp", ts)
	req.Header.Set("X-Bridge-Signature", Sign(secret, ts, payload))
	resp, err := client.Do(req)
	if err != nil {
		return Hasil{Durasi: time.Since(mulai), Err: err}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, MaksLogBody))
	h := Hasil{Status: resp.StatusCode, Respon: string(body), Durasi: time.Since(mulai)}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		h.Err = fmt.Errorf("SIMRS membalas HTTP %d: %s", resp.StatusCode, potong(string(bytes.TrimSpace(body)), 300))
	}
	return h
}

// CatatLog menyimpan satu kiriman webhook ke log API (arah KELUAR).
func CatatLog(ctx context.Context, st *store.Store, log *slog.Logger, url, event string, payload []byte, h Hasil) {
	var p struct {
		Accession string `json:"accession"`
	}
	_ = json.Unmarshal(payload, &p)
	l := &store.APILog{
		Arah: "KELUAR", Klien: KlienWebhook, Method: http.MethodPost, URL: url, Event: event,
		Accession: p.Accession, Status: h.Status, DurasiMS: int(h.Durasi.Milliseconds()),
		ReqBody: potong(string(payload), MaksLogBody), RespBody: potong(h.Respon, MaksLogBody),
	}
	if h.Err != nil {
		l.Galat = potong(h.Err.Error(), 500)
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := st.InsertAPILog(cctx, l); err != nil && log != nil {
		log.Warn("catat log webhook", "error", err)
	}
}

func potong(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…[dipotong]"
}
