package lands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Sources, both public domain: the USGS Protected Areas Database (PAD-US),
// which gathers federal, state, tribal and local land managers' boundaries
// into one map, and the National Wilderness Preservation System's boundaries
// from Wilderness Connect, which PAD-US's land-by-manager view leaves out.
const (
	padusFee   = "https://services.arcgis.com/v01gqwM5QqNysAAi/ArcGIS/rest/services/Fee_Managers_PADUS/FeatureServer/0"
	wilderness = "https://services1.arcgis.com/ERdCHt0sNM6dENSD/arcgis/rest/services/Wilderness_Areas_in_the_United_States/FeatureServer/0"
	userAgent  = "Ark-offline-library (data build; +https://github.com/gbdubs/offline-internet)"
)

// Detail kept at each level: how far a simplified outline may stray, in
// degrees, and the smallest piece kept, in square kilometers.
var levelRules = [levels]struct{ tolerance, minKM2 float64 }{
	Overview: {0.006, 6},
	Medium:   {0.0015, 0.4},
	Detail:   {0, 0.05}, // as the source simplifies it, about 50 m
}

// Distill builds the lands file, keeping raw downloads in cacheDir.
func Distill(ctx context.Context, out, cacheDir string) error {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	f := fetcher{ctx: ctx, cache: cacheDir, http: &http.Client{Timeout: 5 * time.Minute}}
	start := time.Now()
	pad, err := f.layer("padus", padusFee,
		"GIS_Acres>=40 AND Mang_Type IN ('FED','STAT','LOC','DIST','JNT','TRIB','TERR') AND Des_Tp NOT IN ('MPA')",
		"Unit_Nm,Loc_Nm,Mang_Name,Loc_Mang,Mang_Type,Des_Tp,Pub_Access,GIS_Acres")
	if err != nil {
		return fmt.Errorf("PAD-US: %w", err)
	}
	wild, err := f.layer("wilderness", wilderness, "1=1", "NAME,Agency,Acreage")
	if err != nil {
		return fmt.Errorf("wilderness areas: %w", err)
	}
	var areas []Area
	for _, ft := range pad {
		if a, ok := fromPADUS(ft); ok {
			areas = append(areas, a)
		}
	}
	for _, ft := range wild {
		if a, ok := fromWilderness(ft); ok {
			areas = append(areas, a)
		}
	}
	if len(areas) == 0 {
		return errors.New("no areas")
	}
	var points int
	for _, a := range areas {
		for _, r := range a.Rings[Detail] {
			points += len(r)
		}
	}
	if err := Write(out, "Public lands", areas); err != nil {
		return err
	}
	fi, _ := os.Stat(out)
	log.Printf("lands: %d areas, %d outline points, %.1f MB in %s", len(areas), points, float64(fi.Size())/1e6, time.Since(start).Round(time.Second))
	return nil
}

type feature struct {
	Attributes map[string]any `json:"attributes"`
	Geometry   *struct {
		Rings [][][2]float64 `json:"rings"`
	} `json:"geometry"`
}

func attr(f feature, k string) string {
	if v, ok := f.Attributes[k]; ok && v != nil {
		return strings.TrimSpace(fmt.Sprint(v))
	}
	return ""
}

func num(f feature, k string) float64 {
	v, _ := strconv.ParseFloat(attr(f, k), 64)
	return v
}

// kinds of land by PAD-US designation, then by manager.
var designations = map[string]string{
	"NF": "National Forest", "NG": "National Grassland", "NP": "National Park", "NM": "National Monument",
	"NRA": "National Recreation Area", "NS": "National Seashore", "NL": "National Lakeshore", "NWR": "National Wildlife Refuge",
	"NCA": "National Conservation Area", "SP": "State Park", "SF": "State Forest", "SW": "State Wildlife Area",
	"SREC": "State Recreation Area", "SCA": "State Conservation Area", "LP": "Local Park", "LREC": "Local Recreation Area",
	"LCA": "Local Conservation Area", "TRIBL": "Tribal land", "MIL": "Military land",
}

