package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/suyashkumar/dicom"
	"github.com/suyashkumar/dicom/pkg/tag"

	"bridge-radiologi/internal/store"
)

// fileInfo adalah tag penting dari satu file DICOM.
type fileInfo struct {
	Path, SOPUID, StudyUID, SeriesUID, Accession, PatientID, PatientName, Modalitas, StudyDate, StudyTime, SourceAE string
	SeriesNumber, InstanceNumber                                                                                    int
}

func readTags(path string) (*fileInfo, error) {
	ds, err := dicom.ParseFile(path, nil, dicom.SkipPixelData())
	if err != nil {
		return nil, err
	}
	get := func(t tag.Tag) string {
		el, err := ds.FindElementByTag(t)
		if err != nil {
			return ""
		}
		v, ok := el.Value.GetValue().([]string)
		if !ok || len(v) == 0 {
			return ""
		}
		return strings.TrimSpace(strings.Join(v, "\\"))
	}
	num := func(t tag.Tag) int {
		n, _ := strconv.Atoi(strings.TrimSpace(get(t)))
		return n
	}
	fi := &fileInfo{
		Path: path, SOPUID: get(tag.SOPInstanceUID), StudyUID: get(tag.StudyInstanceUID), SeriesUID: get(tag.SeriesInstanceUID),
		SeriesNumber: num(tag.SeriesNumber), InstanceNumber: num(tag.InstanceNumber),
		Accession: get(tag.AccessionNumber), PatientID: get(tag.PatientID), PatientName: get(tag.PatientName),
		Modalitas: get(tag.Modality), StudyDate: get(tag.StudyDate), StudyTime: get(tag.StudyTime), SourceAE: get(tag.SourceApplicationEntityTitle),
	}
	if fi.SOPUID == "" || fi.StudyUID == "" {
		return nil, errors.New("SOP Instance UID / Study Instance UID kosong")
	}
	return fi, nil
}

// SweepIncoming memproses folder studi di incoming yang sudah "tenang"
// (tidak ada file baru selama QuietSeconds), artinya alat selesai mengirim.
func (c *Core) SweepIncoming(ctx context.Context) {
	entries, err := os.ReadDir(c.Cfg.IncomingDir())
	if err != nil {
		c.Log.Error("baca folder incoming", "error", err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() || ctx.Err() != nil {
			continue
		}
		dir := filepath.Join(c.Cfg.IncomingDir(), e.Name())
		if !quiet(dir, time.Duration(c.Cfg.QuietSeconds)*time.Second) {
			continue
		}
		if err := c.ingestDir(ctx, dir); err != nil {
			c.Log.Error("gagal memproses gambar masuk, dicoba lagi nanti", "folder", dir, "error", err)
		}
	}
}

func quiet(dir string, d time.Duration) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	newest := time.Time{}
	if st, err := os.Stat(dir); err == nil {
		newest = st.ModTime()
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return time.Since(newest) >= d
}

func (c *Core) ingestDir(ctx context.Context, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	groups := map[string][]*fileInfo{}
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		fi, err := readTags(p)
		if err != nil {
			c.Log.Error("file bukan DICOM valid, dipindah ke folder rusak", "file", p, "error", err)
			c.quarantine(p)
			continue
		}
		groups[fi.StudyUID] = append(groups[fi.StudyUID], fi)
	}
	for _, files := range groups {
		if err := c.ingestStudy(ctx, files); err != nil {
			return err
		}
	}
	// hapus folder bila sudah kosong (os.Remove gagal sendiri bila masih ada isinya)
	_ = os.Remove(dir)
	return nil
}

func (c *Core) quarantine(p string) {
	dst := filepath.Join(c.Cfg.DataDir, "rusak", time.Now().Format("20060102-150405")+"-"+filepath.Base(p))
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	if err := moveFile(p, dst); err != nil {
		c.Log.Error("gagal memindah file rusak", "file", p, "error", err)
	}
}

var unsafeName = regexp.MustCompile(`[^0-9A-Za-z.\-]`)

