// Package doctext gets the plain text out of a file someone attaches to a
// question, so the assistant can read it. Word documents and PDFs are read
// with tools every Mac has; spreadsheets and slides are read here.
package doctext

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// MaxText is how much of one file's text is kept, in bytes.
const MaxText = 1 << 20

// Extract returns the text of a file named name, and whether it was cut short.
func Extract(ctx context.Context, name string, data []byte) (string, bool, error) {
	ext := strings.ToLower(filepath.Ext(name))
	var text string
	var err error
	switch ext {
	case ".pdf":
		text, err = withFile(ctx, ext, data, pdfText)
		if err == nil && strings.TrimSpace(pageMark.ReplaceAllString(text, "")) == "" {
			return "", false, errors.New("this PDF has no text to read. It may be a scan or photos of pages")
		}
	case ".doc", ".docx", ".rtf", ".odt", ".wordml", ".webarchive", ".html", ".htm":
		text, err = withFile(ctx, ext, data, textutil)
	case ".xlsx", ".xlsm":
		text, err = xlsxText(data)
	case ".pptx":
		text, err = pptxText(data)
	case ".pages", ".numbers", ".key":
		return "", false, errors.New("Ark can't read " + ext + " files. Export it as a PDF, Word or Excel file first")
	default:
		text, err = plainText(data)
	}
	if err != nil {
		return "", false, err
	}
	text = tidy(text)
	if text == "" {
		return "", false, errors.New("this file has no text in it")
	}
	if len(text) <= MaxText {
		return text, false, nil
	}
	n := MaxText
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n], true, nil
}

func plainText(data []byte) (string, error) {
	if bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("Ark can't read this kind of file. Try a PDF, Word, Excel, PowerPoint, Markdown or text file")
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if utf8.Valid(data) {
		return string(data), nil
	}
	// Older Windows programs save text this way, for example CSV from Excel.
	b, err := charmap.Windows1252.NewDecoder().Bytes(data)
	return string(b), err
}

var pageMark = regexp.MustCompile(`\[Page \d+\]`)

var blankLines = regexp.MustCompile(`\n[ \t]*(\n[ \t]*){2,}`)

func tidy(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.ReplaceAll(s, "\f", "\n\n") // page breaks
	return strings.TrimSpace(blankLines.ReplaceAllString(s, "\n\n"))
}

// withFile writes data to a temporary file, since the Mac's tools read files.
func withFile(ctx context.Context, ext string, data []byte, read func(ctx context.Context, path string) (string, error)) (string, error) {
	f, err := os.CreateTemp("", "ark-attachment-*"+ext)
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return read(ctx, f.Name())
}

func run(ctx context.Context, what, name string, args ...string) (string, error) {
	var out, msg bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &out, &msg
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", fmt.Errorf("reading %s files needs macOS", what)
		}
		if ctx.Err() != nil {
			return "", fmt.Errorf("reading this %s took too long", what)
		}
		return "", fmt.Errorf("couldn't read this %s file. It may be damaged or protected by a password", what)
	}
	return out.String(), nil
}

// textutil reads Word, RTF, OpenDocument and web pages.
func textutil(ctx context.Context, path string) (string, error) {
	return run(ctx, strings.TrimPrefix(filepath.Ext(path), "."), "textutil", "-convert", "txt", "-encoding", "UTF-8", "-stdout", path)
}

// pdfScript reads a PDF's text with PDFKit, which comes with macOS.
const pdfScript = `ObjC.import("PDFKit");
function run(argv) {
  const d = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(argv[0]));
  if (d.isNil()) throw new Error("not a PDF");
  if (d.isLocked) throw new Error("locked");
  const out = [];
  for (let i = 0; i < d.pageCount; i++) out.push("[Page " + (i + 1) + "]\n" + (d.pageAtIndex(i).string.js || ""));
  return out.join("\n\n");
}`

func pdfText(ctx context.Context, path string) (string, error) {
	return run(ctx, "PDF", "osascript", "-l", "JavaScript", "-e", pdfScript, path)
}

// zipFile returns one part of an Office file, or nil if it has no such part.
func zipFile(z *zip.Reader, name string) ([]byte, error) {
	for _, f := range z.File {
		if f.Name == name {
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer r.Close()
			var b bytes.Buffer
			_, err = b.ReadFrom(r)
			return b.Bytes(), err
		}
	}
	return nil, nil
}

func openZip(data []byte, what string) (*zip.Reader, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("couldn't read this %s file. It may be damaged or protected by a password", what)
	}
	return z, nil
}
