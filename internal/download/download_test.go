package download

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func payload(n int) ([]byte, string) {
	b := make([]byte, n)
	rand.New(rand.NewSource(1)).Read(b)
	h := sha256.Sum256(b)
	return b, hex.EncodeToString(h[:])
}

func rangeServer(data []byte, failEvery int64) (*httptest.Server, *atomic.Int64) {
	var n atomic.Int64
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failEvery > 0 && n.Add(1)%failEvery == 0 {
			http.Error(w, "flaky", 503)
			return
		}
		http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(data))
	})), &n
}

func TestChunkedMirrorsAndVerify(t *testing.T) {
	data, sum := payload(3*ChunkSize + 12345)
	good, _ := rangeServer(data, 0)
	defer good.Close()
	flaky, _ := rangeServer(data, 2)
	defer flaky.Close()
	dead := "http://127.0.0.1:1/nothing"

	dest := filepath.Join(t.TempDir(), "out.bin")
	got, err := Fetch(context.Background(), Request{URLs: []string{good.URL, flaky.URL, dead}, Dest: dest, SHA256: sum})
	if err != nil {
		t.Fatal(err)
	}
	if got != sum {
		t.Fatalf("sum %s", got)
	}
	b, _ := os.ReadFile(dest)
	if !bytes.Equal(b, data) {
		t.Fatal("content mismatch")
	}
	if _, err := os.Stat(dest + ".part.json"); !os.IsNotExist(err) {
		t.Fatal("state file left behind")
	}
}

func TestResumeKeepsCompletedChunks(t *testing.T) {
	data, sum := payload(4 * ChunkSize)
	srv, hits := rangeServer(data, 0)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")

	ctx, cancel := context.WithCancel(context.Background())
	_, err := Fetch(ctx, Request{URLs: []string{srv.URL}, Dest: dest, SHA256: sum, Progress: func(p Progress) {
		if p.Done >= 2*ChunkSize {
			cancel()
		}
	}})
	if err == nil {
		t.Skip("finished before cancellation; machine too fast for this test")
	}
	before := hits.Load()
	if _, err := Fetch(context.Background(), Request{URLs: []string{srv.URL}, Dest: dest, SHA256: sum}); err != nil {
		t.Fatal(err)
	}
	if hits.Load()-before > 1+4 {
		t.Errorf("resume re-downloaded too much: %d requests", hits.Load()-before)
	}
}

func TestChecksumMismatchDiscards(t *testing.T) {
	data, _ := payload(ChunkSize + 10)
	srv, _ := rangeServer(data, 0)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	_, err := Fetch(context.Background(), Request{URLs: []string{srv.URL}, Dest: dest, SHA256: strings.Repeat("0", 64)})
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("want checksum error, got %v", err)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatal("bad partial file kept")
	}
}

func TestDamagedPiecesAreRepairedNotRedownloaded(t *testing.T) {
	data, sum := payload(3 * ChunkSize)
	const piece = 1 << 20
	var pieces []string
	for off := 0; off < len(data); off += piece {
		h := sha1.Sum(data[off:min(off+piece, len(data))])
		pieces = append(pieces, hex.EncodeToString(h[:]))
	}
	var served atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	part := dest + ".part"
	// A nearly complete download whose second chunk was damaged on disk.
	bad := append([]byte(nil), data...)
	bad[ChunkSize+5] ^= 0xff
	if err := os.WriteFile(part, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	st := &partState{URL: srv.URL, Size: int64(len(data)), Chunk: ChunkSize, Done: []byte{0b111}}
	b, _ := json.Marshal(st)
	os.WriteFile(part+".json", b, 0o644)
	got, err := Fetch(context.Background(), Request{URLs: []string{srv.URL}, Dest: dest, Size: int64(len(data)), SHA256: sum, Pieces: pieces, PieceSize: piece})
	if err != nil || got != sum {
		t.Fatalf("got %s err %v", got, err)
	}
	if n := served.Load(); n != 2 { // one probe, one damaged chunk
		t.Errorf("repair made %d requests, want a probe and the damaged chunk", n)
	}
}

func TestPresentButDamagedFileIsReplaced(t *testing.T) {
	data, sum := payload(ChunkSize + 7)
	srv, _ := rangeServer(data, 0)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	bad := append([]byte(nil), data...)
	bad[3] ^= 1
	os.WriteFile(dest, bad, 0o644)
	if _, err := Fetch(context.Background(), Request{URLs: []string{srv.URL}, Dest: dest, Size: int64(len(data)), SHA256: sum}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); !bytes.Equal(b, data) {
		t.Fatal("damaged file was kept")
	}
}

func TestServerWithoutRangesStillWorks(t *testing.T) {
	data, sum := payload(ChunkSize + 99)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	if _, err := Fetch(context.Background(), Request{URLs: []string{srv.URL}, Dest: dest, Size: int64(len(data)), SHA256: sum}); err != nil {
		t.Fatal(err)
	}
}

func TestMeta4(t *testing.T) {
	m, err := ParseMeta4(strings.NewReader(`<?xml version="1.0"?><metalink xmlns="urn:ietf:params:xml:ns:metalink">
<publisher><url>https://kiwix.org</url></publisher>
<file name="a.zim"><size>42</size><hash type="sha-256">abc</hash>
<pieces length="4" type="sha-1"><hash>aa</hash><hash>bb</hash></pieces><url priority="2">https://b/a.zim</url><url priority="1">https://a/a.zim</url></file></metalink>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Pieces) != 2 || m.PieceSize != 4 {
		t.Fatalf("pieces %+v", m)
	}
	if m.Size != 42 || m.SHA256 != "abc" || len(m.URLs) != 2 || m.URLs[0] != "https://a/a.zim" {
		t.Fatalf("%+v", m)
	}
}

func TestEndgameRacesSlowMirror(t *testing.T) {
	data, sum := payload(3 * ChunkSize)
	fast, _ := rangeServer(data, 0)
	defer fast.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select { // a mirror that accepts the request and then hangs
		case <-time.After(60 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	start := time.Now()
	if _, err := Fetch(context.Background(), Request{URLs: []string{slow.URL, fast.URL}, Dest: dest, SHA256: sum}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v; slow mirror should have been raced", d)
	}
}
