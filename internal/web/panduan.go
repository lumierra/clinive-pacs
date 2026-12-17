package web

import (
	"net/http"
	"net/url"
	"slices"
)

// Halaman Panduan: isi per bab ada di templates/panduan.html. Daftar bab di sini
// menentukan urutan daftar isi, siapa yang boleh melihat, dan mana yang sudah ditulis.
type bagianPanduan struct{ ID, Judul string }

type babPanduan struct {
	Key, Huruf, Judul, Ikon, Sub string
	Peran                        []string // kosong = semua peran; ADMIN selalu boleh
	Siap                         bool     // false = tampil "segera" di daftar isi
	Bagian                       []bagianPanduan
}

var babPanduanSemua = []babPanduan{
	{Key: "a", Huruf: "A", Judul: "Mengenal aplikasi", Ikon: "fa-compass", Sub: "Alur kerja, login, status order, dan Dashboard", Siap: true,
		Bagian: []bagianPanduan{
			{"a1", "Apa itu Bridge Radiologi"},
			{"a2", "Masuk, ganti password, dan keluar"},
			{"a3", "Arti status order"},
			{"a4", "Membaca Dashboard"},
		}},
	{Key: "b", Huruf: "B", Judul: "Radiografer", Ikon: "fa-camera", Sub: "Order, foto, gambar nyasar, CD pasien", Peran: []string{"RADIOGRAFER"}, Siap: true,
		Bagian: []bagianPanduan{
			{"b1", "Melihat order masuk"},
			{"b2", "Order manual (SIMRS gangguan)"},
			{"b3", "Memfoto pasien dari worklist"},
			{"b4", "Memastikan gambar masuk"},
			{"b5", "Menangani Gambar Nyasar"},
			{"b6", "Membatalkan order"},
			{"b7", "Unduh gambar dan CD/USB pasien"},
			{"b8", "Mengecek alat di menu Perangkat"},
		}},
	{Key: "c", Huruf: "C", Judul: "Dokter radiologi", Ikon: "fa-user-doctor", Sub: "Antrian baca, ekspertise, cetak hasil", Peran: []string{"DOKTER"}, Siap: true,
		Bagian: []bagianPanduan{
			{"c1", "Antrian baca"},
			{"c2", "Melihat gambar di viewer"},
			{"c3", "Menulis ekspertise"},
			{"c4", "Finalkan dan kirim"},
			{"c5", "Addendum (koreksi setelah final)"},
			{"c6", "Mencetak hasil dan QR verifikasi"},
		}},
	{Key: "d", Huruf: "D", Judul: "Laporan", Ikon: "fa-file-excel", Sub: "Jenis laporan dan cara mengunduh", Siap: true,
		Bagian: []bagianPanduan{{"d1", "Lima jenis laporan"}, {"d2", "Menarik data ke Excel"}}},
	{Key: "e", Huruf: "E", Judul: "Pengguna dan pemantauan", Ikon: "fa-users-gear", Sub: "Akun, Log & Kirim, audit", Peran: []string{"ADMIN"}, Siap: true,
		Bagian: []bagianPanduan{{"e1", "Mengelola akun pengguna"}, {"e2", "Log & Kirim: kiriman SIMRS dan SATUSEHAT"}, {"e3", "Log audit"}}},
	{Key: "f", Huruf: "F", Judul: "Pengaturan", Ikon: "fa-sliders", Sub: "Enam tab Pengaturan", Peran: []string{"ADMIN"}, Siap: true,
		Bagian: []bagianPanduan{
			{"f1", "Penyedia API (token SIMRS & webhook)"},
			{"f2", "Log API"},
			{"f3", "Katalog Pemeriksaan"},
			{"f4", "Format Worklist"},
			{"f5", "Pencocokan Gambar"},
			{"f6", "Identitas DICOM"},
		}},
	{Key: "g", Huruf: "G", Judul: "Menyambungkan alat baru", Ikon: "fa-x-ray", Sub: "Langkah bersama teknisi vendor", Peran: []string{"ADMIN"}, Siap: true,
		Bagian: []bagianPanduan{
			{"g1", "Sebelum teknisi datang"},
			{"g2", "Data yang diisi di konsol alat"},
			{"g3", "Tes koneksi dua arah"},
			{"g4", "Uji dengan order percobaan"},
			{"g5", "Bila ada yang tidak jalan"},
		}},
	{Key: "h", Huruf: "H", Judul: "Integrasi SIMRS", Ikon: "fa-plug", Sub: "API order dan webhook hasil", Peran: []string{"ADMIN"}, Siap: true,
		Bagian: []bagianPanduan{{"h1", "Alur integrasi"}, {"h2", "Daftar endpoint API"}, {"h3", "Contoh membuat order"}, {"h4", "Webhook dan tanda tangan"}}},
	{Key: "i", Huruf: "I", Judul: "Pemecahan masalah", Ikon: "fa-circle-question", Sub: "Pertanyaan yang sering muncul", Siap: true,
		Bagian: []bagianPanduan{{"i1", "Order dan alat"}, {"i2", "Gambar"}, {"i3", "Hasil dan SIMRS"}, {"i4", "Akun dan aplikasi"}}},
	{Key: "j", Huruf: "J", Judul: "Perawatan server", Ikon: "fa-server", Sub: "Backup, restore, update", Peran: []string{"ADMIN"}, Siap: true,
		Bagian: []bagianPanduan{{"j1", "Di mana data disimpan"}, {"j2", "Backup otomatis"}, {"j3", "Memulihkan dari backup"}, {"j4", "Update aplikasi dan ganti IP"}}},
}

// babUntuk: bab yang boleh dilihat peran ini.
func babUntuk(role string) []babPanduan {
	var out []babPanduan
	for _, b := range babPanduanSemua {
		if role == "ADMIN" || len(b.Peran) == 0 || slices.Contains(b.Peran, role) {
			out = append(out, b)
		}
	}
	return out
}

func (s *Server) panduanPage(w http.ResponseWriter, r *http.Request, se *session) {
	data := s.pageData(r, se, "panduan")
	bab := babUntuk(se.U.Role)
	siap := map[string]bool{}
	for _, b := range bab {
		if b.Siap {
			siap[b.Key] = true
		}
	}
	host := s.Core.Cfg.PublicURL
	if u, err := url.Parse(host); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	data["HostBridge"] = host
	data["Bab"] = bab
	data["Siap"] = siap
	s.render(w, "panduan", "", data)
}
