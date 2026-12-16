package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"bridge-radiologi/internal/notify"
	"bridge-radiologi/internal/store"
)

// API untuk SIMRS/RME: cek token, lalu catat setiap request ke log API (arah MASUK).

// KlienEnv: nama di log untuk token lama BRIDGE_API_TOKEN dari .env.
const KlienEnv = "Token bawaan (.env)"

// Token klien: "brg_" + 48 karakter hex. Yang disimpan hanya hash SHA-256-nya.
func buatToken() (token, awal string) {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	token = "brg_" + hex.EncodeToString(b)
	return token, token[:10]
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// klienDari menentukan pemilik token. ok=false bila token salah atau klien nonaktif.
func (s *Server) klienDari(r *http.Request) (nama string, id int64, ok bool) {
	tok, adaBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	tok = strings.TrimSpace(tok)
	if !adaBearer || tok == "" {
		return "", 0, false
	}
	if env := s.Core.Cfg.APIToken; env != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(env)) == 1 {
		return KlienEnv, 0, true
	}
	k, err := s.Core.Store.APIKlienByHash(r.Context(), hashToken(tok))
	if err != nil {
		return "", 0, false
	}
	return k.Nama, k.ID, true
}

// perekam menyimpan status dan potongan awal balasan untuk log.
type perekam struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
	ukuran int
}

func (p *perekam) WriteHeader(code int) {
	if p.status == 0 {
		p.status = code
	}
	p.ResponseWriter.WriteHeader(code)
}

func (p *perekam) Write(b []byte) (int, error) {
	if p.status == 0 {
		p.status = http.StatusOK
	}
	if sisa := notify.MaksLogBody - p.buf.Len(); sisa > 0 {
		p.buf.Write(b[:min(len(b), sisa)])
	}
	p.ukuran += len(b)
	return p.ResponseWriter.Write(b)
}

// teksBody: isi untuk log. Data biner (gambar, zip) cukup dicatat jenis dan ukurannya.
func teksBody(ctype string, isi []byte, total int) string {
	if total == 0 {
		return ""
	}
	ct := strings.ToLower(ctype)
	if ct != "" && !strings.Contains(ct, "json") && !strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "x-www-form-urlencoded") {
		return "[data biner " + ukuranTeks(total) + ", " + ctype + "]"
	}
	t := string(isi)
	if total > len(isi) {
		t += "…[dipotong, total " + ukuranTeks(total) + "]"
	}
	return t
}

func ukuranTeks(n int) string {
	switch {
	case n >= 1<<20:
		return strings.Replace(fmt.Sprintf("%.1f MB", float64(n)/(1<<20)), ".", ",", 1)
	case n >= 1<<10:
		return strings.Replace(fmt.Sprintf("%.1f KB", float64(n)/(1<<10)), ".", ",", 1)
	}
	return fmt.Sprintf("%d byte", n)
}

// api: wajib token Bearer yang sah; setiap request (termasuk yang ditolak) dicatat.
func (s *Server) api(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mulai := time.Now()
		ip := clientIP(r)

		// salin isi request (maks. 1 MB dibaca untuk log), lalu kembalikan utuh ke handler
		var reqIsi []byte
		reqTotal := 0
		if r.Body != nil && r.Method != http.MethodGet {
			head, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			reqTotal = len(head)
			r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(head), r.Body))
			reqIsi = head[:min(len(head), notify.MaksLogBody)]
			if reqTotal == 1<<20 {
				reqTotal = -1 // lebih dari 1 MB
			}
		}

		rec := &perekam{ResponseWriter: w}
		nama, id, ok := s.klienDari(r)
		galatLog := ""
		if !ok {
			nama = "(token tidak sah)"
			galatLog = "token API tidak valid atau klien nonaktif"
			writeJSON(rec, http.StatusUnauthorized, map[string]any{"error": "token API tidak valid"})
		} else {
			if id > 0 {
				_ = s.Core.Store.CatatPakaiKlien(r.Context(), id, ip)
			}
			h(rec, r)
		}

		acc := r.PathValue("acc")
		if acc == "" && rec.status >= 200 && rec.status < 300 {
			var p struct {
				Accession string `json:"accession"`
			}
			if json.Unmarshal(rec.buf.Bytes(), &p) == nil {
				acc = p.Accession
			}
		}
		if acc == "" && len(reqIsi) > 0 {
			var p struct {
				Accession string `json:"accession"`
			}
			if json.Unmarshal(reqIsi, &p) == nil {
				acc = p.Accession
			}
		}
		if galatLog == "" && rec.status >= 400 {
			var p struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(rec.buf.Bytes(), &p) == nil {
				galatLog = p.Error
			}
			if galatLog == "" {
				galatLog = http.StatusText(rec.status)
			}
		}
		reqTeks := ""
		if reqTotal != 0 {
			n := reqTotal
			if n < 0 {
				n = 1 << 20
			}
			reqTeks = teksBody(r.Header.Get("Content-Type"), reqIsi, n)
		}
		l := &store.APILog{
			Arah: "MASUK", Klien: nama, Method: r.Method, URL: r.URL.RequestURI(), Accession: acc,
			Status: rec.status, DurasiMS: int(time.Since(mulai).Milliseconds()), IP: ip,
			ReqBody:  reqTeks,
			RespBody: teksBody(rec.Header().Get("Content-Type"), rec.buf.Bytes(), rec.ukuran),
			Galat:    galatLog,
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if err := s.Core.Store.InsertAPILog(ctx, l); err != nil {
			s.Log.Warn("catat log API", "error", err)
		}
	})
}
