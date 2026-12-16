package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"bridge-radiologi/internal/store"
)

// Pencocokan otomatis gambar → order berdasarkan No RM.
//
// Urutan pencocokan saat gambar masuk:
//  1. Study Instance UID (dari worklist bridge)
//  2. Accession Number
//  3. No RM (aturan di file ini): dipakai bila alat mengambil worklist dari
//     sistem lain, sehingga UID/accession di gambar bukan buatan bridge.
//
// No RM dicocokkan setelah dinormalkan (huruf besar, hanya huruf/angka, nol di
// depan diabaikan), jadi "0-12-34-56", "0123456" dan "12-34-56" dianggap sama.
// Gambar hanya dicocokkan otomatis bila tepat SATU order aktif yang memenuhi
// syarat; selebihnya masuk Gambar Nyasar dengan saran order.

const KunciPencocokan = "pencocokan_gambar"

type Pencocokan struct {
	Aktif        bool `json:"aktif"`
	JendelaJam   int  `json:"jendela_jam"`       // selisih maksimum jadwal order dan waktu foto
	CekModalitas bool `json:"cek_modalitas"`     // modalitas gambar harus serasi dengan order
	NolDepan     bool `json:"abaikan_nol_depan"` // "0123" = "123"
}

func PencocokanBawaan() Pencocokan {
	return Pencocokan{Aktif: true, JendelaJam: 24, CekModalitas: true, NolDepan: true}
}

var jendelaSah = []int{6, 12, 24, 48, 72}

func (p *Pencocokan) Rapikan() error {
	for _, j := range jendelaSah {
		if p.JendelaJam == j {
			return nil
		}
	}
	return fmt.Errorf("rentang waktu harus salah satu dari 6, 12, 24, 48, atau 72 jam")
}

func (c *Core) MuatPencocokan(ctx context.Context) error {
	p := PencocokanBawaan()
	nilai, ada, err := c.Store.Pengaturan(ctx, KunciPencocokan)
	if err != nil {
		return err
	}
	if ada {
		if err := json.Unmarshal([]byte(nilai), &p); err != nil {
			return fmt.Errorf("aturan pencocokan tersimpan rusak: %w", err)
		}
		if err := p.Rapikan(); err != nil {
			return fmt.Errorf("aturan pencocokan tersimpan tidak valid: %w", err)
		}
	}
	c.katMu.Lock()
	c.cocok = &p
	c.katMu.Unlock()
	return nil
}

func (c *Core) AturanPencocokan() Pencocokan {
	c.katMu.RLock()
	defer c.katMu.RUnlock()
	if c.cocok == nil {
		return PencocokanBawaan()
	}
	return *c.cocok
}

func (c *Core) SimpanPencocokan(ctx context.Context, p Pencocokan, oleh string) error {
	if err := p.Rapikan(); err != nil {
		return err
	}
	b, _ := json.Marshal(p)
	if err := c.Store.SetPengaturan(ctx, KunciPencocokan, string(b), oleh); err != nil {
		return err
	}
	return c.MuatPencocokan(ctx)
}

// NormRM: bentuk No RM untuk dibandingkan.
func NormRM(s string, nolDepan bool) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if nolDepan {
		if t := strings.TrimLeft(out, "0"); t != "" || out == "" {
			out = t
		} else {
			out = "0"
		}
	}
	return out
}

// SamaRM: dua No RM dianggap pasien yang sama.
func (p Pencocokan) SamaRM(a, b string) bool {
	na, nb := NormRM(a, p.NolDepan), NormRM(b, p.NolDepan)
	return na != "" && na == nb
}

// kelompok modalitas yang dianggap serasi (rontgen DR/CR sering tertukar
// karena pengalihan kode modalitas di worklist)
var kelompokModalitas = map[string]string{"DX": "XR", "CR": "XR", "DR": "XR"}

func ModalitasSerasi(gambar, order string) bool {
	g, o := strings.ToUpper(strings.TrimSpace(gambar)), strings.ToUpper(strings.TrimSpace(order))
	if g == "" || o == "" || g == o || g == "OT" {
		return true
	}
	kg, ok1 := kelompokModalitas[g]
	ko, ok2 := kelompokModalitas[o]
	return ok1 && ok2 && kg == ko
}

