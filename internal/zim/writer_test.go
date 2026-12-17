package zim

import (
	"bytes"
	"crypto/md5"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteStream(t *testing.T) {
	out := filepath.Join(t.TempDir(), "test.zim")
	book := Book{Main: "index", Metadata: map[string]string{"Name": "test"}}
	body := bytes.Repeat([]byte("a"), 1<<20+1)
	err := WriteStream(out, book, func(add func(Item) error) error {
		for _, p := range []string{"z", "index", "a"} {
			if err := add(Item{Path: p, Mime: "text/html", Front: true, Data: append([]byte(p), body...)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	front := a.FrontArticles()
	if len(front) != 3 || a.Clusters < 3 || a.Metadata("Name") != "test" {
		t.Fatal("missing clusters, title listing or metadata")
	}
	for i, p := range []string{"a", "index", "z"} {
		e, err := a.Entry(front[i])
		if err != nil || e.URL != p {
			t.Fatalf("entry %s: %v, %v", p, e, err)
		}
		b, err := a.Content(e)
		if err != nil || !bytes.Equal(b, append([]byte(p), body...)) {
			t.Fatalf("content of %s: %v", p, err)
		}
	}
	// A failed rebuild must leave the existing archive intact.
	stop := errors.New("stopped")
	err = WriteStream(out, book, func(add func(Item) error) error {
		if err := add(Item{Path: "index", Mime: "text/html", Data: body}); err != nil {
			return err
		}
		return stop
	})
	if err != stop {
		t.Fatal(err)
	}
	if _, err := os.Stat(out + ".part"); !os.IsNotExist(err) {
		t.Error("unfinished archive left on disk")
	}
	data, err := os.ReadFile(out)
	if err != nil || int64(len(data)) != a.Size {
		t.Fatal("lost existing archive")
	}
	sum := md5.Sum(data[:a.checksum])
	if !bytes.Equal(data[a.checksum:], sum[:]) {
		t.Fatal("invalid ZIM checksum")
	}
}