func (c *Core) ingestStudy(ctx context.Context, files []*fileInfo) error {
	first := files[0]

	// 1. cari order: utamakan Study UID (dari worklist), lalu Accession Number
	order, err := c.Store.OrderByStudyUID(ctx, c.Store.Pool, first.StudyUID)
	if errors.Is(err, store.ErrNotFound) && first.Accession != "" {
		order, err = c.Store.OrderByAccession(ctx, c.Store.Pool, first.Accession)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	status, alasan := "COCOK", ""
	aturan := c.AturanPencocokan()
	viaRM := false // dicocokkan lewat No RM (UID/accession di gambar bukan buatan bridge)
	switch {
	case order == nil:
		status, alasan = "NYASAR", "Tidak ada order dengan Study UID / Accession Number ini"
		if aturan.Aktif {
			cands, err := c.Kandidat(ctx, aturan, first.PatientID, first.Modalitas, c.waktuFoto(first.StudyDate, first.StudyTime))
			if err != nil {
				return err
			}
			switch len(cands) {
			case 1:
				order, status, alasan, viaRM = cands[0], "COCOK", "", true
			case 0:
				alasan += fmt.Sprintf(", dan tidak ada order aktif dengan No RM %s dalam ±%d jam", first.PatientID, aturan.JendelaJam)
				if aturan.CekModalitas {
					// beri tahu bila No RM sebenarnya cocok tetapi modalitasnya lain
					tanpaMod := aturan
					tanpaMod.CekModalitas = false
					if lain, err := c.Kandidat(ctx, tanpaMod, first.PatientID, first.Modalitas, c.waktuFoto(first.StudyDate, first.StudyTime)); err == nil && len(lain) > 0 {
						alasan = fmt.Sprintf("No RM %s cocok dengan order %s, tetapi modalitas berbeda (gambar %s, order %s). Periksa apakah ini pemeriksaan yang sama.",
							first.PatientID, daftarAcc(lain), first.Modalitas, lain[0].Modalitas)
					}
				}
			default:
				alasan = fmt.Sprintf("No RM %s cocok dengan %d order aktif (%s). Pilih order yang benar.", first.PatientID, len(cands), daftarAcc(cands))
			}
		}
	case order.Status == "DIBATALKAN":
		status, alasan = "NYASAR", "Order "+order.Accession+" sudah dibatalkan"
	case !aturan.SamaRM(order.NoRM, first.PatientID):
		status, alasan = "NYASAR", fmt.Sprintf("No RM di gambar (%s) berbeda dengan order %s (%s)", first.PatientID, order.Accession, order.NoRM)
	}
	var tagsRM map[string]string
	if viaRM {
		// samakan identitas di file dengan order (seperti cocok manual)
		tagsRM = tagOrder(order)
	}

	// 2. tentukan folder tujuan (studi susulan memakai folder lama)
	existing, err := c.Store.StudyByUID(ctx, c.Store.Pool, first.StudyUID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	var rel string
	if existing != nil {
		rel = existing.Folder
		if existing.Status == "COCOK" && status == "NYASAR" && existing.OrderID != nil {
			// sudah dicocokkan (mungkin manual) — gambar susulan ikut ke order yang sama
			order, err = c.Store.OrderByID(ctx, c.Store.Pool, *existing.OrderID)
			if err != nil {
				return err
			}
			status, alasan = "COCOK", ""
		}
	} else {
		now := time.Now().In(c.Cfg.Location)
		rel = filepath.Join(now.Format("2006"), now.Format("01"), unsafeName.ReplaceAllString(first.StudyUID, "_"))
	}
	abs := filepath.Join(c.Cfg.StudiesDir(), rel)
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return err
	}

	// 3. pindahkan file + buat preview JPG
	var done []moved
	instances := make([]*store.Instance, 0, len(files))
	for _, f := range files {
		name := unsafeName.ReplaceAllString(f.SOPUID, "_")
		dst := filepath.Join(abs, name+".dcm")
		if err := moveFile(f.Path, dst); err != nil {
			rollback(done)
			return err
		}
		done = append(done, moved{f.Path, dst})
		if tagsRM != nil {
			if err := c.Engine.SetTags(ctx, dst, tagsRM); err != nil {
				rollback(done)
				return fmt.Errorf("gagal membetulkan tag file: %w", err)
			}
		}
		in := &store.Instance{SOPUID: f.SOPUID, File: name + ".dcm", SeriesUID: f.SeriesUID,
			SeriesNumber: f.SeriesNumber, InstanceNumber: f.InstanceNumber}
		if err := c.Engine.Preview(ctx, dst, filepath.Join(abs, name+".jpg")); err != nil {
			c.Log.Warn("preview JPG gagal dibuat", "file", dst, "error", err)
		} else {
			in.Preview = name + ".jpg"
		}
		instances = append(instances, in)
	}

	// 4. simpan ke database dalam satu transaksi
	st := &store.Study{
		StudyUID: first.StudyUID, Status: status, Alasan: alasan, Accession: first.Accession,
		PatientID: first.PatientID, PatientName: first.PatientName, Modalitas: first.Modalitas,
		StudyDate: first.StudyDate, PengirimAE: first.SourceAE, Folder: rel,
	}
	if status == "COCOK" {
		st.OrderID = &order.ID
	}
	if viaRM {
		st.Accession, st.PatientID, st.PatientName = order.Accession, order.NoRM, order.Nama
		if existing != nil && existing.Status == "NYASAR" {
			// gambar lama studi yang sama (masuk sebelum order ada) ikut dibetulkan
			lama, err := c.Store.Instances(ctx, existing.ID)
			if err != nil {
				rollback(done)
				return err
			}
			for _, in := range lama {
				if err := c.Engine.SetTags(ctx, filepath.Join(abs, in.File), tagsRM); err != nil {
					rollback(done)
					return fmt.Errorf("gagal membetulkan tag file: %w", err)
				}
			}
		}
	}
	err = c.Store.Tx(ctx, func(tx pgx.Tx) error {
		saved, err := c.Store.UpsertStudy(ctx, tx, st)
		if err != nil {
			return err
		}
		for _, in := range instances {
			in.StudyID = saved.ID
			if err := c.Store.UpsertInstance(ctx, tx, in); err != nil {
				return err
			}
		}
		if err := c.Store.RefreshJumlahGambar(ctx, tx, saved.ID); err != nil {
			return err
		}
		if status == "NYASAR" {
			return store.Audit(ctx, tx, "ALAT", "GAMBAR_NYASAR", first.StudyUID,
				fmt.Sprintf("%d gambar · %s · %s", len(files), first.PatientID, alasan))
		}
		if err := c.Store.MarkSelesai(ctx, tx, order.ID); err != nil {
			return err
		}
		if err := c.enqueueReady(ctx, tx, order, saved.ID); err != nil {
			return err
		}
		if err := c.antreSatusehat(ctx, tx, saved.ID); err != nil {
			return err
		}
		if viaRM {
			if err := store.Audit(ctx, tx, "ALAT", "COCOK_OTOMATIS_RM", order.Accession,
				fmt.Sprintf("studi %s (accession di alat: %s, No RM: %s) → order %s", first.StudyUID, first.Accession, first.PatientID, order.Accession)); err != nil {
				return err
			}
		}
		return store.Audit(ctx, tx, "ALAT", "GAMBAR_MASUK", order.Accession, fmt.Sprintf("%d gambar", len(files)))
	})
	if err != nil {
		rollback(done)
		return err
	}
	if status == "COCOK" {
		if err := c.Engine.RemoveWorklist(order.Accession); err != nil {
			c.Log.Error("gagal menghapus worklist", "accession", order.Accession, "error", err)
		}
		c.Log.Info("gambar masuk dan cocok", "accession", order.Accession, "jumlah", len(files), "lewat_no_rm", viaRM)
	} else {
		c.Log.Warn("gambar nyasar", "study_uid", first.StudyUID, "alasan", alasan)
	}
	return nil
}

type moved struct{ from, to string }

func rollback(done []moved) {
	for i := len(done) - 1; i >= 0; i-- {
		_ = moveFile(done[i].to, done[i].from)
	}
}

// enqueueReady memasukkan kabar "hasil siap" ke antrean kirim SIMRS.
func (c *Core) enqueueReady(ctx context.Context, tx pgx.Tx, o *store.Order, studyID int64) error {
	if c.WebhookURL(ctx) == "" {
		return nil
	}
	var jumlah int
	var studyUID string
	if err := tx.QueryRow(ctx, `SELECT jumlah_gambar, study_uid FROM studies WHERE id=$1`, studyID).Scan(&jumlah, &studyUID); err != nil {
		return err
	}
	base := "/files/" + o.Accession
	ttl := 7 * 24 * time.Hour
	return c.Store.Enqueue(ctx, tx, "study.ready", map[string]any{
		"event":          "study.ready",
		"accession":      o.Accession,
		"simrs_order_id": o.SimrsOrderID,
		"no_rm":          o.NoRM,
		"no_registrasi":  o.NoRegistrasi,
		"pemeriksaan":    o.PemeriksaanKode,
		"study_uid":      studyUID,
		"jumlah_gambar":  jumlah,
		"preview_url":    c.SignedURL(base+"/preview.jpg", ttl),
		"archive_url":    c.SignedURL(base+"/archive.zip", ttl),
		"link_berlaku_s": int(ttl.Seconds()),
		"waktu":          time.Now().In(c.Cfg.Location).Format(time.RFC3339),
	})
}

// MatchManual mencocokkan studi nyasar ke order MENUNGGU. Tag pasien di file DICOM
// ikut dibetulkan supaya data gambar sama dengan data order.
func (c *Core) MatchManual(ctx context.Context, studyID int64, acc, user string) error {
	st, err := c.Store.StudyByID(ctx, c.Store.Pool, studyID)
	if err != nil {
		return err
	}
	if st.Status != "NYASAR" {
		return store.ErrConflict
	}
	o, err := c.Store.OrderByAccession(ctx, c.Store.Pool, acc)
	if err != nil {
		return err
	}
	if o.Status != "MENUNGGU" && o.Status != "DIFOTO" {
		return fmt.Errorf("%w: order %s berstatus %s", store.ErrConflict, acc, o.Status)
	}
	return c.cocokkanStudi(ctx, st, o, user, "COCOK_MANUAL")
}

// tagOrder: identitas pasien & accession order yang ditulis ke file gambar.
func tagOrder(o *store.Order) map[string]string {
	return map[string]string{
		"(0010,0020)": o.NoRM,
		"(0010,0010)": strings.ToUpper(strings.ReplaceAll(o.Nama, "^", " ")),
		"(0008,0050)": o.Accession,
	}
}

// cocokkanStudi: pasangkan studi nyasar ke order (tag file dibetulkan, order
// selesai, SIMRS & SATUSEHAT diberi tahu).
func (c *Core) cocokkanStudi(ctx context.Context, st *store.Study, o *store.Order, user, aksi string) error {
	ins, err := c.Store.Instances(ctx, st.ID)
	if err != nil {
		return err
	}
	tags := tagOrder(o)
	for _, in := range ins {
		if err := c.Engine.SetTags(ctx, filepath.Join(c.Cfg.StudiesDir(), st.Folder, in.File), tags); err != nil {
			return fmt.Errorf("gagal membetulkan tag file: %w", err)
		}
	}
	err = c.Store.Tx(ctx, func(tx pgx.Tx) error {
		if err := c.Store.SetStudyCocok(ctx, tx, st.ID, o.ID, o.Accession, o.NoRM, o.Nama); err != nil {
			return err
		}
		if err := c.Store.MarkSelesai(ctx, tx, o.ID); err != nil {
			return err
		}
		if err := c.enqueueReady(ctx, tx, o, st.ID); err != nil {
			return err
		}
		if err := c.antreSatusehat(ctx, tx, st.ID); err != nil {
			return err
		}
		return store.Audit(ctx, tx, user, aksi, o.Accession,
			fmt.Sprintf("studi %s (No RM gambar: %s) → order %s", st.StudyUID, st.PatientID, o.Accession))
	})
	if err != nil {
		return err
	}
	return c.Engine.RemoveWorklist(o.Accession)
}

// moveFile memindah file; bila beda disk, salin lalu hapus.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	out.Close()
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

// BackfillSeries mengisi data series untuk gambar yang diterima sebelum tahap 2.
func (c *Core) BackfillSeries(ctx context.Context) {
	for ctx.Err() == nil {
		list, err := c.Store.InstancesTanpaSeries(ctx, 200)
		if err != nil || len(list) == 0 {
			return
		}
		for _, in := range list {
			st, err := c.Store.StudyByID(ctx, c.Store.Pool, in.StudyID)
			if err != nil {
				return
			}
			fi, err := readTags(filepath.Join(c.Cfg.StudiesDir(), st.Folder, in.File))
			series := "-" // penanda: file tidak terbaca, jangan dicoba terus
			if err == nil && fi.SeriesUID != "" {
				series = fi.SeriesUID
			} else {
				fi = &fileInfo{}
			}
			if err := c.Store.SetInstanceSeries(ctx, in.ID, series, fi.SeriesNumber, fi.InstanceNumber); err != nil {
				return
			}
		}
	}
}
