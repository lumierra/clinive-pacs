package xlsx

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestTulis(t *testing.T) {
	var buf bytes.Buffer
	err := Tulis(&buf, "Rincian: [uji]", "Judul & <laporan>", []Kolom{{Nama: "No"}, {Nama: "Nama"}, {Nama: "Menit"}},
		[][]any{{1, "Budi \"O'Neil\" <b>", 12.5}, {2, nil, int64(7)}, {3, "=1+1\x01", nil}})
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	isi := map[string]string{}
	for _, f := range z.File {
		r, _ := f.Open()
		b, _ := io.ReadAll(r)
		isi[f.Name] = string(b)
	}
	sh := isi["xl/worksheets/sheet1.xml"]
	for _, want := range []string{`<sheet name="Rincian- -uji-"`, "Judul &amp; &lt;laporan&gt;", `<c r="A4"><v>1</v></c>`,
		`<c r="C4" s="3"><v>12.5</v></c>`, "Budi &quot;O&#39;Neil&quot; &lt;b&gt;", `<autoFilter ref="A3:C6"/>`, `=1+1</t>`} {
		hay := sh
		if strings.HasPrefix(want, "<sheet ") {
			hay = isi["xl/workbook.xml"]
		}
		if want == "Budi &quot;O&#39;Neil&quot; &lt;b&gt;" {
			want = "Budi &quot;O'Neil&quot; &lt;b&gt;"
		}
		if !strings.Contains(hay, want) {
			t.Errorf("tidak memuat %q", want)
		}
	}
	if strings.Contains(sh, "\x01") {
		t.Error("karakter kontrol tidak dibuang")
	}
	if kolomHuruf(0) != "A" || kolomHuruf(25) != "Z" || kolomHuruf(26) != "AA" || kolomHuruf(27) != "AB" {
		t.Error("kolomHuruf salah")
	}
}