var managers = map[string][2]string{ // kind, manager
	"USFS": {"Forest Service land", "U.S. Forest Service"}, "NPS": {"National Park Service land", "National Park Service"},
	"BLM": {"BLM land", "Bureau of Land Management"}, "FWS": {"Fish and Wildlife Service land", "U.S. Fish and Wildlife Service"},
	"DOD": {"Military land", "Department of Defense"}, "USACE": {"Army Corps of Engineers land", "U.S. Army Corps of Engineers"},
	"USBR": {"Bureau of Reclamation land", "Bureau of Reclamation"}, "TRIB": {"Tribal land", "Tribal government"},
	"SPR": {"State Park", ""}, "SFW": {"State Wildlife Area", ""}, "SLB": {"State Trust Land", ""}, "SDNR": {"State land", ""},
	"SDOL": {"State land", ""}, "SDC": {"State land", ""}, "OTHS": {"State land", ""},
	"CITY": {"Local Park", ""}, "CNTY": {"County land", ""}, "REG": {"Regional park", ""}, "RWD": {"Water district land", ""},
}

func fromPADUS(f feature) (Area, bool) {
	a := Area{Name: attr(f, "Unit_Nm"), Acres: num(f, "GIS_Acres")}
	mang, des := attr(f, "Mang_Name"), attr(f, "Des_Tp")
	kind, manager := managers[mang][0], managers[mang][1]
	if d := designations[des]; d != "" && mang != "BLM" { // BLM land is BLM land, whatever its office
		kind = d
	}
	if kind == "" {
		switch attr(f, "Mang_Type") {
		case "FED":
			kind = "Federal land"
		case "STAT":
			kind = "State land"
		case "TRIB":
			kind = "Tribal land"
		default:
			kind = "Public land"
		}
	}
	// Federal agencies by their own names, not a regional office's; state and
	// local managers by the name they give, such as "Colorado State Parks".
	if l := attr(f, "Loc_Mang"); manager == "" && l != "" && !strings.EqualFold(l, mang) {
		manager = l
	}
	if manager == "" {
		manager = mang
	}
	if a.Name == "" {
		a.Name = attr(f, "Loc_Nm")
	}
	if a.Name == "" {
		a.Name = kind
	}
	a.Kind, a.Manager = kind, manager
	switch attr(f, "Pub_Access") {
	case "OA":
		a.Access = AccessOpen
	case "RA":
		a.Access = AccessRestricted
	case "XA":
		a.Access = AccessClosed
	}
	return a, a.shape(f)
}

func fromWilderness(f feature) (Area, bool) {
	agencies := map[string]string{"FS": "U.S. Forest Service", "BLM": "Bureau of Land Management", "NPS": "National Park Service", "FWS": "U.S. Fish and Wildlife Service"}
	var mgr []string
	for _, ag := range strings.FieldsFunc(attr(f, "Agency"), func(r rune) bool { return r == ',' || r == '/' || r == ';' }) {
		ag = strings.TrimSpace(ag)
		if full := agencies[ag]; full != "" {
			ag = full
		}
		mgr = append(mgr, ag)
	}
	a := Area{Name: attr(f, "NAME"), Kind: "Wilderness", Manager: strings.Join(mgr, ", "), Access: AccessOpen, Acres: num(f, "Acreage")}
	if a.Name == "" {
		return a, false
	}
	return a, a.shape(f)
}

