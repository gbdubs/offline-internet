package places

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func TestGroupedFormatKeepsPositions(t *testing.T) {
	var pts []Point
	for i := range 500 {
		pts = append(pts, Point{Name: "Starbucks", Lat: 39.7 + float64(i%37)*0.013, Lon: -105 - float64(i%23)*0.021, Type: "Coffee"})
	}
	pts = append(pts, Point{Name: "Bus stop", Lat: -14.27, Lon: -170.7, Type: "Bus station"}, Point{Name: "Tiny", Lat: 13.47, Lon: 144.75, Type: "Grocery"})
	for _, scale := range []int{100000, 20000} {
		p := filepath.Join(t.TempDir(), "x"+Ext)
		if err := WriteScaled(p, "Stores", pts, scale); err != nil {
			t.Fatal(err)
		}
		var got []Point
		title, err := Read(p, func(x Point) { got = append(got, x) })
		if err != nil || title != "Stores" {
			t.Fatal(title, err)
		}
		if len(got) != len(pts) {
			t.Fatalf("kept %d of %d", len(got), len(pts))
		}
		seen := map[string]bool{}
		for _, g := range got {
			seen[g.Name] = true
			ok := false
			for _, w := range pts {
				if w.Name == g.Name && math.Abs(w.Lat-g.Lat) <= 1/float64(scale) && math.Abs(w.Lon-g.Lon) <= 1/float64(scale) {
					ok = true
					break
				}
			}
			if !ok {
				t.Fatalf("scale %d: %+v isn't where it was", scale, g)
			}
		}
		if len(seen) != 3 {
			t.Fatalf("names: %v", seen)
		}
	}
}

func TestOlderFormatStillReads(t *testing.T) {
	enc, _ := zstd.NewWriter(nil)
	b := enc.EncodeAll([]byte("#ark-places 1\tOld set\nMount Elbert\t39.11780\t-106.44540\tPeak\n"), nil)
	p := filepath.Join(t.TempDir(), "old"+Ext)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	var got []Point
	title, err := Read(p, func(x Point) { got = append(got, x) })
	if err != nil || title != "Old set" || len(got) != 1 || got[0].Name != "Mount Elbert" || got[0].Lat != 39.1178 {
		t.Fatal(title, err, got)
	}
}

const finder = `{"type":"FeatureCollection","features":[
{"type":"Feature","properties":{"amenity":"cafe","brand":"Starbucks","name":"Starbucks","addr:country":"US"},"geometry":{"type":"Point","coordinates":[-105.27,40.01]}},
{"type":"Feature","properties":{"amenity":"pharmacy","name":"CVS Pharmacy #1234","addr:country":"US"},"geometry":{"type":"Point","coordinates":[-105.2,40.0]}},
{"type":"Feature","properties":{"shop":"doityourself","brand":"Lowe's","addr:country":"US"},"geometry":null},
{"type":"Feature","properties":{"amenity":"cafe","brand":"Starbucks","addr:country":"CA"},"geometry":{"type":"Point","coordinates":[-79.4,43.7]}},
{"type":"Feature","properties":{"amenity":"library","name":"Boulder Public Library","addr:country":"US"},"geometry":{"type":"Point","coordinates":[-105.28,40.01]}},
{"type":"Feature","properties":{"highway":"services","name":"Love's Travel Stop","addr:country":"US"},"geometry":{"type":"Point","coordinates":[-104.8,39.7]}},
{"type":"Feature","properties":{"leisure":"park","name":"A park","addr:country":"US"},"geometry":{"type":"Point","coordinates":[-105.0,40.0]}},
{"type":"Feature","properties":{"amenity":"fuel","brand":"Shell","addr:country":"US"},"geometry":{"type":"LineString","coordinates":[[-105,40],[-105.1,40.1]]}},
{"type":"Feature","properties":{"amenity":"fuel","brand":"Shell","addr:country":"US"},"geometry":{"type":"Point","coordinates":[-105.1,40.1]}},
`

func TestReadStores(t *testing.T) {
	wanted, got, err := readStores(strings.NewReader(finder)) // cut off before the end
	if err == nil {
		t.Fatal("a cut-off file is reported")
	}
	// Starbucks, CVS, Lowe's (no position), library, Love's, two Shells.
	if wanted != 7 || len(got) != 5 {
		t.Fatalf("wanted %d, kept %d: %+v", wanted, len(got), got)
	}
	if got[1].brand != "CVS Pharmacy" || got[1].kind != "Pharmacy" {
		t.Fatalf("store numbers are dropped: %+v", got[1])
	}
	if got[3].kind != "Gas station" || got[4].brand != "Shell" {
		t.Fatalf("travel centers are gas stations: %+v", got)
	}

	var many []store
	for range chainSize {
		many = append(many, store{"Starbucks", "Starbucks", "Coffee", 40, -105})
	}
	many = append(many, store{"Joe's Beans", "Joe's Beans", "Coffee", 40, -105}, store{"", "Boulder Public Library", "Library", 40, -105})
	pts := nameStores(many)
	if pts[0].Name != "Starbucks" || pts[chainSize].Name != "Coffee" || pts[chainSize+1].Name != "Boulder Public Library" {
		t.Fatalf("chains keep their names, small shops become their kind, libraries keep theirs: %+v", pts[chainSize:])
	}
}

// One file of an archive on a server is read without downloading the rest.
func TestRangeReaderReadsOneEntry(t *testing.T) {
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	for _, name := range []string{"output/big.geojson", "output/shell_us.geojson"} {
		w, _ := zw.Create(name)
		if name == "output/big.geojson" {
			io.CopyN(w, rand.NewChaCha8([32]byte{}), 3<<20) // noise, which doesn't compress
		} else {
			io.WriteString(w, strings.TrimSuffix(finder, ",\n")+"]}")
		}
	}
	zw.Close()
	data := zb.Bytes()
	var served int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "" {
			t.Error("asked for the whole file")
		}
		rec := &countingWriter{ResponseWriter: w}
		http.ServeContent(rec, r, "output.zip", time.Time{}, bytes.NewReader(data))
		served += rec.n
	}))
	defer srv.Close()
	d := &distiller{ctx: context.Background(), ranged: srv.Client()}
	ra := &rangeReader{d: d, url: srv.URL, size: int64(len(data)), blocks: map[int64][]byte{}}
	zr, err := zip.NewReader(ra, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if f.Name != "output/shell_us.geojson" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		_, got, err := readStores(r)
		if err != nil || len(got) != 5 {
			t.Fatal(err, got)
		}
	}
	if served > int64(len(data))/2 {
		t.Fatalf("read %d of %d bytes", served, len(data))
	}
}

type countingWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countingWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}
