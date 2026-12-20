package routing

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/library"
)

type Tile struct {
	ID      string     `json:"id"`
	Layer   string     `json:"layer"`
	Version string     `json:"version"`
	Bounds  [4]float64 `json:"bounds"`
	Size    int64      `json:"size"`
	SHA     string     `json:"sha256,omitempty"`
	Zone    string     `json:"timezone,omitempty"`
}

func (t Tile) Contains(p Point) bool {
	return p[0] >= t.Bounds[0] && p[0] < t.Bounds[2] && p[1] >= t.Bounds[1] && p[1] < t.Bounds[3]
}
func (t Tile) center() Point {
	return Point{(t.Bounds[0] + t.Bounds[2]) / 2, (t.Bounds[1] + t.Bounds[3]) / 2}
}
func (t Tile) file(dir string) string {
	return filepath.Join(dir, "tiles", t.ID+"."+t.Version+"."+t.SHA)
}

const source = "https://brouter.de/brouter/segments4/"

//go:embed segments.txt
var snapshot string
var nameRE = regexp.MustCompile(`^([EW])(\d{1,3})_([NS])(\d{1,2})$`)
var localRE = regexp.MustCompile(`^(roads|places)_-?\d+_-?\d+$`)
var hashRE = regexp.MustCompile(`^[a-f0-9]{64}$`)
var listing = regexp.MustCompile(`href="(\w+)\.rd5".*?</a>\s+(\S+) (\S+)\s+(\d+)`)