// shape fills in the outline at each level, and where its name goes.
func (a *Area) shape(f feature) bool {
	if f.Geometry == nil {
		return false
	}
	var largest Ring
	for lv, rule := range levelRules {
		for _, raw := range f.Geometry.Rings {
			r := Ring(raw)
			if rule.tolerance > 0 {
				r = simplify(r, rule.tolerance)
			}
			if len(r) < 4 || areaKM2(r) < rule.minKM2 {
				continue
			}
			// Maps take a shape's first ring as its outer boundary, and later
			// rings wound the other way as its holes: ArcGIS winds outer
			// boundaries clockwise, so a level never starts with a hole.
			if len(a.Rings[lv]) == 0 && signedArea(r) > 0 {
				continue
			}
			a.Rings[lv] = append(a.Rings[lv], r)
			if lv == Detail && areaKM2(r) > areaKM2(largest) {
				largest = r
			}
		}
	}
	if len(a.Rings[Detail]) == 0 {
		return false
	}
	a.Label = labelPoint(largest)
	return true
}

// signedArea is positive for a ring wound counterclockwise.
func signedArea(r Ring) float64 {
	var s float64
	for i := range r {
		j := (i + 1) % len(r)
		s += r[i][0]*r[j][1] - r[j][0]*r[i][1]
	}
	return s / 2
}

// areaKM2 is a ring's area, roughly, in square kilometers.
func areaKM2(r Ring) float64 {
	if len(r) < 3 {
		return 0
	}
	var s float64
	for i := range r {
		j := (i + 1) % len(r)
		s += r[i][0]*r[j][1] - r[j][0]*r[i][1]
	}
	return math.Abs(s) / 2 * 111.32 * 111.32 * math.Cos(r[0][1]*math.Pi/180)
}

// simplify drops points that stray less than tol degrees from the line
// between their neighbors (Douglas–Peucker), keeping the ring closed.
func simplify(r Ring, tol float64) Ring {
	if len(r) < 5 {
		return r
	}
	k := math.Cos(r[0][1] * math.Pi / 180) // a degree of longitude is shorter
	keep := make([]bool, len(r))
	keep[0], keep[len(r)-1] = true, true
	type span struct{ a, b int }
	stack := []span{{0, len(r) - 1}}
	// A closed ring starts and ends at one point: split it at its farthest point first.
	far, best := 0, -1.0
	for i := range r {
		dx, dy := (r[i][0]-r[0][0])*k, r[i][1]-r[0][1]
		if d := dx*dx + dy*dy; d > best {
			far, best = i, d
		}
	}
	if far > 0 && far < len(r)-1 {
		keep[far] = true
		stack = []span{{0, far}, {far, len(r) - 1}}
	}
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ax, ay, bx, by := r[s.a][0]*k, r[s.a][1], r[s.b][0]*k, r[s.b][1]
		dx, dy := bx-ax, by-ay
		l2 := dx*dx + dy*dy
		idx, maxD := -1, tol
		for i := s.a + 1; i < s.b; i++ {
			px, py := r[i][0]*k, r[i][1]
			var d float64
			if l2 == 0 {
				d = math.Hypot(px-ax, py-ay)
			} else {
				t := max(0, min(1, ((px-ax)*dx+(py-ay)*dy)/l2))
				d = math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
			}
			if d > maxD {
				idx, maxD = i, d
			}
		}
		if idx >= 0 {
			keep[idx] = true
			stack = append(stack, span{s.a, idx}, span{idx, s.b})
		}
	}
	var out Ring
	for i, ok := range keep {
		if ok {
			out = append(out, r[i])
		}
	}
	return out
}

