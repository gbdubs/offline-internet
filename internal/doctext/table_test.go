package doctext

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestDelimitedTables(t *testing.T) {
	for _, tc := range []struct {
		ext, raw string
		cells    [][]string
	}{
		{".csv", "\ufeffName,Cost\r\n\r\n\"Été, \"\"rain\"\"\",3\r\n\"two\nlines\"\r\n", [][]string{{"Name", "Cost"}, {""}, {`Été, "rain"`, "3"}, {"two\nlines"}}},
		{".tsv", "1\t2\n\nlast\t", [][]string{{"1", "2"}, {""}, {"last", ""}}},
		{".csv", "one\n\n\n", [][]string{{"one"}, {""}, {""}}},
	} {
		tables, err := ReadTables(tc.ext, []byte(tc.raw))
		if err != nil || !reflect.DeepEqual(tables[0].Cells, tc.cells) {
			t.Fatal(tables, err)
		}
		b, err := WriteTables(tc.ext, []byte(tc.raw), tables)
		if err != nil || bytes.HasPrefix(b, bom) != strings.HasPrefix(tc.raw, "\ufeff") || bytes.Contains(b, []byte("\r\n")) != strings.Contains(tc.raw, "\r\n") {
			t.Fatal(string(b), err)
		}
		after, err := ReadTables(tc.ext, b)
		if err != nil || !reflect.DeepEqual(tables, after) {
			t.Fatal(after, err)
		}
	}
	for _, bad := range []string{"\"oops", "a\x00b", strings.Repeat(",", 129)} {
		if _, err := ReadTables(".csv", []byte(bad)); err == nil {
			t.Fatal("accepted malformed or oversized CSV")
		}
	}
}

func TestWorkbookEdits(t *testing.T) {
	want := []Table{{"Costs & labor", [][]string{{"Été", "001", "=SUM(A2:B2)"}, {"2", "3", "a\nb<&"}}}, {"Second", [][]string{{"Hello", "'tis", "'=1+2", "''=literal"}}}}
	data, err := WriteTables(".xlsx", nil, want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadTables(".xlsx", data)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	if text := extract(t, "Costs.xlsx", data); !strings.Contains(text, "Été") || !strings.Contains(text, "Hello") || !strings.Contains(text, "=SUM(A2:B2)") {
		t.Fatal(text)
	}
	got[0].Cells[1][0] = "4"
	got[0].Cells = append(got[0].Cells, []string{"", "Water"})
	data, err = WriteTables(".xlsx", data, got)
	if err != nil {
		t.Fatal(err)
	}
	next, err := ReadTables(".xlsx", data)
	if err != nil || !reflect.DeepEqual(next, got) {
		t.Fatal(next, err)
	}
}

func TestWorkbookResizeAndCalculation(t *testing.T) {
	for _, tag := range []string{`<calcPr calcMode="auto" fullCalcOnLoad="0"/>`, `<calcPr calcMode="auto"></calcPr>`} {
		b := requestRecalculation([]byte("<workbook>" + tag + "</workbook>"))
		if !bytes.Contains(b, []byte(`calcMode="auto" fullCalcOnLoad="1"`)) || bytes.Count(b, []byte("fullCalcOnLoad")) != 1 {
			t.Fatal(string(b))
		}
	}
	var data []byte
	for _, cells := range [][][]string{{{""}}, {{"A", ""}, {"", ""}}, {{"A"}}} {
		want := []Table{{"Data", cells}}
		var err error
		data, err = WriteTables(".xlsx", data, want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ReadTables(".xlsx", data)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatal(got, err)
		}
	}
}

func TestPreserveWorkbookParts(t *testing.T) {
	sheet := `<worksheet xmlns="` + mainNS + `"><dimension ref="A1:B3"/><sheetData><row r="1" ht="24"><c r="A1" t="s"><v>0</v></c><c r="B1" s="4"><v>2</v></c></row><row r="3"><c r="B3"><f>AVERAGE(B1:B2)</f><v>2</v></c></row></sheetData><pageMargins left="1"/></worksheet>`
	parts := map[string]string{
		"xl/workbook.xml":            `<workbook xmlns:r="` + rel + `"><sheets><sheet name="Data" r:id="s1"/><sheet name="Hidden" state="hidden" r:id="s2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="s1" Target="/xl/worksheets/data.xml"/><Relationship Id="s2" Target="worksheets/hidden.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst><si><r><t>Part </t></r><r><t>name</t></r></si></sst>`,
		"xl/worksheets/data.xml":     sheet, "xl/worksheets/hidden.xml": "hidden", "xl/styles.xml": "styles", "xl/media/image1.png": "image",
	}
	data := zipOf(t, parts)
	tables, err := ReadTables(".xlsx", data)
	if err != nil || len(tables) != 1 || tables[0].Cells[0][0] != "Part name" || tables[0].Cells[2][1] != "=AVERAGE(B1:B2)" {
		t.Fatal(tables, err)
	}
	tables[0].Cells[0][1] = "5"
	tables[0].Cells[1] = []string{"New"}
	edited, err := WriteTables(".xlsx", data, tables)
	if err != nil {
		t.Fatal(err)
	}
	z, err := openZip(edited, "Test")
	if err != nil {
		t.Fatal(err)
	}
	for path, original := range parts {
		raw, err := zipFile(z, path)
		if err != nil {
			t.Fatal(err)
		}
		if path == "xl/worksheets/data.xml" {
			for _, s := range []string{`ht="24"`, `s="4"><v>5`, `<c r="A1" t="s"><v>0`, "AVERAGE(B1:B2)", `<pageMargins left="1"/>`} {
				if !strings.Contains(string(raw), s) {
					t.Fatal(string(raw))
				}
			}
		} else if string(raw) != original {
			t.Fatal(path)
		}
	}
	for _, bad := range []string{"<mergeCells/>", "<sheetProtection/>"} {
		parts["xl/worksheets/data.xml"] = strings.Replace(sheet, "</worksheet>", bad+"</worksheet>", 1)
		if _, err := ReadTables(".xlsx", zipOf(t, parts)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