func directory(data string) []Tile {
	var out []Tile
	for line := range strings.Lines(data) {
		f := strings.Fields(line)
		if len(f) != 5 {
			continue
		}
		m := nameRE.FindStringSubmatch(f[0])
		if m == nil {
			continue
		}
		x, _ := strconv.ParseFloat(m[2], 64)
		y, _ := strconv.ParseFloat(m[4], 64)
		if m[1] == "W" {
			x = -x
		}
		if m[3] == "S" {
			y = -y
		}
		date, err := time.Parse("02-Jan-2006 15:04", f[1]+" "+f[2])
		size, _ := strconv.ParseInt(f[3], 10, 64)
		if err != nil || size <= 0 || size > 2e9 {
			continue
		}
		t := Tile{ID: f[0], Layer: "rd5", Version: date.Format("2006-01-02T1504"), Size: size, Bounds: [4]float64{y, x, y + 5, x + 5}}
		if hashRE.MatchString(f[4]) {
			t.SHA = f[4]
		}
		out = append(out, t)
	}
	return out
}
func Refresh(ctx context.Context, dir string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", source, nil)
	if err != nil {
		return err
	}
	resp, err := download.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	var lines strings.Builder
	for _, m := range listing.FindAllStringSubmatch(string(b), -1) {
		lines.WriteString(strings.Join(m[1:], " ") + " -\n")
	}
	if resp.StatusCode != 200 || len(directory(lines.String())) < 900 {
		return errors.New("incomplete BRouter directory")
	}
	return library.WriteFileAtomic(filepath.Join(dir, "segments.txt"), []byte(lines.String()))
}
func readJSON(path string, out any) error {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
func valid(t Tile) bool {
	if t.Size <= 0 || t.Size > 2e9 {
		return false
	}
	if t.Layer == "rd5" {
		_, err := time.Parse("2006-01-02T1504", t.Version)
		return nameRE.MatchString(t.ID) && err == nil && (t.SHA == "" || hashRE.MatchString(t.SHA))
	}
	_, err := time.Parse("2006-01-02", t.Version)
	return err == nil && t.Zone != "" && t.Zone != "Local" &&
		localRE.MatchString(t.ID) && strings.HasPrefix(t.ID, t.Layer+"_") &&
		(t.Layer == "roads" || t.Layer == "places") && hashRE.MatchString(t.SHA) &&
		t.Bounds[0] >= -90 && t.Bounds[1] >= -180 && t.Bounds[2] <= 90 && t.Bounds[3] <= 180 &&
		t.Bounds[0] < t.Bounds[2] && t.Bounds[1] < t.Bounds[3]
}
func Available(dir string) ([]Tile, error) {
	data := snapshot
	if b, err := os.ReadFile(filepath.Join(dir, "segments.txt")); err == nil {
		data = string(b)
	}
	tiles := directory(data)
	pinned := map[string]Tile{}
	for _, t := range directory(snapshot) {
		if t.SHA != "" {
			pinned[t.ID] = t
		}
	}
	for i, t := range tiles {
		if p := pinned[t.ID]; p.Version == t.Version && p.Size == t.Size {
			tiles[i] = p
		}
	}
	var local []Tile
	if err := readJSON(filepath.Join(dir, "inbox", "manifest.json"), &local); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, t := range local {
		if !valid(t) || t.Layer == "rd5" || seen[t.ID] {
			return nil, errors.New("invalid routing inbox manifest")
		}
		seen[t.ID] = true
	}
	return append(tiles, local...), nil
}
func Installed(dir string) ([]Tile, error) {
	var active []Tile
	if err := readJSON(filepath.Join(dir, "active.json"), &active); err != nil {
		return nil, err
	}
	for _, t := range active {
		if !valid(t) {
			return nil, errors.New("invalid installed routing index")
		}
	}
	return active, nil
}
func writeActive(dir string, active []Tile) error {
	b, err := json.Marshal(active)
	if err != nil {
		return err
	}
	return library.WriteFileAtomic(filepath.Join(dir, "active.json"), b)
}

type Plan struct {
	Retained int64  `json:"retained"`
	Current  int64  `json:"current"`
	Download int64  `json:"download"`
	After    int64  `json:"after"`
	Peak     int64  `json:"peak"`
	Pending  []Tile `json:"pending"`
}

func Quote(dir string, active, tiles []Tile, ids []string) (Plan, error) {
	p := Plan{}
	retained, err := Retained(dir, active, false)
	if err != nil {
		return p, err
	}
	p.Retained = retained
	old, available := map[string]Tile{}, map[string]Tile{}
	for _, t := range active {
		old[t.ID] = t
		p.Current += t.Size
	}
	for _, t := range tiles {
		available[t.ID] = t
	}
	p.After = p.Current
	for _, id := range ids {
		t, ok := available[id]
		if !ok {
			return p, errors.New("unknown routing tile")
		}
		if t == old[id] {
			continue
		}
		if t.file(dir) == old[id].file(dir) {
			return p, errors.New("routing metadata changed without a new version")
		}
		p.After += t.Size - old[id].Size
		old[id] = t
		p.Download += t.Size
		p.Pending = append(p.Pending, t)
	}
	p.Peak = p.Current + p.Download + p.Retained
	return p, nil
}
func (p Plan) Fits(free, budget int64) bool { return p.Download+1<<20 <= free && p.After <= budget }

// Publish one atomic index after all selected files verify. Previous blobs
// stay readable by in-flight requests until explicitly removed.
func (p Plan) Install(ctx context.Context, dir string, active []Tile) error {
	active = slices.Clone(active)
	if err := os.MkdirAll(filepath.Join(dir, "tiles"), 0755); err != nil {
		return err
	}
	for _, t := range p.Pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		dest := t.file(dir)
		if t.Layer == "rd5" {
			if _, err := download.Fetch(ctx, download.Request{URLs: []string{source + t.ID + ".rd5"}, Dest: dest, Size: t.Size, Version: t.Version, SHA256: t.SHA}); err != nil {
				return err
			}
		} else {
			if err := copyLocal(ctx, filepath.Join(dir, "inbox", t.ID+".gz"), dest, t); err != nil {
				return err
			}
		}
		if err := verify(ctx, dest, t); err != nil {
			if ctx.Err() == nil {
				os.Remove(dest)
			}
			return fmt.Errorf("%s: %w", t.ID, err)
		}
		active = slices.DeleteFunc(active, func(a Tile) bool { return a.ID == t.ID })
		active = append(active, t)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeActive(dir, active)
}
func copyLocal(ctx context.Context, src, dest string, t Tile) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	out, err := os.Create(dest + ".part")
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(f, t.Size+1))
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n != t.Size || fmt.Sprintf("%x", h.Sum(nil)) != t.SHA {
		return errors.New("routing pack checksum mismatch")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(dest+".part", dest)
}
func verify(ctx context.Context, path string, t Tile) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() != t.Size {
		return errors.New("source changed, refresh the directory and review sizes")
	}
	if t.Layer == "rd5" {
		return rd5(ctx, path, t, nil)
	}
	if _, err := time.LoadLocation(t.Zone); err != nil {
		return err
	}
	invalid := errors.New("invalid " + t.Layer + " record")
	count := 0
	err = records(ctx, path, func(r record) error {
		count++
		if r.Node[0] != 0 {
			if len(r.Path) > 0 || !t.Contains(r.Node.point()) {
				return invalid
			}
			if t.Layer == "places" && (r.Name == "" || r.Kind == "") || t.Layer == "roads" && (r.Node[0] < 0 || len(r.Tags) == 0) {
				return invalid
			}
			return nil
		}
		if t.Layer != "roads" || r.Way <= 0 || r.Tags["highway"] == "" {
			return invalid
		}
		for i, p := range r.Path {
			// A way may start in a neighboring tile.
			if p[0] <= 0 || p[1] < -900000000 || p[1] > 900000000 || p[2] < -1800000000 || p[2] > 1800000000 || i > 0 && !t.Contains(p.point()) {
				return invalid
			}
		}
		return nil
	})
	if err == nil && count == 0 {
		return errors.New("empty routing tile")
	}
	return err
}
func Remove(dir string, active []Tile, ids []string) error {
	var keep, drop []Tile
	for _, t := range active {
		if slices.Contains(ids, t.ID) {
			drop = append(drop, t)
		} else {
			keep = append(keep, t)
		}
	}
	if err := writeActive(dir, keep); err != nil {
		return err
	}
	for _, t := range drop {
		if err := os.Remove(t.file(dir)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// Retained counts superseded versions and interrupted downloads separately
// from active coverage. Only delete files created by this store, on request.
var blobName = regexp.MustCompile(`^([EW]\d+_[NS]\d+|(?:roads|places)_-?\d+_-?\d+)\.\d{4}-\d{2}-\d{2}(T\d{4})?\.([a-f0-9]{64})?(\.part(\.json)?)?$`)

func Retained(dir string, active []Tile, clear bool) (int64, error) {
	keep := map[string]bool{}
	for _, t := range active {
		keep[t.file(dir)] = true
	}
	base := filepath.Join(dir, "tiles")
	list, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var size int64
	for _, f := range list {
		path := filepath.Join(base, f.Name())
		if keep[path] || !blobName.MatchString(f.Name()) || !f.Type().IsRegular() {
			continue
		}
		st, err := f.Info()
		if err != nil {
			return 0, err
		}
		size += st.Size()
		if clear {
			if err := os.Remove(path); err != nil {
				return 0, err
			}
		}
	}
	return size, nil
}
