package doctext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// xlsxText writes each sheet as lines of tab-separated cells.
func xlsxText(data []byte) (string, error) {
	z, err := openZip(data, "Excel")
	if err != nil {
		return "", err
	}
	var book struct {
		Calc struct {
			Full bool `xml:"fullCalcOnLoad,attr"`
		} `xml:"calcPr"`
		Sheets []struct {
			Name string `xml:"name,attr"`
			RID  string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := unmarshalPart(z, "xl/workbook.xml", &book); err != nil {
		return "", err
	}
	targets, err := relTargets(z, "xl/_rels/workbook.xml.rels", "xl")
	if err != nil {
		return "", err
	}
	strs, err := sharedStrings(z)
	if err != nil {
		return "", err
	}
	dates, err := dateStyles(z)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for _, sh := range book.Sheets {
		b, err := zipFile(z, targets[sh.RID])
		if err != nil || b == nil {
			continue
		}
		fmt.Fprintf(&sb, "Sheet “%s”:\n", sh.Name)
		if err := writeSheet(&sb, b, strs, dates, book.Calc.Full); err != nil {
			return "", err
		}
		sb.WriteString("\n")
	}
	return sb.String(), nil
}

func unmarshalPart(z *zip.Reader, name string, v any) error {
	b, err := zipFile(z, name)
	if err != nil || b == nil {
		return fmt.Errorf("couldn't read this file: %s is missing", name)
	}
	return xml.Unmarshal(b, v)
}

// relTargets maps relationship IDs to the parts they point at.
func relTargets(z *zip.Reader, name, dir string) (map[string]string, error) {
	var rels struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := unmarshalPart(z, name, &rels); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, r := range rels.Rels {
		if strings.HasPrefix(r.Target, "/") {
			out[r.ID] = strings.TrimPrefix(r.Target, "/")
		} else {
			out[r.ID] = path.Join(dir, r.Target)
		}
	}
	return out, nil
}

func sharedStrings(z *zip.Reader) ([]string, error) {
	b, err := zipFile(z, "xl/sharedStrings.xml")
	if err != nil || b == nil {
		return nil, err
	}
	var out []string
	var cur strings.Builder
	in, phonetic := false, false
	d := xml.NewDecoder(bytes.NewReader(b))
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				cur.Reset()
			case "t":
				in = !phonetic
			case "rPh":
				phonetic = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				out = append(out, cur.String())
			case "t":
				in = false
			case "rPh":
				phonetic = false
			}
		case xml.CharData:
			if in {
				cur.Write(t)
			}
		}
	}
}

// dateStyles reports which cell styles show a number as a date or time.
func dateStyles(z *zip.Reader) (map[int]bool, error) {
	b, err := zipFile(z, "xl/styles.xml")
	if err != nil || b == nil {
		return nil, err
	}
	var st struct {
		Fmts []struct {
			ID   int    `xml:"numFmtId,attr"`
			Code string `xml:"formatCode,attr"`
		} `xml:"numFmts>numFmt"`
		Xfs []struct {
			ID int `xml:"numFmtId,attr"`
		} `xml:"cellXfs>xf"`
	}
	if err := xml.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	custom := map[int]bool{}
	for _, f := range st.Fmts {
		custom[f.ID] = isDateFormat(f.Code)
	}
	out := map[int]bool{}
	for i, x := range st.Xfs {
		builtin := (x.ID >= 14 && x.ID <= 22) || (x.ID >= 45 && x.ID <= 47)
		out[i] = builtin || custom[x.ID]
	}
	return out, nil
}

var quotedOrBracketed = regexp.MustCompile(`"[^"]*"|\[[^\]]*\]|\\.`)

func isDateFormat(code string) bool {
	return strings.ContainsAny(quotedOrBracketed.ReplaceAllString(code, ""), "dmyhsDMYHS")
}

// excelTime turns a spreadsheet date number into a date, and a time if it has one.
func excelTime(v float64) string {
	t := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).Add(time.Duration(math.Round(v*86400)) * time.Second)
	if v == math.Trunc(v) {
		return t.Format("2006-01-02")
	}
	if v < 1 {
		return t.Format("15:04:05")
	}
	return t.Format("2006-01-02 15:04:05")
}

func writeSheet(sb *strings.Builder, b []byte, strs []string, dates map[int]bool, recalculate bool) error {
	var row []string
	var typ, val, formula string
	col, style := 0, 0
	in := false
	d := xml.NewDecoder(bytes.NewReader(b))
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row = row[:0]
			case "c":
				typ, val, formula, style, col = "", "", "", 0, len(row)
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "t":
						typ = a.Value
					case "s":
						style, _ = strconv.Atoi(a.Value)
					case "r":
						if c := columnIndex(a.Value); c >= len(row) {
							col = c
						}
					}
				}
			case "f":
				if err := d.DecodeElement(&formula, &t); err != nil {
					return err
				}
			case "v", "t":
				in = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v", "t":
				in = false
			case "c":
				for len(row) < col {
					row = append(row, "")
				}
				// New formulas have no cached result. After an edit, older
				// cached results can be stale until a spreadsheet app runs.
				if formula != "" && (val == "" || recalculate) {
					row = append(row, "="+formula)
				} else {
					row = append(row, cellText(typ, val, style, strs, dates))
				}
			case "row":
				for len(row) > 0 && row[len(row)-1] == "" {
					row = row[:len(row)-1]
				}
				if len(row) > 0 {
					sb.WriteString(strings.Join(row, "\t") + "\n")
				}
			}
		case xml.CharData:
			if in {
				val += string(t)
			}
		}
	}
}

func cellText(typ, val string, style int, strs []string, dates map[int]bool) string {
	switch typ {
	case "s":
		if i, err := strconv.Atoi(val); err == nil && i >= 0 && i < len(strs) {
			val = strs[i]
		}
	case "b":
		if val == "1" {
			return "TRUE"
		}
		return "FALSE"
	case "", "n":
		if f, err := strconv.ParseFloat(val, 64); err == nil && dates[style] && f >= 0 {
			return excelTime(f)
		}
	}
	return strings.Join(strings.Fields(val), " ") // one cell stays on one line
}

// columnIndex turns a cell reference like "C7" into 2.
func columnIndex(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		n = n*26 + int(r-'A'+1)
	}
	return n - 1
}

var slideName = regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`)

// pptxText writes the words on each slide, in order.
func pptxText(data []byte) (string, error) {
	z, err := openZip(data, "PowerPoint")
	if err != nil {
		return "", err
	}
	type slide struct {
		n int
		f *zip.File
	}
	var slides []slide
	for _, f := range z.File {
		if m := slideName.FindStringSubmatch(f.Name); m != nil {
			n, _ := strconv.Atoi(m[1])
			slides = append(slides, slide{n, f})
		}
	}
	sort.Slice(slides, func(i, j int) bool { return slides[i].n < slides[j].n })
	var sb strings.Builder
	for i, s := range slides {
		b, err := zipFile(z, s.f.Name)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "[Slide %d]\n", i+1)
		in := false
		d := xml.NewDecoder(bytes.NewReader(b))
		for {
			tok, err := d.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				in = t.Name.Local == "t"
			case xml.EndElement:
				if t.Name.Local == "p" {
					sb.WriteString("\n")
				}
				in = false
			case xml.CharData:
				if in {
					sb.Write(t)
				}
			}
		}
		sb.WriteString("\n")
	}
	return sb.String(), nil
}
