package routing

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPilot(t *testing.T) {
	dir := os.Getenv("ARK_ROUTING_PILOT")
	if dir == "" {
		t.Skip("set ARK_ROUTING_PILOT to a directory containing the four RD5 files")
	}
	dir, _ = filepath.Abs(dir)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "tiles"), 0755); err != nil {
		t.Fatal(err)
	}
	var active []Tile
	add := func(tile Tile, path string) {
		t.Helper()
		if err := os.Symlink(path, tile.file(root)); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(tile.file(root))
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.New()
		_, err = io.Copy(hash, f)
		f.Close()
		if err != nil || fmt.Sprintf("%x", hash.Sum(nil)) != tile.SHA {
			t.Fatal("pilot hash mismatch", tile.ID, err)
		}
		if err := verify(t.Context(), tile.file(root), tile); err != nil {
			t.Fatal(tile.ID, err)
		}
		active = append(active, tile)
	}
	for _, tile := range directory(snapshot) {
		if tile.SHA != "" {
			add(tile, filepath.Join(dir, tile.ID+".rd5"))
		}
	}
	rd := slices.Clone(active)
	if len(rd) != 4 {
		t.Fatal("expected four pinned RD5 files")
	}
	var packs []Tile
	if err := readJSON(filepath.Join(dir, "packs", "manifest.json"), &packs); err != nil {
		t.Fatal(err)
	}
	for _, tile := range packs {
		add(tile, filepath.Join(dir, "packs", tile.ID+".gz"))
	}
	if len(packs) > 0 {
		t.Run("search", func(t *testing.T) {
			here := Point{39.74, -104.99}
			for _, q := range []string{"1200 Bannock Street", "15th Street & Wynkoop Street", "fuel"} {
				got, err := Places(t.Context(), root, active, q, &here, nil)
				if err != nil || len(got) == 0 {
					t.Fatalf("%s: %v", q, err)
				}
				t.Log(q, got[0])
			}
		})
	}
	t.Run("coverage", func(t *testing.T) {
		o := Options{Stops: []Point{{39.7384658, -104.9902907}, {39.7527, -105.0009}}, Mode: "drive"}
		if _, _, err := Load(t.Context(), root, rd, o); !errors.Is(err, ErrMissing) {
			t.Fatal("RD5 car", err)
		}
		o.Mode = "bike"
		missing := slices.DeleteFunc(slices.Clone(rd), func(t Tile) bool { return t.ID == "W110_N35" })
		if _, _, err := Load(t.Context(), root, missing, o); !errors.Is(err, ErrMissing) {
			t.Fatal("missing tile", err)
		}
		split := slices.Clone(rd)
		for i := range split {
			if split[i].ID == "W110_N35" {
				split[i].Version = "2026-12-13T0103"
			}
		}
		if _, _, err := Load(t.Context(), root, split, o); !errors.Is(err, ErrMissing) {
			t.Fatal("mixed versions", err)
		}
		mixed := append(slices.Clone(rd), slices.DeleteFunc(slices.Clone(packs), func(t Tile) bool { return t.Contains(o.Stops[1]) })...)
		if _, r, err := Load(t.Context(), root, mixed, o); err != nil || r.Provider != "rd5" {
			t.Fatal("mixed coverage", err)
		}
		for _, mode := range []string{"walk", "trail"} {
			o.Mode = mode
			if _, r, err := Load(t.Context(), root, rd, o); err != nil || r.Guidance != "shape" {
				t.Fatal(mode, err)
			}
		}
	})
	for _, trial := range []struct {
		name string
		a, b Point
	}{
		{"Denver", Point{39.7384658, -104.9902907}, Point{39.7527, -105.0009}},
		{"Boulder", Point{40.015, -105.2705}, Point{39.998, -105.262}},
		{"I70", Point{39.7429, -105.5136}, Point{39.706, -105.6975}},
		{"FrontRange", Point{39.7527, -105.0009}, Point{40.015, -105.2705}},
	} {
		for _, mode := range []string{"bike", "drive"} {
			if mode == "drive" && len(packs) == 0 {
				continue
			}
			provider := "rd5"
			if mode == "drive" {
				provider = "roads"
			}
			t.Run(trial.name+mode, func(t *testing.T) {
				for i := 0; i < 2; i++ {
					if f := os.Getenv("ARK_PILOT_FILTER"); f != "" && !strings.Contains(trial.name+mode, f) {
						return
					}
					ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
					g, r, err := Load(ctx, root, active, Options{Stops: []Point{trial.a, trial.b}, Mode: mode, Provider: provider, Alternatives: true})
					cancel()
					if err != nil {
						t.Fatal(err)
					}
					if r.Provider != provider || len(r.Segments) != 1 || len(r.Points) < 2 || dist(r.Points[0], trial.a) > 81 || dist(r.Points[len(r.Points)-1], trial.b) > 81 || (mode == "drive") != (r.Guidance == "turns") {
						t.Fatal("bad route endpoints or provenance")
					}
					if trial.name == "Denver" && i == 0 {
						if len(r.Alternatives) != 1 || slices.Equal(r.Points, r.Alternatives[0].Points) {
							t.Fatal("expected a distinct Denver alternate")
						}
						if mode == "bike" {
							turns := 0
							for _, n := range g.nodes {
								turns += len(n.turns)
							}
							if turns == 0 {
								t.Fatal("no Denver RD5 turn rules decoded")
							}
							t.Logf("%d RD5 bike rules in search area", turns)
						}
					}
					if mode == "drive" && i == 0 {
						for _, p := range r.Parts {
							if p.Meters > 500 {
								t.Log(p)
							}
						}
					}
					t.Logf("%v %d nodes %.0fm %.0fmin %.0fm up, %d alternatives %d decisions", time.Duration(r.Millis)*time.Millisecond, len(g.nodes), r.Meters, r.Minutes, r.Climb, len(r.Alternatives), len(r.Maneuvers))
				}
			})
		}
	}
}