// waktuFoto: StudyDate+StudyTime gambar dalam zona RS; bila kosong/rusak, sekarang.
func (c *Core) waktuFoto(tgl, jam string) time.Time {
	tgl = strings.TrimSpace(tgl)
	if len(tgl) != 8 {
		return time.Now()
	}
	jam = strings.TrimSpace(jam)
	if i := strings.IndexByte(jam, '.'); i >= 0 {
		jam = jam[:i]
	}
	jam = strings.ReplaceAll(jam, ":", "")
	if jam == "" {
		jam = "120000" // jam tidak diketahui: tengah hari
	}
	for len(jam) < 6 {
		jam += "0"
	}
	t, err := time.ParseInLocation("20060102150405", tgl+jam[:6], c.Cfg.Location)
	if err != nil {
		t, err = time.ParseInLocation("20060102", tgl, c.Cfg.Location)
		if err != nil {
			return time.Now()
		}
		t = t.Add(12 * time.Hour) // jam tidak diketahui: tengah hari
	}
	return t
}

// Kandidat: order aktif (MENUNGGU/DIFOTO) yang cocok dengan No RM & modalitas
// gambar dalam rentang waktu aturan. Dipakai saat gambar masuk, untuk saran di
// Gambar Nyasar, dan simulasi di Pengaturan.
func (c *Core) Kandidat(ctx context.Context, p Pencocokan, noRM, modalitas string, waktu time.Time) ([]*store.Order, error) {
	if NormRM(noRM, p.NolDepan) == "" {
		return nil, nil
	}
	j := time.Duration(p.JendelaJam) * time.Hour
	list, err := c.Store.OrdersAktifRentang(ctx, waktu.Add(-j), waktu.Add(j))
	if err != nil {
		return nil, err
	}
	var out []*store.Order
	for _, o := range list {
		if !p.SamaRM(o.NoRM, noRM) {
			continue
		}
		if p.CekModalitas && !ModalitasSerasi(modalitas, o.Modalitas) {
			continue
		}
		out = append(out, o)
	}
	return out, nil
}

func daftarAcc(list []*store.Order) string {
	acc := make([]string, 0, len(list))
	for i, o := range list {
		if i == 5 {
			acc = append(acc, "…")
			break
		}
		acc = append(acc, o.Accession)
	}
	return strings.Join(acc, ", ")
}

// CocokkanNyasarUntukOrder: order yang dibuat SETELAH pasien difoto (mis. IGD)
// mencari gambar nyasar miliknya. Dicocokkan otomatis hanya bila satu-satunya
// gambar nyasar yang cocok, dan order ini satu-satunya kandidat gambar itu.
// Dijalankan di belakang layar setelah order baru tersimpan.
func (c *Core) CocokkanNyasarUntukOrder(ctx context.Context, o *store.Order) {
	p := c.AturanPencocokan()
	if !p.Aktif || o == nil || o.Status != "MENUNGGU" {
		return
	}
	list, err := c.Store.StudiesNyasar(ctx)
	if err != nil {
		c.Log.Warn("cari gambar nyasar untuk order baru", "accession", o.Accession, "error", err)
		return
	}
	j := time.Duration(p.JendelaJam) * time.Hour
	var cocok []*store.Study
	for _, st := range list {
		if !p.SamaRM(st.PatientID, o.NoRM) || (p.CekModalitas && !ModalitasSerasi(st.Modalitas, o.Modalitas)) {
			continue
		}
		if d := st.ReceivedAt.Sub(o.Jadwal); d > j || d < -j {
			continue
		}
		cocok = append(cocok, st)
	}
	if len(cocok) != 1 {
		if len(cocok) > 1 {
			c.Log.Info("order baru cocok dengan beberapa gambar nyasar, pilih manual", "accession", o.Accession, "jumlah", len(cocok))
		}
		return
	}
	st := cocok[0]
	cands, err := c.Kandidat(ctx, p, st.PatientID, st.Modalitas, st.ReceivedAt)
	if err != nil || len(cands) != 1 || cands[0].ID != o.ID {
		return
	}
	if err := c.cocokkanStudi(ctx, st, o, "OTOMATIS", "COCOK_OTOMATIS_RM"); err != nil {
		c.Log.Warn("cocok otomatis gambar nyasar gagal", "accession", o.Accession, "studi", st.StudyUID, "error", err)
		return
	}
	c.Log.Info("gambar nyasar dicocokkan otomatis ke order baru lewat No RM", "accession", o.Accession, "studi", st.StudyUID)
}
