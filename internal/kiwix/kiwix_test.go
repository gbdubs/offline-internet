package kiwix

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestRSSWithFormattedTotal(t *testing.T) {
	var f rss
	err := xml.NewDecoder(strings.NewReader(`<rss><channel><totalResults>1,671</totalResults>
	<item><title>A</title><link>/kiwix/content/b/a</link><description>x &lt;b&gt;y&lt;/b&gt;</description><book><title>B</title></book><wordCount>8,089</wordCount></item></channel></rss>`)).Decode(&f)
	if err != nil || len(f.Channel.Items) != 1 || f.Channel.Total != "1,671" {
		t.Fatalf("%v %+v", err, f)
	}
	if atoiFormatted(f.Channel.Items[0].WordCount) != 8089 {
		t.Error("word count")
	}
}

func TestHTMLToText(t *testing.T) {
	title, text := HTMLToText([]byte(`<html><head><title>Burns</title><script>x()</script></head><body>
	<h2>First aid</h2><p>Cool the burn with <b>running water</b>.</p><ul><li>Remove rings</li><li>Cover loosely</li></ul>
	<div class="navbox">junk</div></body></html>`))
	if title != "Burns" {
		t.Errorf("title %q", title)
	}
	for _, want := range []string{"## First aid", "Cool the burn with running water.", "- Remove rings"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "junk") || strings.Contains(text, "x()") {
		t.Errorf("boilerplate leaked:\n%s", text)
	}
}

// Status and the list of books answer at once while the server is starting,
// which can take a minute on a slow drive, and Stop ends a start in progress.
func TestStatusAnswersWhileStarting(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o755)
	// A kiwix-serve that takes a while and never answers.
	os.WriteFile(filepath.Join(bin, "kiwix-serve"), []byte("#!/bin/sh\nsleep 30\n"), 0o755)
	t.Setenv("ARK_RUNTIME", bin)
	lib, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	zim := filepath.Join(lib.ContentDir(catalog.KindZIM), "a_en_2026-01.zim")
	os.MkdirAll(filepath.Dir(zim), 0o755)
	os.WriteFile(zim, []byte("x"), 0o644)
	rel, _ := filepath.Rel(lib.Dir, zim)
	lib.Put(&library.Installed{ID: "a", Item: &catalog.Item{ID: "a", Kind: catalog.KindZIM}, Files: []library.File{{Path: rel}}})
	s := New(lib)
	done := make(chan error, 1)
	go func() { done <- s.Sync() }()
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	if running, _, _, _ := s.Status(); running {
		t.Fatal("not running yet")
	}
	s.Books()
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("status waited %v for the server to start", d)
	}
	s.Stop()
	select {
	case err := <-done:
		if err != errStopped {
			t.Fatalf("a stop ends the start: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop didn't end the start")
	}
	if running, _, _, _ := s.Status(); running {
		t.Fatal("stopped")
	}
}
