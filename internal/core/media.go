package core

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bridge-radiologi/internal/store"
)

// Media adalah folder siap-bakar CD/USB untuk pasien:
//
//	DICOMDIR                 indeks standar DICOM (dibaca viewer apa pun / RS lain)
//	DICOM/S001/I0001 …       file DICOM asli (Explicit VR Little Endian)
//	LIHAT-HASIL.html         buka di browser: gambar JPG + hasil bacaan, tanpa instal apa pun
//	GAMBAR/IMG001.JPG …
//	BACA-SAYA.TXT
type Media struct {
	Dir string // hapus dengan Cleanup setelah selesai
}

func (m *Media) Cleanup() { _ = os.RemoveAll(m.Dir) }

// BuildMedia menyiapkan isi CD/USB untuk satu order.
func (c *Core) BuildMedia(ctx context.Context, acc string) (*Media, error) {
	o, err := c.Store.OrderByAccession(ctx, c.Store.Pool, acc)
	if err != nil {
		return nil, err
	}
	studies, err := c.Store.StudiesForOrder(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(c.Cfg.TmpDir(), 0o755); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(c.Cfg.TmpDir(), "media-")
	if err != nil {
		return nil, err
	}
	m := &Media{Dir: dir}
	fail := func(err error) (*Media, error) { m.Cleanup(); return nil, err }

	type gambar struct{ File, Ket string }
	var jpgs []gambar
	seriesIdx := map[string]int{}
	imgIdx := map[string]int{}
	n := 0
	for _, st := range studies {
		ins, err := c.Store.Instances(ctx, st.ID)
		if err != nil {
			return fail(err)
		}
		for _, in := range ins {
			key := st.StudyUID + "|" + in.SeriesUID
			if _, ok := seriesIdx[key]; !ok {
				seriesIdx[key] = len(seriesIdx) + 1
			}
			imgIdx[key]++
			// nama komponen DICOM: maks 8 karakter, huruf besar/angka
			rel := filepath.Join("DICOM", fmt.Sprintf("S%03d", seriesIdx[key]), fmt.Sprintf("I%04d", imgIdx[key]))
			dst := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return fail(err)
			}
			if err := c.Engine.ToExplicit(ctx, filepath.Join(c.Cfg.StudiesDir(), st.Folder, in.File), dst); err != nil {
				return fail(err)
			}
			n++
			if in.Preview != "" {
				name := fmt.Sprintf("IMG%03d.JPG", n)
				if err := copyFile(filepath.Join(c.Cfg.StudiesDir(), st.Folder, in.Preview), filepath.Join(dir, "GAMBAR", name)); err != nil {
					return fail(err)
				}
				jpgs = append(jpgs, gambar{"GAMBAR/" + name, fmt.Sprintf("Gambar %d", n)})
			}
		}
	}
	if n == 0 {
		return fail(fmt.Errorf("%w: order belum punya gambar", store.ErrNotFound))
	}
	if err := c.Engine.MakeDICOMDIR(ctx, dir, "RAD"+lastN(acc, 12)); err != nil {
		return fail(err)
	}

	eks, err := c.Store.EkspertiseOrder(ctx, o.ID)
	if err != nil {
		return fail(err)
	}
	var final []*store.Ekspertise
	for _, e := range eks {
		if e.Status == "FINAL" {
			final = append(final, e)
		}
	}
	var buf bytes.Buffer
	err = mediaHTML.Execute(&buf, map[string]any{
		"O": o, "Gambar": jpgs, "Final": final, "RS": c.Cfg.RSNama, "Alamat": c.Cfg.RSAlamat,
		"Tgl": func(t *time.Time) string {
			if t == nil {
				return "-"
			}
			return t.In(c.Cfg.Location).Format("02/01/2006 15:04")
		},
	})
	if err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "LIHAT-HASIL.html"), buf.Bytes(), 0o644); err != nil {
		return fail(err)
	}
	readme := fmt.Sprintf(`HASIL PEMERIKSAAN RADIOLOGI - %s
Pasien      : %s (RM %s)
Pemeriksaan : %s
Accession   : %s

1. Buka file LIHAT-HASIL.html dengan browser (Chrome/Edge/Firefox) untuk melihat gambar dan hasil bacaan.
2. Untuk dokter / rumah sakit lain: folder DICOM + file DICOMDIR adalah gambar asli format DICOM
   (bisa dibuka dengan viewer DICOM seperti Weasis, RadiAnt, MicroDicom, atau diimpor ke PACS).
`, c.Cfg.RSNama, o.Nama, o.NoRM, o.PemeriksaanNama, o.Accession)
	if err := os.WriteFile(filepath.Join(dir, "BACA-SAYA.TXT"), []byte(strings.ReplaceAll(readme, "\n", "\r\n")), 0o644); err != nil {
		return fail(err)
	}
	return m, nil
}

