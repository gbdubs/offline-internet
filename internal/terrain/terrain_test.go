package terrain

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/gbdubs/offline-internet/internal/download"
)

func TestEncodeRoundTrip(t *testing.T) {
	g := make(Grid, size*size)
	for i := range g {
		x, y := i%size, i/size
		g[i] = int16(1500 + 300*math.Sin(float64(x)/17) + 200*math.Cos(float64(y)/11) - float64(i%7))
	}
	g[0], g[size*size-1] = -400, 8848
	back, err := decode(encode(g))
	if err != nil {
		t.Fatal(err)
	}
	for i := range g {
		if back[i] != g[i] {
			t.Fatalf("pixel %d: %d, want %d", i, back[i], g[i])
		}
	}
}

// A cone 900 m high on ground at 1,600 m, centered near Boulder.
const peakLat, peakLon = 40.0, -105.4

func cone(lat, lon float64) float64 {
	km := meters([2]float64{lat, lon}, [2]float64{peakLat, peakLon}) / 1000
	return 1600 + math.Max(0, 900-90*km)
}

func TestBuildContoursAndProfile(t *testing.T) {
	var tiles, served atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var z, x, y int
		if _, err := fmt.Sscanf(r.URL.Path, "/%d/%d/%d.png", &z, &x, &y); err != nil {
			http.NotFound(w, r)
			return
		}
		tiles.Add(1)
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		for py := 0; py < size; py++ {
			for px := 0; px < size; px++ {
				lon, lat := lonLat(float64(x*size+px)+0.5, float64(y*size+py)+0.5, z)
				v := cone(lat, lon) + 32768
				img.Set(px, py, color.NRGBA{uint8(int(v) >> 8), uint8(int(v)), uint8((v - math.Floor(v)) * 256), 255})
			}
		}
		var b bytes.Buffer
		png.Encode(&b, img)
		served.Add(int64(b.Len()))
		w.Write(b.Bytes())
	}))
	defer srv.Close()
	old := TileURL
	TileURL = srv.URL + "/%d/%d/%d.png"
	defer func() { TileURL = old }()

	p := filepath.Join(t.TempDir(), "x"+Ext)
	region := []Region{{"Test", -105.6, 39.85, -105.2, 40.15, 10}}
	var last [2]int
	before := download.ReadTotals()
	if err := Build(context.Background(), p, region, func(d, n int) { last = [2]int{d, n} }); err != nil {
		t.Fatal(err)
	}
	// The Download Manager's speeds come from these counters.
	after := download.ReadTotals()
	if got := after.NetBytes - before.NetBytes; got < served.Load() {
		t.Fatalf("counted %d bytes received, served %d", got, served.Load())
	}
	if after.WrittenBytes <= before.WrittenBytes {
		t.Fatal("bytes written were not counted")
	}
	if last[0] != last[1] || last[1] != Count(region) || tiles.Load() != int64(Count(region)) {
		t.Fatalf("progress %v, %d tiles fetched", last, tiles.Load())
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.MaxZoom != 10 || !d.Has(minZoom, 6, 12) {
		t.Fatalf("zooms: max %d, coarse tile present %v", d.MaxZoom, d.Has(minZoom, 6, 12))
	}
	if h, ok := d.At(peakLat, peakLon); !ok || math.Abs(h-2500) > 15 {
		t.Fatalf("peak: %v %v", h, ok)
	}
	if h, ok := d.At(40.12, -105.25); !ok || math.Abs(h-1600) > 2 {
		t.Fatalf("plain: %v %v", h, ok)
	}
	if _, ok := d.At(10, 10); ok {
		t.Fatal("no data far away")
	}
	// Contours: 40 ft apart close in, rings around the peak, every fifth an index.
	cs := d.Contours([4]float64{-105.55, 39.9, -105.25, 40.1}, 13, false)
	if len(cs) < 40 {
		t.Fatalf("%d contour levels", len(cs))
	}
	for _, c := range cs {
		if c.Level%40 != 0 || c.Index != (c.Level%200 == 0) || math.Abs(float64(c.Level)*0.3048-c.Meter) > 0.1 {
			t.Fatalf("level %+v", c.Level)
		}
		for _, l := range c.Lines {
			if math.Abs(cone(l[0][1], l[0][0])-c.Meter) > 12 {
				t.Fatalf("a %d ft line is at %.0f m", c.Level, cone(l[0][1], l[0][0]))
			}
		}
	}
	if m := d.Contours([4]float64{-105.55, 39.9, -105.25, 40.1}, 13, true); len(m) < 80 || m[0].Level%10 != 0 || m[0].Meter != float64(m[0].Level) {
		t.Fatalf("metric contours: %d levels", len(m))
	}
	mid := cs[len(cs)/2]
	if l := mid.Lines[0]; len(mid.Lines) != 1 || meters([2]float64{l[0][1], l[0][0]}, [2]float64{l[len(l)-1][1], l[len(l)-1][0]}) > 200 {
		t.Fatalf("a closed ring around the peak: %d lines", len(mid.Lines))
	}
	// A profile over the top climbs and descends the whole cone.
	pr := d.ProfileOf([][2]float64{{peakLat, -105.55}, {peakLat, -105.25}})
	if !pr.Covered || math.Abs(pr.Gain-900) > 40 || math.Abs(pr.Loss-900) > 40 || math.Abs(pr.High-2500) > 15 || pr.Length < 25000 || len(pr.Points) < 300 {
		t.Fatalf("profile: gain %v loss %v high %v length %v points %d", pr.Gain, pr.Loss, pr.High, pr.Length, len(pr.Points))
	}
	if b := d.TerrariumPNG(10, 211, 387); len(b) < 100 {
		t.Fatalf("shaded relief tile: %d bytes", len(b))
	}
	// Closer than the file goes, a tile is enlarged from a coarser one; the
	// heights agree with the detailed tile's.
	fine, big := d.Tile(10, 211, 387), d.TerrariumPNG(11, 422, 774)
	img, err := png.Decode(bytes.NewReader(big))
	if fine == nil || err != nil {
		t.Fatal("no enlarged tile", err)
	}
	r, g, _, _ := img.At(128, 128).RGBA()
	if got, want := int(r>>8)*256+int(g>>8)-32768, int(fine[64*size+64]); got-want > 3 || want-got > 3 {
		t.Fatalf("enlarged tile: %d m, want %d", got, want)
	}
	if d.TerrariumPNG(10, 0, 0) != nil || len(FlatPNG()) < 50 {
		t.Fatal("nothing where there's no data; a flat tile for that")
	}
	// A stopped download leaves nothing half written.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q := filepath.Join(t.TempDir(), "y"+Ext)
	if err := Build(ctx, q, region, nil); err == nil {
		t.Fatal("cancelled")
	}
	if _, err := os.Stat(q); err == nil {
		t.Fatal("no file after a cancel")
	}
}
