// Package notify mengirim antrean (outbox) ke webhook SIMRS dan mencoba ulang bila gagal.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"bridge-radiologi/internal/store"
)

const maxAttempts = 30 // ±12 jam mencoba, setelah itu ditandai GAGAL dan tampil di dashboard

type Worker struct {
	Store  *store.Store
	URL    string
	Secret string
	Log    *slog.Logger
	Client *http.Client
}

func (w *Worker) Run(ctx context.Context) {
	if w.URL == "" {
		w.Log.Warn("BRIDGE_WEBHOOK_URL kosong: hasil tidak dikirim ke SIMRS (SIMRS bisa cek lewat API)")
		return
	}
	if w.Client == nil {
		w.Client = &http.Client{Timeout: 15 * time.Second}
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
	items, err := w.Store.ClaimDue(ctx, 10, 2*time.Minute)
	if err != nil {
		w.Log.Error("ambil antrean webhook", "error", err)
		return
	}
	for _, it := range items {
		if err := w.send(ctx, it); err != nil {
			next := time.Now().Add(Backoff(it.Attempts + 1))
			gagal := it.Attempts+1 >= maxAttempts
			w.Log.Warn("webhook gagal", "id", it.ID, "percobaan", it.Attempts+1, "error", err, "berhenti", gagal)
			_ = w.Store.MarkRetry(ctx, it.ID, next, err.Error(), gagal)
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

func (w *Worker) send(ctx context.Context, it *store.OutboxItem) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(it.Payload))
	if err != nil {
		return err
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Bridge-Event", it.Event)
	req.Header.Set("X-Bridge-Delivery", strconv.FormatInt(it.ID, 10))
	req.Header.Set("X-Bridge-Timestamp", ts)
	req.Header.Set("X-Bridge-Signature", Sign(w.Secret, ts, it.Payload))
	resp, err := w.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("SIMRS membalas HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(body))
	}
	return nil
}
