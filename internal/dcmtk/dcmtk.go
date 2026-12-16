// Package dcmtk adalah ADAPTER antara bridge dan DCMTK. Semua komunikasi DICOM ke alat
// ditangani program DCMTK yang sudah teruji; Go hanya menyiapkan file dan memanggilnya.
// Bila suatu saat diganti Orthanc, cukup buat implementasi lain dari interface Engine.
package dcmtk

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// WorklistItem berisi data yang muncul di layar alat.
type WorklistItem struct {
	Accession      string
	StudyUID       string
	NoRM           string
	Nama           string
	TglLahir       *time.Time
	JK             string
	Pemeriksaan    string
	Modalitas      string
	StationAE      string
	DokterPengirim string
	NoRegistrasi   string
	Jadwal         time.Time // sudah dalam zona waktu RS
	CharSet        string    // (0008,0005), mis. "ISO_IR 100"; kosong = ASCII
}

// Engine adalah semua yang dibutuhkan bridge dari "mesin DICOM".
type Engine interface {
	WriteWorklist(ctx context.Context, it WorklistItem) error
	RemoveWorklist(accession string) error
	Preview(ctx context.Context, src, dst string) error
	SetTags(ctx context.Context, file string, tags map[string]string) error
	Metadata(ctx context.Context, src, dst string) error
	Send(ctx context.Context, dir, callingAE, calledAE, host string, port int) error
	ToExplicit(ctx context.Context, src, dst string) error
	MakeDICOMDIR(ctx context.Context, root, fileSetID string) error
}

type DCMTK struct {
	Bin         string // folder program DCMTK; kosong = cari di PATH
	WorklistDir string // <data>/worklist/<AE>
}

func (d *DCMTK) cmd(ctx context.Context, name string, args ...string) *exec.Cmd {
	if d.Bin != "" && !filepath.IsAbs(name) {
		name = filepath.Join(d.Bin, name)
	}
	return exec.CommandContext(ctx, name, args...)
}

func (d *DCMTK) run(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var out bytes.Buffer
	c := d.cmd(ctx, name, args...)
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(out.String()))
	}
	return nil
}

// EnsureWorklistDir menyiapkan folder + lockfile yang diwajibkan wlmscpfs.
func (d *DCMTK) EnsureWorklistDir() error {
	if err := os.MkdirAll(d.WorklistDir, 0o755); err != nil {
		return err
	}
	lock := filepath.Join(d.WorklistDir, "lockfile")
	if _, err := os.Stat(lock); os.IsNotExist(err) {
		return os.WriteFile(lock, nil, 0o644)
	}
	return nil
}

// WriteWorklist membuat file <accession>.wl yang dibaca wlmscpfs saat alat bertanya.
func (d *DCMTK) WriteWorklist(ctx context.Context, it WorklistItem) error {
	if err := d.EnsureWorklistDir(); err != nil {
		return err
	}
	dump := worklistDump(it)
	tmpDump := filepath.Join(d.WorklistDir, ".tmp-"+it.Accession+".dump")
	tmpWL := filepath.Join(d.WorklistDir, ".tmp-"+it.Accession+".dcm")
	defer os.Remove(tmpDump)
	defer os.Remove(tmpWL)
	if err := os.WriteFile(tmpDump, []byte(dump), 0o644); err != nil {
		return err
	}
	if err := d.run(ctx, "dump2dcm", "-q", "--write-file", tmpDump, tmpWL); err != nil {
		return err
	}
	// rename atomik: wlmscpfs tidak pernah membaca file setengah jadi
	return os.Rename(tmpWL, filepath.Join(d.WorklistDir, it.Accession+".wl"))
}

func (d *DCMTK) RemoveWorklist(accession string) error {
	err := os.Remove(filepath.Join(d.WorklistDir, accession+".wl"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// Preview membuat JPG lebar 1024 px. Pakai window dari file; bila tidak ada, min-max.
func (d *DCMTK) Preview(ctx context.Context, src, dst string) error {
	common := []string{"-q", "+oj", "+Jq", "90", "+Sxv", "1024"}
	err := d.run(ctx, "dcmj2pnm", append(append(common, "+Wi", "1"), src, dst)...)
	if err == nil {
		return nil
	}
	return d.run(ctx, "dcmj2pnm", append(append(common, "+Wm"), src, dst)...)
}

// SetTags mengubah/menambah tag pada file DICOM, mis. {"(0010,0020)": "001234"}.
func (d *DCMTK) SetTags(ctx context.Context, file string, tags map[string]string) error {
	args := []string{"-q", "-nb"}
	for tag, val := range tags {
		args = append(args, "-i", tag+"="+val)
	}
	return d.run(ctx, "dcmodify", append(args, file)...)
}

// Metadata membuat file JSON (format DICOM JSON, PS3.18 F) berisi semua tag kecuali
// Pixel Data, untuk endpoint WADO-RS metadata yang dibaca viewer.
func (d *DCMTK) Metadata(ctx context.Context, src, dst string) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".meta-*.dcm")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpName)
	in, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.WriteFile(tmpName, in, 0o600); err != nil {
		return err
	}
	// buang Pixel Data dari salinan; file asli tidak disentuh
	if err := d.run(ctx, "dcmodify", "-q", "-nb", "-imt", "-e", "(7fe0,0010)", tmpName); err != nil {
		return err
	}
	tmpJSON := dst + ".tmp"
	if err := d.run(ctx, "dcm2json", "-q", tmpName, tmpJSON); err != nil {
		os.Remove(tmpJSON)
		return err
	}
	return os.Rename(tmpJSON, dst)
}

