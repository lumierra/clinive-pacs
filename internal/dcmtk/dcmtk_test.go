package dcmtk

import (
	"strings"
	"testing"
	"time"
)

// Isi worklist dengan format bawaan harus sama persis dengan versi sebelum
// halaman Format Worklist ada (alat yang sudah jalan tidak boleh terpengaruh).
func TestWorklistDumpSamaDenganLama(t *testing.T) {
	lahir := time.Date(1980, 5, 12, 0, 0, 0, 0, time.UTC)
	it := WorklistItem{Accession: "RAD2612170001", StudyUID: "2.25.1", NoRM: "0-12-34-56", Nama: "BUDI SANTOSO",
		TglLahir: &lahir, JK: "L", Pemeriksaan: "Thorax PA", Modalitas: "DX", StationAE: "",
		DokterPengirim: "dr. Rina", NoRegistrasi: "RJ-1", Jadwal: time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC), CharSet: "ISO_IR 100"}
	want := strings.Join([]string{
		"# Worklist RAD2612170001 - dibuat oleh bridge-radiologi",
		"(0008,0005) CS [ISO_IR 100]",
		"(0008,0050) SH [RAD2612170001]",
		"(0008,0090) PN [dr. Rina]",
		"(0010,0010) PN [BUDI SANTOSO]",
		"(0010,0020) LO [0-12-34-56]",
		"(0010,0030) DA [19800512]",
		"(0010,0040) CS [M]",
		"(0020,000d) UI [2.25.1]",
		"(0032,1060) LO [Thorax PA]",
		"(0038,0010) LO [RJ-1]",
		"(0040,0100) SQ",
		"(fffe,e000) -",
		"(0008,0060) CS [DX]",
		"(0040,0001) AE []",
		"(0040,0002) DA [20261217]",
		"(0040,0003) TM [093000]",
		"(0040,0006) PN []",
		"(0040,0007) LO [Thorax PA]",
		"(0040,0009) SH [RAD2612170001]",
		"(fffe,e00d) -",
		"(fffe,e0dd) -",
		"(0040,1001) SH [RAD2612170001]",
	}, "\n") + "\n"
	if got := worklistDump(it); got != want {
		t.Fatalf("dump berubah:\n%s\nmau:\n%s", got, want)
	}
	it.CharSet = ""
	if strings.Contains(worklistDump(it), "(0008,0005)") {
		t.Fatal("tanpa character set, tag (0008,0005) tidak boleh ditulis")
	}
}
