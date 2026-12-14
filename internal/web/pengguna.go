package web

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"bridge-radiologi/internal/store"
)

// Halaman Pengguna: kelola akun dashboard (khusus ADMIN).

var reUsername = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,31}$`)

var daftarRole = []struct{ Kode, Nama, Ikon, Ket string }{
	{"RADIOGRAFER", "Radiografer", "fa-x-ray", "Order, alat, gambar nyasar"},
	{"DOKTER", "Dokter Radiologi", "fa-user-doctor", "Baca & tanda tangani ekspertise"},
	{"ADMIN", "Admin", "fa-user-shield", "Semua menu + kelola pengguna"},
}

func roleSah(r string) bool {
	for _, x := range daftarRole {
		if x.Kode == r {
			return true
		}
	}
	return false
}

// admin: seperti ui(), tetapi hanya untuk role ADMIN.
func (s *Server) admin(h func(http.ResponseWriter, *http.Request, *session)) http.Handler {
	return s.ui(func(w http.ResponseWriter, r *http.Request, se *session) {
		if se.U.Role != "ADMIN" {
			http.Error(w, "halaman ini khusus admin", http.StatusForbidden)
			return
		}
		h(w, r, se)
	})
}

func (s *Server) penggunaPage(w http.ResponseWriter, r *http.Request, se *session) {
	users, err := s.Core.Store.ListUsers(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	st := map[string]int{}
	for _, u := range users {
		st["total"]++
		if u.Aktif {
			st["aktif"]++
			st[u.Role]++
		}
	}
	data := s.pageData(r, se, "pengguna")
	data["Users"] = users
	data["Jml"] = st
	data["Roles"] = daftarRole
	s.render(w, "pengguna", "", data)
}

func galat(w http.ResponseWriter, pesan string) {
	writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": pesan})
}

// sukses: pesan tampil sebagai toast setelah halaman dimuat ulang.
func sukses(w http.ResponseWriter, pesan string) {
	toast(w, "ok", pesan)
	writeJSON(w, http.StatusOK, map[string]string{"ok": pesan})
}

func cekPassword(baru, ulang string) string {
	switch {
	case utf8.RuneCountInString(baru) < 10:
		return "Password minimal 10 karakter"
	case len(baru) > 72:
		return "Password terlalu panjang (maks. 72 karakter)"
	case baru != ulang:
		return "Ulangi password belum sama"
	}
	return ""
}

func (s *Server) bacaFormPengguna(r *http.Request) (nama, role, sip, pesan string) {
	nama = strings.Join(strings.Fields(r.PostFormValue("nama")), " ")
	role = r.PostFormValue("role")
	sip = strings.TrimSpace(r.PostFormValue("sip"))
	switch {
	case nama == "":
		pesan = "Nama lengkap wajib diisi"
	case utf8.RuneCountInString(nama) > 100:
		pesan = "Nama terlalu panjang (maks. 100 karakter)"
	case !roleSah(role):
		pesan = "Pilih peran pengguna"
	case utf8.RuneCountInString(sip) > 60:
		pesan = "Nomor SIP terlalu panjang"
	}
	return
}

func (s *Server) penggunaTambah(w http.ResponseWriter, r *http.Request, se *session) {
	username := strings.ToLower(strings.TrimSpace(r.PostFormValue("username")))
	nama, role, sip, pesan := s.bacaFormPengguna(r)
	if pesan == "" && !reUsername.MatchString(username) {
		pesan = "Username 3–32 karakter: huruf kecil, angka, titik, minus, atau garis bawah"
	}
	if pesan == "" {
		pesan = cekPassword(r.PostFormValue("password"), r.PostFormValue("ulang"))
	}
	if pesan != "" {
		galat(w, pesan)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(r.PostFormValue("password")), bcrypt.DefaultCost)
	if err != nil {
		s.fail(w, err)
		return
	}
	err = s.Core.Store.InsertUser(r.Context(), store.User{Username: username, Nama: nama, PasswordHash: string(hash),
		Role: role, SIP: sip, Aktif: true})
	if errors.Is(err, store.ErrUsernameDipakai) {
		galat(w, "Username "+username+" sudah dipakai")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "USER_TAMBAH", username, role)
	sukses(w, "Pengguna "+nama+" ditambahkan")
}

// sisaAdmin memastikan setelah perubahan masih ada minimal satu admin aktif.
func (s *Server) sisaAdmin(r *http.Request, w http.ResponseWriter, target *store.User) bool {
	if target.Role != "ADMIN" || !target.Aktif {
		return true
	}
	n, err := s.Core.Store.AdminAktifLain(r.Context(), target.Username)
	if err != nil {
		s.fail(w, err)
		return false
	}
	if n == 0 {
		galat(w, "Harus tetap ada minimal satu admin aktif")
		return false
	}
	return true
}

func (s *Server) targetPengguna(w http.ResponseWriter, r *http.Request) *store.User {
	u, err := s.Core.Store.UserByUsername(r.Context(), r.PathValue("u"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Pengguna tidak ditemukan, muat ulang halaman"})
		return nil
	}
	if err != nil {
		s.fail(w, err)
		return nil
	}
	return u
}

func (s *Server) penggunaUbah(w http.ResponseWriter, r *http.Request, se *session) {
	u := s.targetPengguna(w, r)
	if u == nil {
		return
	}
	nama, role, sip, pesan := s.bacaFormPengguna(r)
	aktif := r.PostFormValue("aktif") == "1"
	diriSendiri := u.Username == se.User
	switch {
	case pesan != "":
	case diriSendiri && role != "ADMIN":
		pesan = "Anda tidak bisa menurunkan peran akun sendiri"
	case diriSendiri && !aktif:
		pesan = "Anda tidak bisa menonaktifkan akun sendiri"
	}
	if pesan != "" {
		galat(w, pesan)
		return
	}
	if (role != "ADMIN" || !aktif) && !s.sisaAdmin(r, w, u) {
		return
	}
	if err := s.Core.Store.UpdateUser(r.Context(), u.Username, nama, role, sip, aktif); err != nil {
		s.fail(w, err)
		return
	}
	var ubah []string
	if u.Nama != nama {
		ubah = append(ubah, "nama")
	}
	if u.Role != role {
		ubah = append(ubah, "peran "+u.Role+"→"+role)
	}
	if u.SIP != sip {
		ubah = append(ubah, "SIP")
	}
	if u.Aktif != aktif {
		ubah = append(ubah, fmt.Sprintf("aktif %v→%v", u.Aktif, aktif))
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "USER_UBAH", u.Username, strings.Join(ubah, ", "))
	sukses(w, "Data "+nama+" disimpan")
}

func (s *Server) penggunaPassword(w http.ResponseWriter, r *http.Request, se *session) {
	u := s.targetPengguna(w, r)
	if u == nil {
		return
	}
	if u.Username == se.User {
		galat(w, "Untuk akun sendiri, pakai menu profil › Ubah Password")
		return
	}
	if pesan := cekPassword(r.PostFormValue("password"), r.PostFormValue("ulang")); pesan != "" {
		galat(w, pesan)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(r.PostFormValue("password")), bcrypt.DefaultCost)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Core.Store.SetPassword(r.Context(), u.Username, string(hash)); err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "USER_RESET_PASSWORD", u.Username, "")
	sukses(w, "Password "+u.Nama+" direset; sesi lamanya otomatis keluar")
}

func (s *Server) penggunaStatus(w http.ResponseWriter, r *http.Request, se *session) {
	u := s.targetPengguna(w, r)
	if u == nil {
		return
	}
	aktif := r.PostFormValue("aktif") == "1"
	if u.Username == se.User && !aktif {
		galat(w, "Anda tidak bisa menonaktifkan akun sendiri")
		return
	}
	if !aktif && !s.sisaAdmin(r, w, u) {
		return
	}
	if err := s.Core.Store.SetAktif(r.Context(), u.Username, aktif); err != nil {
		s.fail(w, err)
		return
	}
	if aktif {
		_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "USER_AKTIF", u.Username, "")
		sukses(w, u.Nama+" diaktifkan kembali")
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "USER_NONAKTIF", u.Username, "")
	sukses(w, u.Nama+" dinonaktifkan dan tidak bisa login")
}

func (s *Server) penggunaHapus(w http.ResponseWriter, r *http.Request, se *session) {
	u := s.targetPengguna(w, r)
	if u == nil {
		return
	}
	if u.Username == se.User {
		galat(w, "Anda tidak bisa menghapus akun sendiri")
		return
	}
	if !s.sisaAdmin(r, w, u) {
		return
	}
	err := s.Core.Store.DeleteUser(r.Context(), u.Username)
	if errors.Is(err, store.ErrPunyaRiwayat) {
		galat(w, u.Nama+" sudah pernah menandatangani ekspertise, jadi tidak bisa dihapus. Nonaktifkan saja.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = store.Audit(r.Context(), s.Core.Store.Pool, se.User, "USER_HAPUS", u.Username, u.Role)
	sukses(w, "Pengguna "+u.Nama+" dihapus")
}
