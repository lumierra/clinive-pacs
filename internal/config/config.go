// Package config membaca pengaturan dari environment variable dan katalog pemeriksaan.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // zona waktu tetap tersedia walau image tanpa tzdata
)

// Pemeriksaan adalah satu jenis pemeriksaan yang boleh dipesan SIMRS.
type Pemeriksaan struct {
	Kode      string `json:"kode"`       // kode yang dikirim SIMRS, mis. THORAX_PA
	Nama      string `json:"nama"`       // tampil di layar alat, mis. "Thorax PA"
	Modalitas string `json:"modalitas"`  // kode DICOM: DX, CR, CT, US, MG
	StationAE string `json:"station_ae"` // AE Title alat tujuan (boleh kosong)
	// Template awal ekspertise (opsional), mempercepat dokter untuk hasil normal.
	TemplateTemuan string `json:"template_temuan,omitempty"`
	TemplateKesan  string `json:"template_kesan,omitempty"`
	// Nonaktif: tidak bisa dipesan lagi (riwayat order tetap). Diatur dari layar Pengaturan.
	Nonaktif bool `json:"nonaktif,omitempty"`
}

type Config struct {
	HTTPAddr   string
	PublicURL  string
	ViewerAddr string // port viewer OHIF + DICOMweb, kosong = viewer nonaktif
	ViewerURL  string
	OHIFDir    string
	RSNama     string
	MPPSPort   int    // 0 = MPPS nonaktif
	MPPSPython string // interpreter python (venv pynetdicom)
	MPPSScript string
	// DICOM Router SATUSEHAT (kosong = nonaktif). Gambar yang cocok diteruskan ke sini.
	SatusehatHost string
	SatusehatPort int
	SatusehatAE   string
	RSAlamat      string
	DatabaseURL   string
	DataDir       string
	AETitle       string
	StorePort     int
	WorklistPort  int
	APIToken      string
	Secret        string
	WebhookURL    string
	DCMTKBin      string
	DCMTKDisable  bool
	QuietSeconds  int
	Location      *time.Location
	Katalog       map[string]Pemeriksaan
	KatalogList   []Pemeriksaan
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) (int, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s harus angka: %w", key, err)
	}
	return n, nil
}

