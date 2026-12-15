package rag

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/zim"
)

// PDFReader gets the text of PDF documents with Ark's pdftext helper, and
// keeps what it has read so a document is only ever read once.
type PDFReader struct {
	Helper string // the pdftext program; "" if this Ark has none
	Cache  string // directory for extracted text
}

// Available reports whether documents can be read here.
func (r *PDFReader) Available() bool {
	if r == nil || r.Helper == "" {
		return false
	}
	_, err := os.Stat(r.Helper)
	return err == nil
}

func (r *PDFReader) cachePath(key string) string {
	h := sha1.Sum([]byte(key))
	return filepath.Join(r.Cache, hex.EncodeToString(h[:])+".txt.gz")
}

// Cached returns the kept text for key, a name unique to the document.
func (r *PDFReader) Cached(key string) (string, bool) {
	f, err := os.Open(r.cachePath(key))
	if err != nil {
		return "", false
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return "", false
	}
	b, err := io.ReadAll(z)
	return string(b), err == nil
}

func (r *PDFReader) keep(key, text string) {
	if os.MkdirAll(r.Cache, 0o755) != nil {
		return
	}
	p := r.cachePath(key)
	f, err := os.Create(p + ".part")
	if err != nil {
		return
	}
	z := gzip.NewWriter(f)
	_, err = io.WriteString(z, text)
	if cerr := z.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p + ".part")
		return
	}
	os.Rename(p+".part", p)
}

// File returns the text of the PDF at path, pages marked as SplitPages
// expects. Key names the document in the cache.
func (r *PDFReader) File(ctx context.Context, key, path string) (string, error) {
	if t, ok := r.Cached(key); ok {
		return t, nil
	}
	if !r.Available() {
		return "", errors.New("this Ark cannot read inside PDF documents")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, r.Helper, path).Output()
	if err != nil {
		return "", err
	}
	text := strings.ToValidUTF8(string(out), "")
	r.keep(key, text)
	return text, nil
}

// Bytes is File for a document held in memory.
func (r *PDFReader) Bytes(ctx context.Context, key string, pdf []byte) (string, error) {
	if t, ok := r.Cached(key); ok {
		return t, nil
	}
	return withPDF(bytes.NewReader(pdf), func(path string) (string, error) { return r.File(ctx, key, path) })
}

// Page reads only the requested page, without adding a partial document
// to the index cache. An archived PDF is supplied as a stream instead of a path.
func (r *PDFReader) Page(ctx context.Context, path string, pdf io.Reader, page int) (string, error) {
	if !r.Available() {
		return "", errors.New("this Ark cannot read inside PDF documents")
	}
	read := func(path string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		n := strconv.Itoa(page)
		out, err := exec.CommandContext(ctx, r.Helper, path, n, n).Output()
		if err != nil {
			return "", errors.New("could not read this PDF. Try pasting the text into Translate")
		}
		text, ok := strings.CutPrefix(string(out), "\f[page "+n+"]\n")
		if !ok {
			return "", errors.New("that page was not found. Check the PDF page number")
		}
		text = strings.TrimSpace(strings.ToValidUTF8(text, ""))
		if text == "" {
			return "", errors.New("no readable text on this page. Scanned images cannot be translated")
		}
		return text, nil
	}
	if path != "" {
		return read(path)
	}
	return withPDF(pdf, read)
}

func withPDF(pdf io.Reader, read func(string) (string, error)) (string, error) {
	f, err := os.CreateTemp("", "ark-*.pdf")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, pdf)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	return read(f.Name())
}

// ArchiveBook is the articles of a ZIM archive and the PDFs inside it.
type ArchiveBook struct {
	Path  string     // the .zim file
	Name  string     // the book's name, as in its links
	PDF   *PDFReader // nil to leave PDFs out
	Split SplitOptions
}

// ArchiveLink is the reader's link for a page of a book.
func ArchiveLink(book, url string) string { return kiwix.Root + "/content/" + book + "/" + url }

func (b ArchiveBook) Docs(ctx context.Context, skip int, fn func(Doc) bool) error {
	a, err := zim.Open(b.Path)
	if err != nil {
		return err
	}
	defer a.Close()
	titles := findex.DocumentTitles(a)
	return Walk(ctx, a, skip, func(p Page) bool {
		d := Doc{Path: p.URL, Title: p.Title}
		if p.PDF != nil {
			if t := titles[p.URL]; t != "" {
				d.Title = t
			}
			if b.PDF.Available() {
				if text, err := b.PDF.Bytes(ctx, ArchiveLink(b.Name, p.URL), p.PDF); err == nil {
					d.Passages = SplitPages(text, b.Split)
				}
			}
			return fn(d)
		}
		title, text := kiwix.HTMLToText(p.HTML)
		if d.Title == "" {
			d.Title = title
		}
		d.Passages = Split(text, b.Split)
		return fn(d)
	})
}

// File is a standalone document of the library.
type File struct {
	Link  string // as the reader opens it: /files/...
	Path  string // on disk
	Title string
}

// FileBook is a set of standalone PDF documents.
type FileBook struct {
	Files []File
	PDF   *PDFReader
	Split SplitOptions
}

func (b FileBook) Docs(ctx context.Context, skip int, fn func(Doc) bool) error {
	for i := skip; i < len(b.Files); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := b.Files[i]
		d := Doc{Path: f.Link, Title: f.Title}
		if strings.EqualFold(filepath.Ext(f.Path), ".pdf") && b.PDF.Available() {
			if text, err := b.PDF.File(ctx, f.Link, f.Path); err == nil {
				d.Passages = SplitPages(text, b.Split)
			}
		}
		if !fn(d) {
			return nil
		}
	}
	return nil
}
