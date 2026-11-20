package doctext

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func zipOf(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range parts {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func extract(t *testing.T, name string, data []byte) string {
	t.Helper()
	text, _, err := Extract(context.Background(), name, data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return text
}

func TestPlainText(t *testing.T) {
	if got := extract(t, "notes.md", []byte("\xef\xbb\xbf# Water\r\n\r\n\r\n\r\nBoil it.")); got != "# Water\n\nBoil it." {
		t.Errorf("markdown: %q", got)
	}
	if got := extract(t, "list.csv", []byte("caf\xe9,2")); got != "café,2" {
		t.Errorf("Windows text: %q", got)
	}
	if _, _, err := Extract(context.Background(), "a.bin", []byte("PK\x03\x04\x00\x00")); err == nil {
		t.Error("binary file was read as text")
	}
	if _, _, err := Extract(context.Background(), "a.txt", []byte(" \n ")); err == nil {
		t.Error("empty file gave no error")
	}
	if _, _, err := Extract(context.Background(), "a.pages", []byte("x")); err == nil || !strings.Contains(err.Error(), "Export") {
		t.Errorf("pages: %v", err)
	}
	long, cut, err := Extract(context.Background(), "a.txt", []byte(strings.Repeat("é", MaxText)))
	if err != nil || !cut || len(long) > MaxText || !strings.HasSuffix(long, "é") {
		t.Errorf("long file: cut=%v len=%d err=%v", cut, len(long), err)
	}
}

const rel = `http://schemas.openxmlformats.org/officeDocument/2006/relationships`

func TestXLSX(t *testing.T) {
	data := zipOf(t, map[string]string{
		"xl/workbook.xml": `<workbook xmlns:r="` + rel + `"><sheets>
			<sheet name="Stores" sheetId="1" r:id="rId2"/><sheet name="Empty" sheetId="2" r:id="rId9"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId2" Target="worksheets/sheet1.xml"/>
			<Relationship Id="rId9" Target="/xl/worksheets/sheet2.xml"/></Relationships>`,
		"xl/sharedStrings.xml": `<sst><si><t>Item</t></si><si><r><t>Rice</t></r><r><t xml:space="preserve"> (white)</t></r><rPh><t>x</t></rPh></si><si><t>Bought</t></si></sst>`,
		"xl/styles.xml":        `<styleSheet><numFmts><numFmt numFmtId="164" formatCode="&quot;Day&quot; d mmm"/><numFmt numFmtId="165" formatCode="0.0&quot;kg&quot;"/></numFmts><cellXfs><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="165"/><xf numFmtId="164"/></cellXfs></styleSheet>`,
		"xl/worksheets/sheet1.xml": `<worksheet><sheetData>
			<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="inlineStr"><is><t>Kilos</t></is></c><c r="D1" t="s"><v>2</v></c></row>
			<row r="2"><c r="A2" t="s"><v>1</v></c><c r="B2" s="2"><f>SUM(1,1)</f><v>2.5</v></c><c r="C2" t="b"><v>1</v></c><c r="D2" s="1"><v>45231</v></c><c r="E2" s="3"><v>45231.5</v></c></row>
			<row r="3"><c r="A3"/></row></sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml": `<worksheet><sheetData/></worksheet>`,
	})
	want := "Sheet “Stores”:\nItem\tKilos\t\tBought\nRice (white)\t2.5\tTRUE\t2023-11-01\t2023-11-01 12:00:00\n\nSheet “Empty”:"
	if got := extract(t, "stores.xlsx", data); got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if _, _, err := Extract(context.Background(), "bad.xlsx", []byte("not a zip")); err == nil {
		t.Error("bad spreadsheet gave no error")
	}
}

func TestPPTX(t *testing.T) {
	slide := func(lines ...string) string {
		var sb strings.Builder
		for _, l := range lines {
			sb.WriteString("<a:p><a:r><a:t>" + l + "</a:t></a:r></a:p>")
		}
		return `<p:sld xmlns:a="a" xmlns:p="p"><p:txBody>` + sb.String() + `</p:txBody></p:sld>`
	}
	data := zipOf(t, map[string]string{
		"ppt/slides/slide10.xml":            slide("Last"),
		"ppt/slides/slide2.xml":             slide("Filters", "Sand &amp; charcoal"),
		"ppt/slides/_rels/slide2.xml.rels":  "<Relationships/>",
		"ppt/notesSlides/notesSlide1.xml":   slide("not shown"),
		"ppt/slideLayouts/slideLayout1.xml": slide("layout"),
	})
	want := "[Slide 1]\nFilters\nSand & charcoal\n\n[Slide 2]\nLast"
	if got := extract(t, "talk.pptx", data); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// onePagePDF is the smallest PDF that shows a line of text.
func onePagePDF(line string) []byte {
	stream := "BT /F1 12 Tf 20 150 Td (" + line + ") Tj ET"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var offs []int
	for i, o := range objs {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return b.Bytes()
}

func TestMacFormats(t *testing.T) {
	if _, err := exec.LookPath("textutil"); err != nil {
		t.Skip("needs macOS")
	}
	if got := extract(t, "water.pdf", onePagePDF("Boil water for one minute.")); got != "[Page 1]\nBoil water for one minute." {
		t.Errorf("pdf: %q", got)
	}
	if _, _, err := Extract(context.Background(), "scan.pdf", onePagePDF("")); err == nil || !strings.Contains(err.Error(), "scan") {
		t.Errorf("pdf without text: %v", err)
	}
	if _, _, err := Extract(context.Background(), "bad.pdf", []byte("nope")); err == nil {
		t.Error("bad pdf gave no error")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	os.WriteFile(src, []byte("Purify with bleach: 8 drops per gallon — wait 30 min."), 0o644)
	if err := exec.Command("textutil", "-convert", "docx", src, "-output", filepath.Join(dir, "a.docx")).Run(); err != nil {
		t.Fatal(err)
	}
	docx, _ := os.ReadFile(filepath.Join(dir, "a.docx"))
	if got := extract(t, "a.docx", docx); got != "Purify with bleach: 8 drops per gallon — wait 30 min." {
		t.Errorf("docx: %q", got)
	}
}
