package doctext

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// Table contains the editable values of one visible worksheet. Keep ragged
// rows so an edit in one CSV field doesn't add columns to every other row.
type Table struct {
	Name  string     `json:"name"`
	Cells [][]string `json:"cells"`
}

var tableLimit = errors.New("use a smaller sheet (up to 2,000 rows, 128 columns and 50,000 cells per sheet)")

func validateTables(tables []Table) error {
	if len(tables) == 0 || len(tables) > 32 {
		return errors.New("choose a workbook with 1–32 visible sheets")
	}
	total, size := 0, 0
	for _, t := range tables {
		if len(t.Cells) == 0 {
			return errors.New("a sheet needs at least one row")
		}
		width := 1
		for _, row := range t.Cells {
			if len(row) == 0 {
				return errors.New("each row needs at least one cell")
			}
			width = max(width, len(row))
			for _, v := range row {
				size += len(v)
				if size > 8<<20 || len(v) > 32767 || strings.IndexFunc(v, func(r rune) bool { return r < 32 && r != '\t' && r != '\n' && r != '\r' }) >= 0 {
					return errors.New("use plain text cells up to 32,767 bytes and up to 8 MB of text per workbook")
				}
			}
		}
		total += width * len(t.Cells)
		if width > 128 || len(t.Cells) > 2000 || width*len(t.Cells) > 50000 || total > 100000 {
			return tableLimit
		}
	}
	return nil
}

var bom = []byte{0xef, 0xbb, 0xbf}

func ReadTables(ext string, data []byte) ([]Table, error) {
	if ext == ".xlsx" {
		return workbook(data, nil, nil)
	}
	if ext != ".csv" && ext != ".tsv" || !utf8.Valid(data) {
		return nil, errors.New("choose a UTF-8 CSV or TSV file, or an XLSX workbook")
	}
	data = bytes.TrimPrefix(data, bom)
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	if ext == ".tsv" {
		r.Comma = '\t'
	}
	var rows [][]string
	for {
		start := r.InputOffset()
		row, err := r.Read()
		// encoding/csv skips blank physical lines between records.
		for start < r.InputOffset() {
			switch {
			case data[start] == '\n':
				start++
			case bytes.HasPrefix(data[start:], []byte("\r\n")):
				start += 2
			default:
				start = r.InputOffset()
				continue
			}
			rows = append(rows, []string{""})
			if len(rows) > 2000 {
				return nil, tableLimit
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(rows) >= 2000 || len(row) > 128 {
			return nil, tableLimit
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		rows = [][]string{{""}}
	}
	out := []Table{{Name: "Table", Cells: rows}}
	return out, validateTables(out)
}

// WriteTables uses the current file as a template. A nil template creates
// a standalone file, including when exporting a table from a document.
func WriteTables(ext string, original []byte, tables []Table) ([]byte, error) {
	if err := validateTables(tables); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if ext == ".xlsx" {
		if original == nil {
			var err error
			original, err = blankWorkbook(tables)
			if err != nil {
				return nil, err
			}
		}
		_, err := workbook(original, tables, &out)
		return out.Bytes(), err
	}
	if (ext != ".csv" && ext != ".tsv") || len(tables) != 1 {
		return nil, errors.New("choose one sheet for CSV or TSV")
	}
	if bytes.HasPrefix(original, bom) {
		out.Write(bom)
	}
	sep, nl := ",", "\n"
	if ext == ".tsv" {
		sep = "\t"
	}
	if bytes.Contains(original, []byte("\r\n")) {
		nl = "\r\n"
	}
	for i, row := range tables[0].Cells {
		for j, v := range row {
			if j > 0 {
				out.WriteString(sep)
			}
			if strings.ContainsAny(v, sep+"\"\r\n") || len(row) == 1 && v == "" {
				out.WriteString("\"" + strings.ReplaceAll(v, "\"", "\"\"") + "\"")
			} else {
				out.WriteString(v)
			}
		}
		if i+1 < len(tables[0].Cells) || len(original) == 0 || original[len(original)-1] == '\n' {
			out.WriteString(nl)
		}
	}
	return out.Bytes(), nil
}
