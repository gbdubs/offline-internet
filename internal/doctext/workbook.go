package doctext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	mainNS    = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	officeNS  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	packageNS = "http://schemas.openxmlformats.org/package/2006/relationships"
)

func xmlText(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func blankWorkbook(tables []Table) ([]byte, error) {
	book := `<workbook xmlns="` + mainNS + `" xmlns:r="` + officeNS + `"><sheets>`
	rels := `<Relationships xmlns="` + packageNS + `">`
	types := `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`
	parts := map[string]string{"_rels/.rels": `<Relationships xmlns="` + packageNS + `"><Relationship Id="rId1" Type="` + officeNS + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`}
	names := map[string]bool{}
	for i, t := range tables {
		if t.Name == "" || len([]rune(t.Name)) > 31 || strings.ContainsAny(t.Name, `\/?*[]:`) || names[strings.ToLower(t.Name)] {
			return nil, errors.New("invalid worksheet name")
		}
		names[strings.ToLower(t.Name)] = true
		id := strconv.Itoa(i + 1)
		path := "worksheets/sheet" + id + ".xml"
		book += `<sheet name="` + xmlText(t.Name) + `" sheetId="` + id + `" r:id="rId` + id + `"/>`
		rels += `<Relationship Id="rId` + id + `" Type="` + officeNS + `/worksheet" Target="` + path + `"/>`
		types += `<Override PartName="/xl/` + path + `" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`
		parts["xl/"+path] = `<worksheet xmlns="` + mainNS + `"><sheetData/></worksheet>`
	}
	parts["xl/workbook.xml"] = book + `</sheets><calcPr fullCalcOnLoad="1"/></workbook>`
	parts["xl/_rels/workbook.xml.rels"] = rels + "</Relationships>"
	parts["[Content_Types].xml"] = types + "</Types>"
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, part := range parts {
		f, err := w.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err = io.WriteString(f, part); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

var unsupportedBook = errors.New("this workbook needs a full spreadsheet app. Open it in Finder or export a simple XLSX or CSV")

// When saving, only replace the edited worksheet parts. Charts, styles,
// drawings, hidden sheets and any other untouched parts stay in the ZIP.
func workbook(data []byte, edits []Table, out *bytes.Buffer) ([]Table, error) {
	z, err := openZip(data, "Excel")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var size uint64
	for _, f := range z.File {
		if seen[f.Name] || f.UncompressedSize64 > 32<<20 || strings.HasPrefix(f.Name, "_xmlsignatures/") || strings.HasSuffix(f.Name, "vbaProject.bin") {
			return nil, unsupportedBook
		}
		seen[f.Name] = true
		size += f.UncompressedSize64
		if size > 64<<20 {
			return nil, unsupportedBook
		}
	}
	var book struct {
		Sheets []struct {
			Name  string `xml:"name,attr"`
			ID    string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
			State string `xml:"state,attr"`
		} `xml:"sheets>sheet"`
	}
	manifest, err := zipFile(z, "xl/workbook.xml")
	if err != nil {
		return nil, err
	}
	if err = xml.Unmarshal(manifest, &book); err != nil {
		return nil, err
	}
	targets, err := relTargets(z, "xl/_rels/workbook.xml.rels", "xl")
	if err != nil {
		return nil, err
	}
	strs, err := sharedStrings(z)
	if err != nil {
		return nil, err
	}
	var tables []Table
	parts := map[string][]byte{}
	for _, sh := range book.Sheets {
		if sh.State != "" && sh.State != "visible" {
			continue
		}
		name := targets[sh.ID]
		if !strings.HasPrefix(name, "xl/worksheets/") || !seen[name] {
			return nil, unsupportedBook
		}
		b, err := zipFile(z, name)
		if err != nil {
			return nil, err
		}
		ws, err := readWorksheet(b, strs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", sh.Name, err)
		}
		i := len(tables)
		tables = append(tables, Table{Name: sh.Name, Cells: ws.values})
		if err = validateTables(tables); err != nil {
			return nil, err
		}
		if edits != nil {
			if i >= len(edits) || edits[i].Name != sh.Name {
				return nil, unsupportedBook
			}
			if changed := ws.patch(b, edits[i].Cells); changed != nil {
				parts[name] = changed
			}
		}
	}
	if len(tables) == 0 || edits != nil && len(tables) != len(edits) {
		return nil, unsupportedBook
	}
	if edits == nil {
		return tables, nil
	}
	// Excel may otherwise show cached formula values from before the edit.
	if len(parts) > 0 {
		if updated := requestRecalculation(manifest); updated != nil {
			parts["xl/workbook.xml"] = updated
		}
	}
	w := zip.NewWriter(out)
	for _, file := range z.File {
		if part, ok := parts[file.Name]; ok {
			var f io.Writer
			f, err = w.Create(file.Name)
			if err == nil {
				_, err = f.Write(part)
			}
		} else {
			err = w.Copy(file)
		}
		if err != nil {
			return nil, err
		}
	}
	return tables, w.Close()
}

var calcFlag = regexp.MustCompile(`\sfullCalcOnLoad\s*=\s*("[^"]*"|'[^']*')`)

// Preserve calculation mode and other settings. A workbook without calcPr
// uses Excel's default automatic calculation.
func requestRecalculation(b []byte) []byte {
	d := xml.NewDecoder(bytes.NewReader(b))
	for {
		start := int(d.InputOffset())
		tok, err := d.Token()
		if err != nil {
			return nil
		}
		e, ok := tok.(xml.StartElement)
		if !ok || e.Name.Local != "calcPr" {
			continue
		}
		end := int(d.InputOffset()) - 1
		if b[end-1] == '/' {
			end--
		}
		open := calcFlag.ReplaceAll(b[start:end], nil)
		out := append([]byte(nil), b[:start]...)
		out = append(out, open...)
		out = append(out, ` fullCalcOnLoad="1"`...)
		return append(out, b[end:]...)
	}
}

type span struct{ start, open, end int }
type worksheet struct {
	values          [][]string
	data, dimension span
	rows            map[int]*sheetRow
}
type sheetRow struct {
	span
	cells map[int]sheetCell
}
type sheetCell struct {
	start, end int
	style      string
}

func address(row, col int) string {
	s := strconv.Itoa(row + 1)
	for col++; col > 0; col = (col - 1) / 26 {
		s = string(rune('A'+(col-1)%26)) + s
	}
	return s
}

func attr(e xml.StartElement, key string) string {
	for _, a := range e.Attr {
		if a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}

func readWorksheet(b []byte, strs []string) (*worksheet, error) {
	ws := &worksheet{rows: map[int]*sheetRow{}, values: [][]string{{""}}}
	dec := xml.NewDecoder(bytes.NewReader(b))
	var row *sheetRow
	r, c, width := -1, -1, 1
	for {
		start := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		end := int(dec.InputOffset())
		switch e := tok.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "sheetProtection", "mergeCells":
				return nil, unsupportedBook
			case "dimension":
				if e.Name.Space == mainNS {
					ws.dimension.start = start
					if err = dec.Skip(); err != nil {
						return nil, err
					}
					ws.dimension.end = int(dec.InputOffset())
				}
			case "sheetData":
				if !bytes.HasPrefix(b[start:end], []byte("<sheetData")) || e.Name.Space != mainNS || ws.data.open != 0 {
					return nil, unsupportedBook
				}
				ws.data = span{start: start, open: end}
			case "row":
				if ws.data.open == 0 || ws.data.end != 0 || row != nil || !bytes.HasPrefix(b[start:end], []byte("<row")) {
					return nil, unsupportedBook
				}
				n := r + 2
				if v := attr(e, "r"); v != "" {
					n, err = strconv.Atoi(v)
				}
				if err != nil || n <= r+1 {
					return nil, unsupportedBook
				}
				if n > 2000 || width*n > 50000 {
					return nil, tableLimit
				}
				r, c = n-1, -1
				for len(ws.values) < n {
					ws.values = append(ws.values, []string{""})
				}
				row = &sheetRow{span: span{start: start, open: end}, cells: map[int]sheetCell{}}
				ws.rows[r] = row
			case "c":
				if row == nil || e.Name.Space != mainNS {
					return nil, unsupportedBook
				}
				ref := attr(e, "r")
				col := columnIndex(ref)
				if col < 0 || col >= 128 {
					return nil, tableLimit
				}
				if col <= c || ref != address(r, col) {
					return nil, unsupportedBook
				}
				c = col
				width = max(width, c+1)
				if width*(r+1) > 50000 {
					return nil, tableLimit
				}
				var cell struct {
					V       string   `xml:"v"`
					Text    string   `xml:"is>t"`
					Runs    []string `xml:"is>r>t"`
					Formula *struct {
						Type string `xml:"t,attr"`
						Src  string `xml:",chardata"`
					} `xml:"f"`
				}
				if err = dec.DecodeElement(&cell, &e); err != nil {
					return nil, err
				}
				val := cell.V
				if f := cell.Formula; f != nil {
					if f.Type != "" && f.Type != "normal" {
						return nil, unsupportedBook
					}
					val = "=" + f.Src
				} else {
					typ := attr(e, "t")
					switch typ {
					case "s":
						i, err := strconv.Atoi(val)
						if err != nil || i < 0 || i >= len(strs) {
							return nil, unsupportedBook
						}
						val = strs[i]
					case "inlineStr":
						val = cell.Text + strings.Join(cell.Runs, "")
					case "b":
						val = cellText(typ, val, 0, nil, nil)
					case "", "n", "str", "e", "d":
					default:
						return nil, unsupportedBook
					}
					// Escape only text which would otherwise look like a
					// formula or an escaped formula. Keep ordinary apostrophes.
					if strings.HasPrefix(strings.TrimLeft(val, "'"), "=") {
						val = "'" + val
					}
				}
				for len(ws.values[r]) <= c {
					ws.values[r] = append(ws.values[r], "")
				}
				ws.values[r][c] = val
				row.cells[c] = sheetCell{start, int(dec.InputOffset()), attr(e, "s")}
			default:
				if ws.data.open != 0 && ws.data.end == 0 {
					return nil, unsupportedBook
				}
			}
		case xml.EndElement:
			switch e.Name.Local {
			case "row":
				if row == nil {
					return nil, unsupportedBook
				}
				row.end = end
				row = nil
			case "sheetData":
				ws.data.end = end
			}
		}
	}
	if ws.data.end == 0 {
		return nil, unsupportedBook
	}
	return ws, nil
}

var numberCell = regexp.MustCompile(`^[+-]?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[Ee][+-]?[0-9]+)?$`)

func writeCell(out *bytes.Buffer, r, c int, v, style string) {
	fmt.Fprintf(out, `<c r="%s"`, address(r, c))
	if style != "" {
		fmt.Fprintf(out, ` s="%s"`, xmlText(style))
	}
	switch {
	case v == "":
		out.WriteString("/>")
	case strings.HasPrefix(v, "=") && len(v) > 1:
		fmt.Fprintf(out, "><f>%s</f></c>", xmlText(v[1:]))
	case numberCell.MatchString(v) && len(v) <= 15:
		fmt.Fprintf(out, "><v>%s</v></c>", v)
	default:
		if strings.HasPrefix(strings.TrimLeft(v, "'"), "=") {
			v = strings.TrimPrefix(v, "'")
		}
		fmt.Fprintf(out, ` t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, xmlText(v))
	}
}

// Copy the original row and cell XML verbatim for untouched values, including
// rich strings and formula metadata. Empty sheetData and row may self-close.
func (ws *worksheet) patch(b []byte, rows [][]string) []byte {
	var body bytes.Buffer
	changed := len(rows) != len(ws.values)
	for r := 0; r < max(len(rows), len(ws.values)); r++ {
		var old, next []string
		if r < len(ws.values) {
			old = ws.values[r]
		}
		if r < len(rows) {
			next = rows[r]
		}
		row := ws.rows[r]
		if slices.Equal(old, next) {
			if row != nil {
				body.Write(b[row.start:row.end])
			}
			continue
		}
		changed = true
		if r >= len(rows) {
			continue
		}
		var cells bytes.Buffer
		for c, v := range next {
			var cell sheetCell
			if row != nil {
				cell = row.cells[c]
			}
			if c < len(old) && v == old[c] {
				cells.Write(b[cell.start:cell.end])
				continue
			}
			writeCell(&cells, r, c, v, cell.style)
		}
		if row == nil && cells.Len() == 0 {
			continue
		}
		if row == nil {
			fmt.Fprintf(&body, `<row r="%d">`, r+1)
		} else {
			body.Write(bytes.TrimSuffix(b[row.start:row.open-1], []byte("/")))
			body.WriteByte('>')
		}
		body.Write(cells.Bytes())
		body.WriteString("</row>")
	}
	if !changed {
		return nil
	}
	var result bytes.Buffer
	// The previous optional used range may exclude new rows or columns.
	if d := ws.dimension; d.end > 0 && d.end <= ws.data.start {
		result.Write(b[:d.start])
		result.Write(b[d.end:ws.data.start])
	} else {
		result.Write(b[:ws.data.start])
	}
	result.Write(bytes.TrimSuffix(b[ws.data.start:ws.data.open-1], []byte("/")))
	result.WriteByte('>')
	result.Write(body.Bytes())
	result.WriteString("</sheetData>")
	result.Write(b[ws.data.end:])
	return result.Bytes()
}
