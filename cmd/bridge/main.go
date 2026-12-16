// Bridge Radiologi: jembatan antara SIMRS dan alat radiologi (DICOM via DCMTK).
//
//	bridge serve                      jalankan server (API, dashboard, DCMTK, worker)
//	bridge migrate                    jalankan migrasi database saja
//	bridge user <username> <nama> [--role ADMIN|RADIOGRAFER|DOKTER] [--sip NOMOR]
//	                                  buat/ubah user dashboard (password dibaca dari stdin)
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"bridge-radiologi/internal/config"
	"bridge-radiologi/internal/core"
	"bridge-radiologi/internal/dcmtk"
	"bridge-radiologi/internal/notify"
	"bridge-radiologi/internal/store"
	"bridge-radiologi/internal/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(log)
	case "migrate":
		err = withStore(func(ctx context.Context, _ *config.Config, st *store.Store) error { return nil })
	case "user":
		err = userCmd(os.Args[2:])
	default:
		err = fmt.Errorf("perintah tidak dikenal %q (pakai: serve | migrate | user)", cmd)
	}
	if err != nil {
		log.Error("berhenti", "error", err)
		os.Exit(1)
	}
}

func withStore(fn func(ctx context.Context, cfg *config.Config, st *store.Store) error) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	return fn(ctx, cfg, st)
}

func userCmd(args []string) error {
	role, sip := "ADMIN", ""
	var pos []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--role":
			if i+1 < len(args) {
				role = strings.ToUpper(args[i+1])
				i++
			}
		case "--sip":
			if i+1 < len(args) {
				sip = args[i+1]
				i++
			}
		default:
			pos = append(pos, args[i])
		}
	}
	if len(pos) < 2 {
		return errors.New(`pakai: bridge user <username> <nama lengkap> [--role ADMIN|RADIOGRAFER|DOKTER] [--sip NOMOR]`)
	}
	if role != "ADMIN" && role != "RADIOGRAFER" && role != "DOKTER" {
		return errors.New("role harus ADMIN, RADIOGRAFER, atau DOKTER")
	}
	return withStore(func(ctx context.Context, _ *config.Config, st *store.Store) error {
		fmt.Fprint(os.Stderr, "Password baru: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return err
		}
		pass := strings.TrimRight(line, "\r\n")
		if len(pass) < 10 {
			return errors.New("password minimal 10 karakter")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		if err := st.CreateUser(ctx, pos[0], strings.Join(pos[1:], " "), string(hash), role, sip); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "User", pos[0], "("+role+") disimpan.")
		return nil
	})
}

func serve(log *slog.Logger) error {
	return withStore(func(_ context.Context, cfg *config.Config, st *store.Store) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		for _, d := range []string{cfg.IncomingDir(), cfg.StudiesDir(), cfg.WorklistDir(), cfg.TmpDir(),
			filepath.Join(cfg.MPPSDir(), "events"), filepath.Join(cfg.MPPSDir(), "state")} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
		engine := &dcmtk.DCMTK{Bin: cfg.DCMTKBin, WorklistDir: cfg.WorklistDir()}
		c := &core.Core{Cfg: cfg, Store: st, Engine: engine, Log: log}
		if err := c.MuatKatalog(ctx); err != nil {
			return fmt.Errorf("katalog pemeriksaan: %w", err)
		}
		if err := c.MuatPencocokan(ctx); err != nil {
			return err
		}
		if err := c.MuatFormatWorklist(ctx); err != nil {
			return err
		}
		if err := c.SinkronAEAlias(ctx); err != nil {
			log.Error("AE cadangan gagal disiapkan", "error", err)
		}
		if len(c.KatalogAktif()) == 0 {
			log.Warn("katalog pemeriksaan kosong: isi di Pengaturan › Katalog Pemeriksaan sebelum menerima order")
		}

		var sup *dcmtk.Supervisor
		if cfg.DCMTKDisable {
			log.Warn("BRIDGE_DCMTK_DISABLE=1: server DICOM tidak dijalankan (mode pengembangan)")
		} else {
			sup = dcmtk.NewSupervisor(engine, log)
			sup.OnKontak = c.PencatatKontak(ctx)
			if err := sup.Start(ctx, cfg.AETitle, filepath.Dir(cfg.WorklistDir()), cfg.WorklistPort, cfg.IncomingDir(), cfg.StorePort); err != nil {
				return err
			}
			// samakan file worklist dengan database (mis. setelah server mati lama)
			if err := c.ResyncWorklist(ctx, cfg.WorklistDir(), func() ([]string, error) {
				m, err := filepath.Glob(filepath.Join(cfg.WorklistDir(), "*.wl"))
				for i := range m {
					m[i] = strings.TrimSuffix(filepath.Base(m[i]), ".wl")
				}
				return m, err
			}); err != nil {
				log.Error("sinkron worklist gagal", "error", err)
			}
			if cfg.MPPSPort > 0 {
				sup.StartMPPS(ctx, cfg.MPPSPython, cfg.MPPSScript, cfg.AETitle, cfg.MPPSPort, cfg.MPPSDir())
			}
		}

		// loop penerimaan gambar
		go func() {
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					c.SweepIncoming(ctx)
					if cfg.MPPSPort > 0 {
						c.SweepMPPS(ctx)
					}
				}
			}
		}()
		go c.BackfillSeries(ctx)
		go c.RunForward(ctx)
		go (&notify.Worker{Store: st, Conf: c.WebhookConf, Log: log}).Run(ctx)
		// log API disimpan 90 hari
		go func() {
			t := time.NewTicker(6 * time.Hour)
			defer t.Stop()
			for {
				if n, err := st.PurgeAPILog(ctx, time.Now().AddDate(0, 0, -90)); err != nil {
					log.Warn("bersihkan log API", "error", err)
				} else if n > 0 {
					log.Info("log API lama dihapus", "jumlah", n)
				}
				if n, err := st.PurgeKontak(ctx, time.Now().AddDate(0, 0, -90)); err != nil {
					log.Warn("bersihkan riwayat sambungan alat", "error", err)
				} else if n > 0 {
					log.Info("riwayat sambungan alat lama dihapus", "jumlah", n)
				}
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}()

		srv, err := web.New(c, sup, log)
		if err != nil {
			return err
		}
		httpSrv := &http.Server{
			Addr: cfg.HTTPAddr, Handler: srv.Handler(),
			ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second,
		}
		errCh := make(chan error, 2)
		var viewerSrv *http.Server
		if cfg.ViewerAddr != "" {
			if _, err := os.Stat(filepath.Join(cfg.OHIFDir, "index.html")); err != nil {
				log.Warn("file OHIF tidak ditemukan, viewer nonaktif", "dir", cfg.OHIFDir)
				cfg.ViewerAddr = ""
			} else {
				viewerSrv = &http.Server{Addr: cfg.ViewerAddr, Handler: srv.ViewerHandler(),
					ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
				go func() {
					log.Info("viewer OHIF berjalan", "http", cfg.ViewerAddr)
					errCh <- viewerSrv.ListenAndServe()
				}()
			}
		}
		go func() {
			log.Info("bridge berjalan", "http", cfg.HTTPAddr, "ae", cfg.AETitle,
				"port_gambar", cfg.StorePort, "port_worklist", cfg.WorklistPort)
			errCh <- httpSrv.ListenAndServe()
		}()
		select {
		case err := <-errCh:
			return err
		case <-ctx.Done():
		}
		log.Info("mematikan server…")
		shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if viewerSrv != nil {
			_ = viewerSrv.Shutdown(shutCtx)
		}
		return httpSrv.Shutdown(shutCtx)
	})
}