// labelPoint finds a point well inside a ring: the middle of the widest run
// across it along a few horizontal lines.
func labelPoint(r Ring) [2]float64 {
	if len(r) == 0 {
		return [2]float64{}
	}
	south, north := r[0][1], r[0][1]
	for _, p := range r {
		south, north = min(south, p[1]), max(north, p[1])
	}
	best, bestW := r[0], -1.0
	for _, f := range []float64{0.5, 0.35, 0.65, 0.2, 0.8} {
		y := south + (north-south)*f
		var xs []float64
		for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
			if (r[i][1] > y) != (r[j][1] > y) {
				xs = append(xs, (r[j][0]-r[i][0])*(y-r[i][1])/(r[j][1]-r[i][1])+r[i][0])
			}
		}
		for i := 1; i < len(xs); i++ { // sort the few crossings
			for k := i; k > 0 && xs[k] < xs[k-1]; k-- {
				xs[k], xs[k-1] = xs[k-1], xs[k]
			}
		}
		for i := 0; i+1 < len(xs); i += 2 {
			if w := xs[i+1] - xs[i]; w > bestW {
				best, bestW = [2]float64{(xs[i] + xs[i+1]) / 2, y}, w
			}
		}
	}
	return best
}

// --- downloading ---

type fetcher struct {
	ctx   context.Context
	cache string
	http  *http.Client
}

// layer reads every matching feature, a batch of IDs at a time. Each batch is
// kept in the cache for a month, so an interrupted build picks up where it
// stopped.
func (f *fetcher) layer(name, layer, where, fields string) ([]feature, error) {
	var ids struct {
		IDs []int64 `json:"objectIds"`
	}
	if err := f.cached(name+"-ids", &ids, func() (io.ReadCloser, error) {
		return f.get(layer+"/query", url.Values{"where": {where}, "returnIdsOnly": {"true"}, "f": {"json"}})
	}); err != nil {
		return nil, err
	}
	if len(ids.IDs) == 0 {
		return nil, errors.New("no features")
	}
	var all []feature
	const batch = 50 // outlines are large
	for i := 0; i < len(ids.IDs); i += batch {
		chunk := ids.IDs[i:min(i+batch, len(ids.IDs))]
		s := make([]string, len(chunk))
		for k, id := range chunk {
			s[k] = strconv.FormatInt(id, 10)
		}
		var page struct {
			Features []feature `json:"features"`
			Error    *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		err := f.cached(fmt.Sprintf("%s-%06d", name, i/batch), &page, func() (io.ReadCloser, error) {
			return f.get(layer+"/query", url.Values{"objectIds": {strings.Join(s, ",")}, "outFields": {fields}, "returnGeometry": {"true"},
				"outSR": {"4326"}, "maxAllowableOffset": {"0.0005"}, "geometryPrecision": {"5"}, "f": {"json"}})
		})
		if err == nil && page.Error != nil {
			err = errors.New(page.Error.Message)
		}
		if err != nil {
			return nil, err
		}
		all = append(all, page.Features...)
		if i/batch%100 == 0 {
			log.Printf("lands: %s: %d of %d", name, min(i+batch, len(ids.IDs)), len(ids.IDs))
		}
	}
	return all, nil
}

func (f *fetcher) cached(name string, v any, fetch func() (io.ReadCloser, error)) error {
	p := filepath.Join(f.cache, name+".json")
	if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) < 30*24*time.Hour {
		if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, v) == nil {
			return nil
		}
	}
	body, err := fetch()
	if err != nil {
		return err
	}
	defer body.Close()
	b, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return err
	}
	if strings.Contains(string(b[:min(len(b), 200)]), `"error"`) {
		return fmt.Errorf("server error: %.200s", b)
	}
	return os.WriteFile(p, b, 0o644)
}

func (f *fetcher) get(u string, form url.Values) (io.ReadCloser, error) {
	var last error
	for try := 0; try < 4; try++ {
		req, err := http.NewRequestWithContext(f.ctx, "POST", u, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", userAgent)
		resp, err := f.http.Do(req)
		if err == nil && resp.StatusCode == 200 {
			return resp.Body, nil
		}
		if err == nil {
			resp.Body.Close()
			err = fmt.Errorf("%s: %s", u, resp.Status)
		}
		last = err
		select {
		case <-f.ctx.Done():
			return nil, f.ctx.Err()
		case <-time.After(time.Duration(5*(try+1)) * time.Second):
		}
	}
	return nil, last
}