func lastN(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		if r >= 'a' && r <= 'z' {
			return r - 32
		}
		return -1
	}, s)
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// WriteZip menulis isi media sebagai ZIP (untuk USB / kirim ke RS lain).
func (m *Media) WriteZip(w io.Writer, root string) error {
	zw := zip.NewWriter(w)
	err := filepath.WalkDir(m.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(m.Dir, p)
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		zf, err := zw.CreateHeader(&zip.FileHeader{Name: root + "/" + filepath.ToSlash(rel), Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return err
		}
		_, err = io.Copy(zf, f)
		return err
	})
	if err != nil {
		return err
	}
	return zw.Close()
}

// WriteISO membuat image ISO 9660 (siap dibakar ke CD/DVD) memakai xorriso.
func (m *Media) WriteISO(ctx context.Context, out, label string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var b bytes.Buffer
	cmd := exec.CommandContext(ctx, "xorriso", "-as", "mkisofs", "-quiet", "-V", label, "-J", "-r", "-o", out, m.Dir)
	cmd.Stdout, cmd.Stderr = &b, &b
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("xorriso: %w: %s", err, strings.TrimSpace(b.String()))
	}
	return nil
}

var mediaHTML = template.Must(template.New("media").Funcs(template.FuncMap{
	"inc": func(i int) int { return i + 1 },
}).Parse(`<!DOCTYPE html>
<html lang="id"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Hasil Radiologi · {{.O.Nama}}</title>
<style>
body{font-family:Segoe UI,Arial,sans-serif;margin:0;background:#f1f5f9;color:#0f172a}
.w{max-width:960px;margin:auto;padding:24px}.k{background:#fff;border:1px solid #e2e8f0;border-radius:14px;padding:20px;margin-bottom:16px}
h1{margin:0 0 4px;font-size:22px}small{color:#64748b}.g{display:grid;grid-template-columns:repeat(auto-fill,minmax(260px,1fr));gap:12px}
.g a{display:block;background:#000;border-radius:10px;overflow:hidden}.g img{width:100%;display:block}
.isi{white-space:pre-line}.add{background:#fffbeb;border-color:#fcd34d}table td{padding:3px 10px 3px 0}
.n{font-size:12px;color:#64748b}
</style></head><body><div class="w">
<div class="k"><small>{{.RS}} · Instalasi Radiologi{{with .Alamat}} · {{.}}{{end}}</small>
<h1>{{.O.Nama}}</h1>
<table><tr><td>No. RM</td><td>: {{.O.NoRM}}</td></tr><tr><td>Pemeriksaan</td><td>: {{.O.PemeriksaanNama}} ({{.O.Modalitas}})</td></tr>
<tr><td>Tanggal</td><td>: {{call .Tgl .O.SelesaiAt}}</td></tr><tr><td>Accession</td><td>: {{.O.Accession}}</td></tr></table></div>
{{range .Final}}<div class="k{{if gt .Versi 1}} add{{end}}"><b>{{if gt .Versi 1}}Addendum {{.Versi}}{{else}}Hasil bacaan{{end}}</b>
{{if .Temuan}}<p class="isi">{{.Temuan}}</p>{{end}}<p><b>Kesan:</b> <span class="isi">{{.Kesan}}</span></p>
{{if .Saran}}<p><b>Saran:</b> <span class="isi">{{.Saran}}</span></p>{{end}}<p class="n">{{.DokterNama}}{{if .DokterSIP}} · SIP {{.DokterSIP}}{{end}} · {{call $.Tgl .FinalAt}}</p></div>
{{else}}<div class="k"><b>Hasil bacaan dokter belum tersedia</b> saat CD ini dibuat.</div>{{end}}
<div class="k"><b>Gambar</b> <small>(klik untuk memperbesar · gambar ini hanya pratinjau, bukan untuk diagnosis)</small>
<div class="g" style="margin-top:12px">{{range .Gambar}}<a href="{{.File}}" target="_blank"><img src="{{.File}}" alt="{{.Ket}}"></a>{{end}}</div></div>
<p class="n">File DICOM asli ada di folder DICOM (dengan indeks DICOMDIR) untuk dibuka di viewer DICOM rumah sakit lain.</p>
</div></body></html>`))
