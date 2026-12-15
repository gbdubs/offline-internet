package rag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPDFPage(t *testing.T) {
	dir := t.TempDir()
	r := PDFReader{Helper: filepath.Join(dir, "pdftext"), Cache: filepath.Join(dir, "cache")}
	if err := os.WriteFile(r.Helper, []byte(`#!/bin/sh
test -f "$1" && test "$2" = "$3" || exit 1
case "$2" in
  2) printf '\f[page 2]\nSecond page\n' ;;
  3) printf '\f[page 3]\n  \n' ;;
esac
`), 0755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{r.Helper, ""} {
		got, err := r.Page(t.Context(), path, strings.NewReader("pdf"), 2)
		if err != nil || got != "Second page" {
			t.Fatalf("%q: %v", got, err)
		}
	}
	for page, want := range map[int]string{3: "no readable text", 4: "not found"} {
		if _, err := r.Page(t.Context(), r.Helper, nil, page); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("page %d: %v", page, err)
		}
	}
	if _, err := os.Stat(r.Cache); !os.IsNotExist(err) {
		t.Fatal("single page must not populate the cache")
	}
}
