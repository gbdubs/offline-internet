package kiwix

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
)

func TestOpenContentStreamsLargeDocuments(t *testing.T) {
	const size = (16 << 20) + 1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != Root+"/content/book/doc.pdf" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		buf := make([]byte, 32<<10)
		for n := size; n > 0; n -= len(buf) {
			if _, err := w.Write(buf[:min(n, len(buf))]); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	s := Server{cmd: &exec.Cmd{}, port: srv.Listener.Addr().(*net.TCPAddr).Port}
	body, kind, err := s.OpenContent(t.Context(), Root+"/content/book/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if n, err := io.Copy(io.Discard, body); err != nil || n != size || kind != "application/pdf" {
		t.Fatalf("read %d %s: %v", n, kind, err)
	}
	if _, _, err := s.OpenContent(t.Context(), Root+"/content/book/missing.pdf"); err == nil {
		t.Fatal("expected missing document error")
	}
}