// Send mengirim semua file .dcm di folder ke tujuan DICOM lain (C-STORE).
func (d *DCMTK) Send(ctx context.Context, dir, callingAE, calledAE, host string, port int) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var out bytes.Buffer
	c := d.cmd(ctx, "storescu", "-q", "-aet", callingAE, "-aec", calledAE, "-to", "30", "-ta", "30", "-td", "60",
		"+sd", "+sp", "*.dcm", host, strconv.Itoa(port), dir)
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		return fmt.Errorf("storescu ke %s@%s:%d: %w: %s", calledAE, host, port, err, lastLines(out.String(), 3))
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// ToExplicit menyalin file dengan transfer syntax Explicit VR Little Endian (wajib untuk CD DICOM).
func (d *DCMTK) ToExplicit(ctx context.Context, src, dst string) error {
	return d.run(ctx, "dcmconv", "-q", "+te", src, dst)
}

// MakeDICOMDIR membuat file DICOMDIR (profil General Purpose CD-R) untuk folder root/DICOM.
func (d *DCMTK) MakeDICOMDIR(ctx context.Context, root, fileSetID string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var out bytes.Buffer
	c := d.cmd(ctx, "dcmmkdir", "-q", "-Pgp", "+I", "+r", "+F", fileSetID, "+D", "DICOMDIR", "DICOM")
	c.Dir = root
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		return fmt.Errorf("dcmmkdir: %w: %s", err, lastLines(out.String(), 3))
	}
	return nil
}

// ---------- pembuatan isi worklist ----------

var stripMarks = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// Clean membuat teks aman untuk DICOM: tanpa aksen, hanya ASCII cetak, tanpa [ ] \ ^ =.
func Clean(s string, max int) string {
	s, _, _ = transform.String(stripMarks, s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '[' || r == ']' || r == '\\' || r == '^' || r == '=':
			b.WriteRune(' ')
		case r >= 0x20 && r < 0x7f:
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if len(out) > max {
		out = strings.TrimSpace(out[:max])
	}
	return out
}

// TagWL adalah satu baris isi worklist. Level 1 = di dalam Scheduled Procedure Step.
type TagWL struct {
	Tag, VR, Nilai string
	Level          int
}

// WorklistTags: isi worklist persis seperti yang diterima alat (juga dipakai pratinjau di layar).
func WorklistTags(it WorklistItem) []TagWL {
	lahir := ""
	if it.TglLahir != nil {
		lahir = it.TglLahir.Format("20060102")
	}
	jk := ""
	switch strings.ToUpper(it.JK) {
	case "M", "L":
		jk = "M"
	case "F", "P":
		jk = "F"
	case "O":
		jk = "O"
	}
	desc := Clean(it.Pemeriksaan, 64)
	acc := Clean(it.Accession, 16)
	return []TagWL{
		{"(0008,0005)", "CS", it.CharSet, 0},
		{"(0008,0050)", "SH", acc, 0},
		{"(0008,0090)", "PN", Clean(it.DokterPengirim, 64), 0},
		{"(0010,0010)", "PN", Clean(it.Nama, 64), 0},
		{"(0010,0020)", "LO", Clean(it.NoRM, 64), 0},
		{"(0010,0030)", "DA", lahir, 0},
		{"(0010,0040)", "CS", jk, 0},
		{"(0020,000d)", "UI", it.StudyUID, 0},
		{"(0032,1060)", "LO", desc, 0},
		{"(0038,0010)", "LO", Clean(it.NoRegistrasi, 64), 0},
		{"(0008,0060)", "CS", Clean(it.Modalitas, 16), 1},
		{"(0040,0001)", "AE", Clean(it.StationAE, 16), 1},
		{"(0040,0002)", "DA", it.Jadwal.Format("20060102"), 1},
		{"(0040,0003)", "TM", it.Jadwal.Format("150405"), 1},
		{"(0040,0006)", "PN", "", 1},
		{"(0040,0007)", "LO", desc, 1},
		{"(0040,0009)", "SH", acc, 1},
		{"(0040,1001)", "SH", acc, 0},
	}
}

func worklistDump(it WorklistItem) string {
	lines := []string{"# Worklist " + Clean(it.Accession, 16) + " - dibuat oleh bridge-radiologi"}
	diSQ := false
	for _, t := range WorklistTags(it) {
		if t.Tag == "(0008,0005)" && t.Nilai == "" {
			continue // tanpa Specific Character Set = ASCII
		}
		if t.Level == 1 && !diSQ {
			lines = append(lines, "(0040,0100) SQ", "(fffe,e000) -")
			diSQ = true
		}
		if t.Level == 0 && diSQ {
			lines = append(lines, "(fffe,e00d) -", "(fffe,e0dd) -")
			diSQ = false
		}
		lines = append(lines, t.Tag+" "+t.VR+" ["+t.Nilai+"]")
	}
	return strings.Join(lines, "\n") + "\n"
}

// Echo mengirim C-ECHO (semacam "ping" DICOM) ke host:port. out berisi keluaran echoscu
// untuk dijelaskan ke pengguna bila gagal.
func (d *DCMTK) Echo(ctx context.Context, callingAE, calledAE, host string, port int) (out string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var b bytes.Buffer
	c := d.cmd(ctx, "echoscu", "-to", "8", "-ta", "8", "-td", "8", "-aet", callingAE, "-aec", calledAE, host, itoa(port))
	c.Stdout, c.Stderr = &b, &b
	err = c.Run()
	return strings.TrimSpace(b.String()), err
}
