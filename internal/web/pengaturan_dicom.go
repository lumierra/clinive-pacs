package web

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"bridge-radiologi/internal/dcmtk"
	"bridge-radiologi/internal/store"
)

type layananDICOM struct {
	Fungsi, Ket, Ikon string
	Port              int
	Status            *dcmtk.ProcStatus
}

type ipHost struct {
	IP, Kartu string
	Utama     bool
}

// ipKomputer: alamat IPv4 komputer bridge (tanpa jaringan internal Docker).
func ipKomputer(publik string) []ipHost {
	hostPublik := ""
	if u, err := url.Parse(publik); err == nil {
		hostPublik = u.Hostname()
	}
	ifs, _ := net.Interfaces()
	var out []ipHost
	for _, in := range ifs {
		if in.Flags&net.FlagUp == 0 || in.Flags&net.FlagLoopback != 0 {
			continue
		}
		n := in.Name
		if strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "br-") || strings.HasPrefix(n, "veth") || strings.HasPrefix(n, "virbr") {
			continue
		}
		addrs, _ := in.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			ip := ipn.IP.String()
			out = append(out, ipHost{IP: ip, Kartu: n, Utama: ip == hostPublik})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Utama && !out[j].Utama })
	return out
}

func (s *Server) pengaturanDICOM(w http.ResponseWriter, r *http.Request, se *session) {
	cfg := s.Core.Cfg
	alias, err := s.Core.AEAlias(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	terhubung, err := s.Core.Store.DaftarAETerhubung(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	status := map[int]*dcmtk.ProcStatus{}
	for _, p := range s.Sup.Status() {
		p := p
		status[p.Port] = &p
	}
	layanan := []layananDICOM{
		{"Kirim gambar (Storage)", "Alat mengirim hasil foto ke bridge", "fa-images", cfg.StorePort, status[cfg.StorePort]},
		{"Worklist (MWL)", "Alat mengambil daftar pasien dari bridge", "fa-list-ul", cfg.WorklistPort, status[cfg.WorklistPort]},
	}
	if cfg.MPPSPort > 0 {
		layanan = append(layanan, layananDICOM{"Status pemeriksaan (MPPS)", "Alat melapor mulai/selesai/batal difoto", "fa-signal", cfg.MPPSPort, status[cfg.MPPSPort]})
	}
	jalan := 0
	for _, l := range layanan {
		if l.Status != nil && l.Status.Jalan {
			jalan++
		}
	}
	ips := ipKomputer(cfg.PublicURL)
	ipUtama, ipEnv := "", ""
	if u, err := url.Parse(cfg.PublicURL); err == nil {
		ipEnv = u.Hostname()
	}
	if len(ips) > 0 {
		// Bila IP di BRIDGE_PUBLIC_URL tidak ada di komputer ini (mis. laptop
		// pindah jaringan), IP pertama dijadikan utama dan diberi peringatan.
		ips[0].Utama = true
		ipUtama = ips[0].IP
	}
	var teks []string
	teks = append(teks, "AE Title bridge : "+cfg.AETitle, "IP bridge       : "+ipUtama)
	for _, l := range layanan {
		teks = append(teks, padKanan(l.Fungsi, 16)+": port "+strconv.Itoa(l.Port))
	}
	data := s.pengaturanData(r, se, "dicom")
	data["AE"] = cfg.AETitle
	data["Layanan"] = layanan
	data["Jalan"] = jalan
	data["IPs"] = ips
	data["IPUtama"] = ipUtama
	data["IPEnvBeda"] = ""
	if ipEnv != "" && ipUtama != "" && ipEnv != ipUtama {
		data["IPEnvBeda"] = ipEnv
	}
	data["Alias"] = alias
	data["MaksAlias"] = 10
	data["Terhubung"] = terhubung
	data["TeksTeknisi"] = strings.Join(teks, "\n")
	data["DCMTKMati"] = s.Sup == nil
	s.render(w, "pengaturan_dicom", "", data)
}

func padKanan(s string, n int) string {
	if i := strings.Index(s, " ("); i > 0 {
		s = s[:i]
	}
	for len(s) < n {
		s += " "
	}
	return s
}

func (s *Server) aliasTambah(w http.ResponseWriter, r *http.Request, se *session) {
	ae := strings.TrimSpace(r.PostFormValue("ae"))
	list, err := s.Core.AEAlias(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Core.CekAEAlias(ae, list); err != nil {
		galat(w, err.Error())
		return
	}
	if err := s.Core.SimpanAEAlias(r.Context(), append(list, ae), se.User); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "AE_ALIAS_TAMBAH", "", ae)
	sukses(w, "AE "+ae+" ditambahkan. Bridge sekarang juga menjawab sebagai "+ae+".")
}

func (s *Server) aliasHapus(w http.ResponseWriter, r *http.Request, se *session) {
	ae := r.PostFormValue("ae")
	list, err := s.Core.AEAlias(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	baru := make([]string, 0, len(list))
	for _, a := range list {
		if a != ae {
			baru = append(baru, a)
		}
	}
	if len(baru) == len(list) {
		galat(w, "AE itu tidak ada di daftar, muat ulang halaman")
		return
	}
	if err := s.Core.SimpanAEAlias(r.Context(), baru, se.User); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "AE_ALIAS_HAPUS", "", ae)
	sukses(w, "AE "+ae+" dihapus dari daftar cadangan")
}

var (
	hostPola = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	aeTes    = regexp.MustCompile(`^[A-Za-z0-9_. -]{1,16}$`)
)

// dicomEcho: tes koneksi DICOM dari bridge ke alat/server lain.
func (s *Server) dicomEcho(w http.ResponseWriter, r *http.Request, se *session) {
	ae := strings.TrimSpace(r.PostFormValue("ae"))
	host := strings.TrimSpace(r.PostFormValue("host"))
	port, _ := strconv.Atoi(r.PostFormValue("port"))
	switch {
	case !aeTes.MatchString(ae):
		galat(w, "AE Title tujuan 1–16 karakter")
		return
	case !hostPola.MatchString(host):
		galat(w, "Isi IP atau nama host tujuan, mis. 192.168.1.20")
		return
	case port < 1 || port > 65535:
		galat(w, "Port 1–65535 (DICOM biasanya 104 atau 11112)")
		return
	}
	e, ok := s.Core.Engine.(interface {
		Echo(ctx context.Context, callingAE, calledAE, host string, port int) (string, error)
	})
	if !ok || s.Sup == nil {
		galat(w, "Program DICOM tidak aktif di server ini")
		return
	}
	mulai := time.Now()
	out, err := e.Echo(r.Context(), s.Core.Cfg.AETitle, ae, host, port)
	durasi := time.Since(mulai).Milliseconds()
	hasil, saran := "Berhasil: tujuan menjawab C-ECHO", ""
	if err != nil {
		hasil, saran = jelaskanEcho(out, s.Core.Cfg.AETitle)
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "DICOM_ECHO", "", ae+"@"+host+":"+strconv.Itoa(port)+" · "+hasil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": err == nil, "hasil": hasil, "saran": saran, "durasi_ms": durasi, "detail": out})
}

func jelaskanEcho(out, aeKita string) (hasil, saran string) {
	o := strings.ToLower(out)
	switch {
	case strings.Contains(o, "called ae title not recognized"):
		return "Ditolak: AE Title tujuan tidak dikenal", "Periksa ejaan AE Title tujuan (huruf besar/kecil berpengaruh)."
	case strings.Contains(o, "calling ae title not recognized"):
		return "Ditolak: AE " + aeKita + " belum didaftarkan di tujuan", "Minta admin sistem tujuan mendaftarkan AE " + aeKita + " beserta IP bridge."
	case strings.Contains(o, "rejected"):
		return "Ditolak oleh tujuan", "Tujuan menolak asosiasi; biasanya AE atau IP bridge belum didaftarkan di sana."
	case strings.Contains(o, "connection refused"):
		return "Tidak tersambung: port tertutup", "Komputer tujuan aktif, tapi tidak ada layanan DICOM di port itu."
	case strings.Contains(o, "timed out") || strings.Contains(o, "timeout") || strings.Contains(o, "no route") || strings.Contains(o, "unreachable"):
		return "Tidak tersambung: tujuan tidak menjawab", "Tujuan mati, beda jaringan, atau terhalang firewall."
	case strings.Contains(o, "name or service not known") || strings.Contains(o, "unknown host"):
		return "Nama host tidak dikenal", "Pakai alamat IP."
	}
	return "Gagal", "Lihat detail di bawah."
}