// Load membaca semua pengaturan. Pengaturan wajib yang kosong menghasilkan error.
func Load() (*Config, error) {
	c := &Config{
		HTTPAddr:     env("BRIDGE_HTTP_ADDR", ":8080"),
		PublicURL:    strings.TrimRight(env("BRIDGE_PUBLIC_URL", "http://localhost:8080"), "/"),
		ViewerAddr:   env("BRIDGE_VIEWER_ADDR", ":8081"),
		ViewerURL:    strings.TrimRight(env("BRIDGE_VIEWER_URL", "http://localhost:8081"), "/"),
		OHIFDir:      env("BRIDGE_OHIF_DIR", "/ohif"),
		RSNama:       env("BRIDGE_RS_NAMA", "RUMAH SAKIT"),
		RSAlamat:     env("BRIDGE_RS_ALAMAT", ""),
		MPPSPython:   env("BRIDGE_MPPS_PYTHON", "/opt/mpps/bin/python"),
		MPPSScript:   env("BRIDGE_MPPS_SCRIPT", "/app/mpps_scp.py"),
		SatusehatAE:  env("BRIDGE_SATUSEHAT_AE", "DCMROUTER"),
		DatabaseURL:  env("BRIDGE_DATABASE_URL", ""),
		DataDir:      env("BRIDGE_DATA_DIR", "./data"),
		AETitle:      env("BRIDGE_AE_TITLE", "BRIDGE"),
		APIToken:     env("BRIDGE_API_TOKEN", ""),
		Secret:       env("BRIDGE_SECRET", ""),
		WebhookURL:   env("BRIDGE_WEBHOOK_URL", ""),
		DCMTKBin:     env("BRIDGE_DCMTK_BIN", ""),
		DCMTKDisable: env("BRIDGE_DCMTK_DISABLE", "") == "1",
	}
	var err error
	if c.StorePort, err = envInt("BRIDGE_STORE_PORT", 11112); err != nil {
		return nil, err
	}
	if c.WorklistPort, err = envInt("BRIDGE_WORKLIST_PORT", 11113); err != nil {
		return nil, err
	}
	if c.QuietSeconds, err = envInt("BRIDGE_INGEST_QUIET_SECONDS", 20); err != nil {
		return nil, err
	}
	if c.MPPSPort, err = envInt("BRIDGE_MPPS_PORT", 11114); err != nil {
		return nil, err
	}
	if r := env("BRIDGE_SATUSEHAT_ROUTER", ""); r != "" { // host:port
		host, port, ok := strings.Cut(r, ":")
		p, perr := strconv.Atoi(port)
		if !ok || host == "" || perr != nil {
			return nil, errors.New("BRIDGE_SATUSEHAT_ROUTER harus berformat host:port, mis. 192.168.10.7:11112")
		}
		c.SatusehatHost, c.SatusehatPort = host, p
	}
	if c.Location, err = time.LoadLocation(env("BRIDGE_TZ", "Asia/Jakarta")); err != nil {
		return nil, fmt.Errorf("BRIDGE_TZ: %w", err)
	}

	var missing []string
	if c.DatabaseURL == "" {
		missing = append(missing, "BRIDGE_DATABASE_URL")
	}
	if len(c.APIToken) < 24 {
		missing = append(missing, "BRIDGE_API_TOKEN (min 24 karakter)")
	}
	if len(c.Secret) < 32 {
		missing = append(missing, "BRIDGE_SECRET (min 32 karakter)")
	}
	if len(c.AETitle) > 16 {
		return nil, errors.New("BRIDGE_AE_TITLE maksimal 16 karakter")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("pengaturan wajib belum diisi: %s", strings.Join(missing, ", "))
	}

	if c.DataDir, err = filepath.Abs(c.DataDir); err != nil {
		return nil, err
	}
	if err := c.loadKatalog(env("BRIDGE_KATALOG", "./pemeriksaan.json")); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) loadKatalog(path string) error {
	// File ini hanya isi awal: setelah tabel katalog di database berisi, katalog diatur dari layar.
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("katalog pemeriksaan %s: %w", path, err)
	}
	var list []Pemeriksaan
	if err := json.Unmarshal(b, &list); err != nil {
		return fmt.Errorf("katalog pemeriksaan %s: %w", path, err)
	}
	c.Katalog = map[string]Pemeriksaan{}
	for _, p := range list {
		p.Kode = strings.ToUpper(strings.TrimSpace(p.Kode))
		p.Modalitas = strings.ToUpper(strings.TrimSpace(p.Modalitas))
		if p.Kode == "" || p.Nama == "" || p.Modalitas == "" {
			return fmt.Errorf("katalog: kode, nama, modalitas wajib diisi (%+v)", p)
		}
		if _, dup := c.Katalog[p.Kode]; dup {
			return fmt.Errorf("katalog: kode %s ganda", p.Kode)
		}
		c.Katalog[p.Kode] = p
		c.KatalogList = append(c.KatalogList, p)
	}
	return nil
}

// Path folder data.
func (c *Config) WorklistDir() string { return filepath.Join(c.DataDir, "worklist", c.AETitle) }
func (c *Config) IncomingDir() string { return filepath.Join(c.DataDir, "incoming") }
func (c *Config) StudiesDir() string  { return filepath.Join(c.DataDir, "studies") }
func (c *Config) MPPSDir() string     { return filepath.Join(c.DataDir, "mpps") }
func (c *Config) TmpDir() string      { return filepath.Join(c.DataDir, "tmp") }
