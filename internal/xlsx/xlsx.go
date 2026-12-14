// Package xlsx menulis file Excel (.xlsx) sederhana: satu sheet, baris judul tebal & dibekukan,
// filter otomatis, angka tetap angka. Cukup untuk laporan; tanpa dependensi luar.
package xlsx

import (
	"archive/zip"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Kolom: Lebar dalam karakter (0 = otomatis dari isi).
type Kolom struct {
	Nama  string
	Lebar float64
}

// Tulis membuat workbook. Sel boleh string, int, int64, float64, atau nil (kosong).
// judul (opsional) ditulis di baris pertama, di atas header.
func Tulis(w io.Writer, sheet, judul string, kolom []Kolom, baris [][]any) error {
	z := zip.NewWriter(w)
	tulis := func(nama, isi string) error {
		f, err := z.Create(nama)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, isi)
		return err
	}
	files := []struct{ n, isi string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
		{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="` + esc(namaSheet(sheet)) + `" sheetId="1" r:id="rId1"/></sheets>` + definedName(sheet, judul, len(kolom), len(baris)) + `</workbook>`},
		// style 0 = biasa, 1 = header tebal berlatar, 2 = judul tebal besar, 3 = angka desimal 1 digit
		{"xl/styles.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><numFmts count="1"><numFmt numFmtId="164" formatCode="0.0"/></numFmts><fonts count="3"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><color rgb="FFFFFFFF"/><name val="Calibri"/></font><font><b/><sz val="13"/><name val="Calibri"/></font></fonts><fills count="3"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill><fill><patternFill patternType="solid"><fgColor rgb="FF104837"/></patternFill></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf/></cellStyleXfs><cellXfs count="4"><xf/><xf fontId="1" fillId="2" applyFont="1" applyFill="1"/><xf fontId="2" applyFont="1"/><xf numFmtId="164" applyNumberFormat="1"/></cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`},
		{"xl/worksheets/sheet1.xml", sheetXML(judul, kolom, baris)},
	}
	for _, f := range files {
		if err := tulis(f.n, f.isi); err != nil {
			return err
		}
	}
	return z.Close()
}

func namaSheet(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`[]:*?/\`, r) {
			return '-'
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > 31 {
		s = string([]rune(s)[:31])
	}
	if s == "" {
		s = "Laporan"
	}
	return s
}

// definedName: filter otomatis pada baris header.
func definedName(sheet, judul string, nKol, nBaris int) string {
	if nKol == 0 {
		return ""
	}
	h := 1
	if judul != "" {
		h = 3
	}
	return fmt.Sprintf(`<definedNames><definedName name="_xlnm._FilterDatabase" localSheetId="0" hidden="1">'%s'!$A$%d:$%s$%d</definedName></definedNames>`,
		esc(strings.ReplaceAll(namaSheet(sheet), "'", "''")), h, kolomHuruf(nKol-1), h+nBaris)
}

func sheetXML(judul string, kolom []Kolom, baris [][]any) string {
	var b strings.Builder
	hdr := 1
	if judul != "" {
		hdr = 3
	}
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetViews><sheetView workbookViewId="0">`)
	fmt.Fprintf(&b, `<pane ySplit="%d" topLeftCell="A%d" activePane="bottomLeft" state="frozen"/>`, hdr, hdr+1)
	b.WriteString(`</sheetView></sheetViews><cols>`)
	for i, k := range kolom {
		lebar := k.Lebar
		if lebar == 0 {
			lebar = float64(utf8.RuneCountInString(k.Nama)) + 2
			for _, r := range baris {
				if i < len(r) {
					if n := float64(utf8.RuneCountInString(teks(r[i]))) + 2; n > lebar {
						lebar = n
					}
				}
			}
			if lebar > 50 {
				lebar = 50
			}
		}
		fmt.Fprintf(&b, `<col min="%d" max="%d" width="%.1f" customWidth="1"/>`, i+1, i+1, lebar)
	}
	b.WriteString(`</cols><sheetData>`)
	if judul != "" {
		fmt.Fprintf(&b, `<row r="1"><c r="A1" t="inlineStr" s="2"><is><t>%s</t></is></c></row>`, esc(judul))
	}
	fmt.Fprintf(&b, `<row r="%d">`, hdr)
	for i, k := range kolom {
		fmt.Fprintf(&b, `<c r="%s%d" t="inlineStr" s="1"><is><t>%s</t></is></c>`, kolomHuruf(i), hdr, esc(k.Nama))
	}
	b.WriteString(`</row>`)
	for ri, r := range baris {
		n := hdr + 1 + ri
		fmt.Fprintf(&b, `<row r="%d">`, n)
		for ci, v := range r {
			ref := kolomHuruf(ci) + strconv.Itoa(n)
			switch x := v.(type) {
			case nil:
			case int:
				fmt.Fprintf(&b, `<c r="%s"><v>%d</v></c>`, ref, x)
			case int64:
				fmt.Fprintf(&b, `<c r="%s"><v>%d</v></c>`, ref, x)
			case float64:
				fmt.Fprintf(&b, `<c r="%s" s="3"><v>%s</v></c>`, ref, strconv.FormatFloat(x, 'f', -1, 64))
			default:
				if s := teks(v); s != "" {
					fmt.Fprintf(&b, `<c r="%s" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, esc(s))
				}
			}
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData>`)
	if len(kolom) > 0 {
		fmt.Fprintf(&b, `<autoFilter ref="A%d:%s%d"/>`, hdr, kolomHuruf(len(kolom)-1), hdr+len(baris))
	}
	b.WriteString(`</worksheet>`)
	return b.String()
}

func teks(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', 1, 64)
	}
	return fmt.Sprint(v)
}

// kolomHuruf: 0 → A, 25 → Z, 26 → AA.
func kolomHuruf(i int) string {
	s := ""
	for i >= 0 {
		s = string(rune('A'+i%26)) + s
		i = i/26 - 1
	}
	return s
}

// esc: escape XML dan buang karakter kontrol yang tidak sah di XML.
func esc(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r != 0xFFFE && r != 0xFFFF:
			b.WriteRune(r)
		}
	}
	return b.String()
}
