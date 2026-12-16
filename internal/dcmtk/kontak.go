package dcmtk

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Kontak: satu sambungan (asosiasi) DICOM dari alat ke bridge, dibaca dari log
// storescp / wlmscpfs / server MPPS. Dipakai halaman Perangkat.
type Kontak struct {
	Waktu    time.Time
	Layanan  string // GAMBAR, WORKLIST, MPPS
	Alamat   string // host/IP pengirim seperti yang dicatat server DICOM
	Calling  string // AE Title alat
	Called   string // AE Title yang dituju alat
	Diterima bool   // false = asosiasi ditolak (mis. AE tujuan tidak dikenal)
	Echo     bool   // hanya C-ECHO (tes koneksi)
	Jumlah   int    // GAMBAR: jumlah gambar; WORKLIST: jumlah order yang cocok
	Query    bool   // WORKLIST: alat benar-benar meminta daftar
	Aksi     string // MPPS: create / set
}

var (
	reAssocHost   = regexp.MustCompile(`^D: Association Received: (\S+)`)
	reAssocWL     = regexp.MustCompile(`^I: Association Received \(([^:]*):(.*) -> (.*)\)$`)
	reCalling     = regexp.MustCompile(`^D: Calling Application Name:\s*(.*)$`)
	reCalled      = regexp.MustCompile(`^D: Called Application Name:\s*(.*)$`)
	reMatch       = regexp.MustCompile(`Matching results: (\d+) matching record`)
	reKontakMPPS  = regexp.MustCompile(`^(?:INFO )?KONTAK mpps (\S+) (\S+) (\S+) (\S+)$`)
	tungguSelesai = 3 * time.Second
)

// pengurai membaca baris log satu proses DICOM dan mengirim Kontak lewat emit.
// Server DCMTK menangani asosiasi satu per satu, sehingga keadaan cukup satu.
// Asosiasi yang ditolak tidak diakhiri baris "Release", jadi ditutup oleh timer.
type pengurai struct {
	layanan string
	emit    func(Kontak)
	mu      sync.Mutex
	cur     *Kontak
	timer   *time.Timer
}

func newPengurai(layanan string, emit func(Kontak)) *pengurai {
	return &pengurai{layanan: layanan, emit: emit}
}

func (p *pengurai) baris(l string) {
	l = strings.TrimRight(l, "\r")
	if m := reKontakMPPS.FindStringSubmatch(l); m != nil {
		p.emit(Kontak{Waktu: time.Now(), Layanan: "MPPS", Alamat: m[1], Calling: kosongkan(m[2]), Called: kosongkan(m[3]),
			Diterima: true, Aksi: m[4], Echo: m[4] == "echo"})
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := reAssocHost.FindStringSubmatch(l); m != nil {
		p.tutup()
		p.cur = &Kontak{Waktu: time.Now(), Layanan: p.layanan, Alamat: m[1]}
		p.jadwal()
		return
	}
	if p.cur == nil {
		return
	}
	k := p.cur
	switch {
	case reAssocWL.MatchString(l):
		m := reAssocWL.FindStringSubmatch(l)
		if k.Alamat == "" {
			k.Alamat = m[1]
		}
		if k.Calling == "" {
			k.Calling = strings.TrimSpace(m[2])
		}
		if k.Called == "" {
			k.Called = strings.TrimSpace(m[3])
		}
	case reCalling.MatchString(l):
		if k.Calling == "" {
			k.Calling = strings.TrimSpace(reCalling.FindStringSubmatch(l)[1])
		}
	case reCalled.MatchString(l):
		if k.Called == "" {
			k.Called = strings.TrimSpace(reCalled.FindStringSubmatch(l)[1])
		}
	case strings.HasPrefix(l, "I: Association Acknowledged"):
		k.Diterima = true
	case strings.HasPrefix(l, "I: Received Echo Request"):
		k.Echo = true
	case strings.HasPrefix(l, "I: Received Store Request"):
		k.Jumlah++
	case reMatch.MatchString(l):
		n, _ := strconv.Atoi(reMatch.FindStringSubmatch(l)[1])
		k.Jumlah += n
		k.Query = true
	case strings.HasPrefix(l, "I: Association Release"), strings.HasPrefix(l, "I: Association Aborted"),
		strings.HasPrefix(l, "E: Association Aborted"), strings.HasPrefix(l, "I: Aborting Association"):
		p.tutup()
		return
	}
	p.jadwal()
}

// jadwal: tutup asosiasi bila tidak ada baris baru (kasus ditolak / putus).
func (p *pengurai) jadwal() {
	if p.timer != nil {
		p.timer.Stop()
	}
	cur := p.cur
	p.timer = time.AfterFunc(tungguSelesai, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.cur == cur {
			p.tutup()
		}
	})
}

// tutup: kirim kontak yang sedang berjalan. Dipanggil dengan mu terkunci.
func (p *pengurai) tutup() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.cur == nil {
		return
	}
	k := *p.cur
	p.cur = nil
	if k.Calling == "" && k.Called == "" {
		return // koneksi TCP tanpa asosiasi (mis. port scan)
	}
	p.emit(k)
}

func kosongkan(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

// barisPenting: baris log proses DCMTK yang tetap ditulis ke log bridge saat
// pengurai aktif (yang lain hanya dibaca pengurai, supaya log tidak banjir).
func barisPenting(l string) bool {
	if strings.Contains(l, "auto correction disabled") {
		return false
	}
	return strings.HasPrefix(l, "E:") || strings.HasPrefix(l, "F:") || strings.HasPrefix(l, "W:") ||
		strings.HasPrefix(l, "ERROR") || strings.HasPrefix(l, "WARNING") || strings.HasPrefix(l, "CRITICAL") ||
		strings.HasPrefix(l, "Traceback") || strings.HasPrefix(l, "  ")
}
