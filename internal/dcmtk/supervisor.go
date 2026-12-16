package dcmtk

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"
)

// ProcStatus ditampilkan di dashboard.
type ProcStatus struct {
	Nama     string
	Port     int
	Jalan    bool
	Restart  int
	Sejak    time.Time
	ErrAkhir string
}

// Supervisor menjalankan server DICOM milik DCMTK dan menyalakan ulang bila mati.
type Supervisor struct {
	d     *DCMTK
	log   *slog.Logger
	mu    sync.Mutex
	procs map[string]*ProcStatus

	// OnKontak (boleh nil) menerima setiap sambungan alat yang terbaca dari log
	// server DICOM. Diisi sebelum Start.
	OnKontak func(Kontak)
}

func NewSupervisor(d *DCMTK, log *slog.Logger) *Supervisor {
	return &Supervisor{d: d, log: log, procs: map[string]*ProcStatus{}}
}

// Start menjalankan:
//   - wlmscpfs: melayani pertanyaan worklist dari alat (C-FIND MWL)
//   - storescp: menerima gambar dari alat (C-STORE), disimpan per studi di folder incoming
func (s *Supervisor) Start(ctx context.Context, ae string, worklistRoot string, worklistPort int, incoming string, storePort int) error {
	if err := s.d.EnsureWorklistDir(); err != nil {
		return err
	}
	if err := os.MkdirAll(incoming, 0o755); err != nil {
		return err
	}
	// -d: log rinci dibaca pengurai (alamat & AE alat); yang ditulis ke log
	// bridge hanya peringatan/galat.
	go s.keep(ctx, "worklist (wlmscpfs)", "WORKLIST", worklistPort, "wlmscpfs",
		"-d", "-dfr", "-dfp", worklistRoot, itoa(worklistPort))
	go s.keep(ctx, "terima gambar (storescp)", "GAMBAR", storePort, "storescp",
		"-d", "-aet", ae, "-od", incoming, "-su", "st", itoa(storePort))
	return nil
}

// StartMPPS menjalankan server MPPS (pynetdicom) dengan pola yang sama.
func (s *Supervisor) StartMPPS(ctx context.Context, python, script, ae string, port int, dir string) {
	go s.keep(ctx, "status alat (MPPS)", "MPPS", port, python, script, "--ae", ae, "--port", itoa(port), "--dir", dir)
}

func (s *Supervisor) keep(ctx context.Context, nama, layanan string, port int, prog string, args ...string) {
	var pg *pengurai
	if s.OnKontak != nil {
		pg = newPengurai(layanan, s.OnKontak)
	}
	st := &ProcStatus{Nama: nama, Port: port}
	s.mu.Lock()
	s.procs[nama] = st
	s.mu.Unlock()

	backoff := time.Second
	for ctx.Err() == nil {
		c := s.d.cmd(ctx, prog, args...)
		pr, pw := io.Pipe()
		c.Stdout, c.Stderr = pw, pw
		go func() {
			sc := bufio.NewScanner(pr)
			for sc.Scan() {
				l := sc.Text()
				if pg == nil {
					s.log.Info(l, "proses", prog)
					continue
				}
				pg.baris(l)
				// DCMTK berjalan dengan -d: hanya peringatan/galat yang ditulis.
				// MPPS (Python) tetap ditulis kecuali baris KONTAK.
				if layanan == "MPPS" {
					if !reKontakMPPS.MatchString(l) {
						s.log.Info(l, "proses", prog)
					}
				} else if barisPenting(l) {
					s.log.Info(l, "proses", prog)
				}
			}
		}()
		mulai := time.Now()
		err := c.Start()
		if err == nil {
			s.set(st, func() { st.Jalan, st.Sejak, st.ErrAkhir = true, mulai, "" })
			s.log.Info("proses DCMTK berjalan", "proses", prog, "port", port)
			err = c.Wait()
		}
		pw.Close()
		if ctx.Err() != nil {
			return
		}
		msg := "berhenti tanpa error"
		if err != nil {
			msg = err.Error()
		}
		s.log.Error("proses DCMTK mati, dinyalakan ulang", "proses", prog, "error", msg)
		s.set(st, func() { st.Jalan, st.ErrAkhir = false, msg; st.Restart++ })
		if time.Since(mulai) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (s *Supervisor) set(st *ProcStatus, f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

func (s *Supervisor) Status() []ProcStatus {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ProcStatus, 0, len(s.procs))
	for _, p := range s.procs {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nama < out[j].Nama })
	return out
}

func itoa(n int) string { return strconv.Itoa(n) }
