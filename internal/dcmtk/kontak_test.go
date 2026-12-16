package dcmtk

import (
	"sync"
	"testing"
	"time"
)

type tampung struct {
	mu sync.Mutex
	k  []Kontak
}

func (t *tampung) emit(k Kontak) { t.mu.Lock(); t.k = append(t.k, k); t.mu.Unlock() }
func (t *tampung) semua() []Kontak {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Kontak(nil), t.k...)
}

func suap(p *pengurai, baris ...string) {
	for _, l := range baris {
		p.baris(l)
	}
}

func TestPenguraiStore(t *testing.T) {
	var tp tampung
	p := newPengurai("GAMBAR", tp.emit)
	suap(p,
		"D: Association Received: 10.0.0.9",
		"I: Association Received",
		"D: Calling Application Name:    ALAT-DX1",
		"D: Called Application Name:     BRIDGE",
		"D: Calling Application Name:    ALAT-DX1",
		"I: Association Acknowledged (Max Send PDV: 16372)",
		"I: Received Store Request (MsgID 1, DX)",
		"I: Received Store Request (MsgID 2, DX)",
		"I: Association Release",
		// asosiasi kedua: hanya echo
		"D: Association Received: localhost",
		"D: Calling Application Name:    ALAT2",
		"D: Called Application Name:     BRIDGE",
		"I: Association Acknowledged (Max Send PDV: 16372)",
		"I: Received Echo Request (MsgID 1)",
		"I: Association Release",
	)
	k := tp.semua()
	if len(k) != 2 {
		t.Fatalf("kontak = %d, mau 2: %+v", len(k), k)
	}
	if a := k[0]; a.Alamat != "10.0.0.9" || a.Calling != "ALAT-DX1" || a.Called != "BRIDGE" || !a.Diterima || a.Jumlah != 2 || a.Echo {
		t.Errorf("kontak 1 salah: %+v", a)
	}
	if b := k[1]; b.Calling != "ALAT2" || !b.Echo || b.Jumlah != 0 || !b.Diterima {
		t.Errorf("kontak 2 salah: %+v", b)
	}
}

func TestPenguraiWorklistDitolak(t *testing.T) {
	lama := tungguSelesai
	tungguSelesai = 50 * time.Millisecond
	defer func() { tungguSelesai = lama }()

	var tp tampung
	p := newPengurai("WORKLIST", tp.emit)
	suap(p,
		"D: Association Received: 10.0.0.9",
		"I: Association Received (10.0.0.9:ALAT-DX1 -> PACSLAMA)",
		"D: Calling Application Name:    ALAT-DX1",
		"D: Called Application Name:     PACSLAMA",
	)
	time.Sleep(200 * time.Millisecond)
	suap(p,
		"D: Association Received: 10.0.0.9",
		"I: Association Received (10.0.0.9:ALAT-DX1 -> BRIDGE)",
		"I: Association Acknowledged (Max Send PDV: 16372)",
		"I: Matching results: 3 matching records found in worklist files",
		"I: Association Release",
	)
	k := tp.semua()
	if len(k) != 2 {
		t.Fatalf("kontak = %d, mau 2: %+v", len(k), k)
	}
	if a := k[0]; a.Diterima || a.Called != "PACSLAMA" || a.Calling != "ALAT-DX1" {
		t.Errorf("asosiasi ditolak salah: %+v", a)
	}
	if b := k[1]; !b.Diterima || !b.Query || b.Jumlah != 3 || b.Called != "BRIDGE" {
		t.Errorf("query worklist salah: %+v", b)
	}
}

func TestPenguraiMPPS(t *testing.T) {
	var tp tampung
	p := newPengurai("MPPS", tp.emit)
	suap(p, "INFO server MPPS berjalan AE=BRIDGE port=11114", "INFO KONTAK mpps 10.0.0.9 ALAT-DX1 BRIDGE create",
		"INFO KONTAK mpps 10.0.0.9 ALAT-DX1 BRIDGE echo")
	k := tp.semua()
	if len(k) != 2 || k[0].Echo || !k[1].Echo || k[0].Aksi != "create" || k[0].Alamat != "10.0.0.9" || k[0].Calling != "ALAT-DX1" || k[0].Layanan != "MPPS" {
		t.Fatalf("MPPS salah: %+v", k)
	}
}

func TestBarisPenting(t *testing.T) {
	for l, mau := range map[string]bool{
		"D: Association Received: x":                     false,
		"I: Association Acknowledged":                    false,
		"W: (notice: dcmdata auto correction disabled.)": false,
		"E: cannot listen on port 11112":                 true,
		"W: some warning":                                true,
	} {
		if barisPenting(l) != mau {
			t.Errorf("barisPenting(%q) != %v", l, mau)
		}
	}
}
