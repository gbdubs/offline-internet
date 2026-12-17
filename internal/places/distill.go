package places

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/csv"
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
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Sets distilled when Ark is built. Every source is public domain or openly
// licensed; OpenStreetMap data is ODbL and OpenBeta is CC0.
type Set struct {
	ID    string
	Title string
	build func(*distiller) ([]Point, error)

	// Close is how near two points of one name and type must be to count as
	// one, in degrees; 0 means about half a kilometer.
	Close float64
	// PerDegree is the precision positions are stored at; 0 means a meter.
	PerDegree int
}

const userAgent = "Ark-offline-library (data build; +https://github.com/gbdubs/offline-internet)"

type distiller struct {
	ctx   context.Context
	cache string // raw downloads, reused between builds
	http  *http.Client
	// ranged asks for parts of large files. It speaks HTTP/1.1, which some
	// servers need before they honor a range.
	ranged *http.Client
	gnis   []gnisRow
	sites  []Point // Forest Service recreation sites, shared by several sets
	opps   []Point // Forest Service recreation opportunities
	ridb   []Point

	lastOSM time.Time // when OpenStreetMap was last asked, to pace requests
}

// Sets lists what can be distilled, by catalog item ID.
var Sets = []Set{
	{ID: PublicSpringsSet, Title: PublicSpringsTitle, build: publicSprings, Close: 0.0001},
	{ID: "places-peaks", Title: "Mountain peaks, ridges and rock formations", build: func(d *distiller) ([]Point, error) {
		return d.gnisClasses(map[string]string{"Summit": "Peak", "Range": "Range", "Ridge": "Ridge", "Cliff": "Cliff", "Pillar": "Rock pillar", "Arch": "Arch", "Crater": "Crater", "Lava": "Lava field", "Glacier": "Glacier"})
	}},
	{ID: "places-valleys", Title: "Valleys, canyons, passes and basins", build: func(d *distiller) ([]Point, error) {
		return d.gnisClasses(map[string]string{"Valley": "Valley", "Gap": "Pass", "Basin": "Basin", "Flat": "Flat", "Bench": "Bench", "Plain": "Plain", "Arroyo": "Arroyo", "Slope": "Slope"})
	}},
	{ID: "places-springs", Title: "Springs, waterfalls and rapids", build: func(d *distiller) ([]Point, error) {
		return d.gnisClasses(map[string]string{"Spring": "Spring", "Falls": "Waterfall", "Rapids": "Rapids"})
	}},
	{ID: "places-water", Title: "Lakes, reservoirs, streams and swamps", build: func(d *distiller) ([]Point, error) {
		return d.gnisClasses(map[string]string{"Lake": "Lake", "Reservoir": "Reservoir", "Stream": "Stream", "Swamp": "Swamp"})
	}},
	{ID: "places-hot-springs", Title: "Hot springs", build: (*distiller).hotSprings},
	{ID: "places-trails", Title: "Trails on national forests and public lands", build: (*distiller).trails},
	{ID: "places-trailheads", Title: "Trailheads", build: (*distiller).trailheads},
	{ID: "places-camping", Title: "Campgrounds and camping areas", build: (*distiller).camping},
	{ID: "places-huts", Title: "Huts, cabins and fire lookouts", build: (*distiller).huts},
	{ID: "places-climbing", Title: "Climbing areas", build: (*distiller).climbing},
	{ID: "places-mtb", Title: "Mountain bike trails", build: (*distiller).mtb},
	{ID: "places-offroad", Title: "Off-road routes and riding areas", build: (*distiller).offroad},
	// Stores sit close together, so only what is within a few dozen meters is one.
	{ID: "places-stores", Title: "Stores, gas stations and services", build: (*distiller).stores, Close: 0.0005, PerDegree: 20000},
	{ID: "places-restrooms", Title: "Public restrooms", build: (*distiller).restrooms, Close: 0.0003},
	{ID: DrinkingWaterSet, Title: "US drinking water", build: (*distiller).drinkingWater},
	{ID: "places-health", Title: "Hospitals, clinics and pharmacies", build: (*distiller).health, Close: 0.0005, PerDegree: 20000},
	{ID: "places-grocery", Title: "Grocery stores and food markets", build: (*distiller).grocery, Close: 0.0005, PerDegree: 20000},
}

// Distill builds every set into outDir, keeping raw downloads in cacheDir.
// A set that can't be built is reported and skipped; an existing file stays.
func Distill(ctx context.Context, outDir, cacheDir string, only []string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	d := &distiller{ctx: ctx, cache: cacheDir, http: &http.Client{Timeout: 10 * time.Minute},
		ranged: &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}}}
	failed := 0
	for _, s := range Sets {
		if len(only) > 0 && !contains(only, s.ID) {
			continue
		}
		path := filepath.Join(outDir, s.ID+Ext)
		start := time.Now()
		pts, err := s.build(d)
		if err == nil && len(pts) == 0 {
			err = errors.New("no points")
		}
		if err == nil && s.ID == DrinkingWaterSet {
			err = checkPublishedWater(path, len(pts))
		}
		if err != nil {
			log.Printf("places: %s: %v", s.ID, err)
			failed++
			continue
		}
		if s.ID != DrinkingWaterSet { // water is already deduplicated by OSM object and position
			pts = dedupe(pts, cmp.Or(s.Close, 0.005))
		}
		if err := WriteScaled(path, s.Title, pts, cmp.Or(s.PerDegree, 100000)); err != nil {
			return err
		}
		log.Printf("places: %s: %d points in %s", s.ID, len(pts), time.Since(start).Round(time.Second))
	}
	if failed > 0 {
		return fmt.Errorf("%d sets could not be built", failed)
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// dedupe drops repeats: the same name and type within about close degrees.
func dedupe(pts []Point, close float64) []Point {
	type key struct {
		name, typ string
		x, y      int
	}
	seen := map[key]bool{}
	out := pts[:0]
	for _, p := range pts {
		p.Name = clean(p.Name)
		if p.Name == "" || math.IsNaN(p.Lat) || math.IsNaN(p.Lon) || (p.Lat == 0 && p.Lon == 0) || math.Abs(p.Lat) > 90 || math.Abs(p.Lon) > 180 {
			continue
		}
		x, y := int(math.Floor(p.Lon/close)), int(math.Floor(p.Lat/close))
		n := strings.ToLower(p.Name)
		dup := false
		for dx := -1; dx <= 1 && !dup; dx++ {
			for dy := -1; dy <= 1 && !dup; dy++ {
				dup = seen[key{n, p.Type, x + dx, y + dy}]
			}
		}
		if dup {
			continue
		}
		seen[key{n, p.Type, x, y}] = true
		out = append(out, p)
	}
	return out
}

// titleCase tidies names published in capitals, such as "BEAR CREEK TRAIL".
// shortNames are agency abbreviations for famous trails.
var shortNames = map[string]string{"CDNST": "Continental Divide Trail", "CDT": "Continental Divide Trail", "PCNST": "Pacific Crest Trail", "PCT": "Pacific Crest Trail",
	"ANST": "Appalachian Trail", "AT": "Appalachian Trail", "PNNST": "Pacific Northwest Trail", "PNT": "Pacific Northwest Trail", "AZT": "Arizona Trail"}

func titleCase(s string) string {
	s = strings.TrimSpace(s)
	if full, ok := shortNames[strings.ToUpper(s)]; ok {
		return full
	}
	if s != strings.ToUpper(s) {
		return s
	}
	words := strings.Fields(strings.ToLower(s))
	for i, w := range words {
		if i > 0 && (w == "of" || w == "the" || w == "and" || w == "at" || w == "on") {
			continue
		}
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

// --- downloading ---

func (d *distiller) get(u string, form url.Values) (*http.Response, error) {
	var req *http.Request
	var err error
	if form != nil {
		req, err = http.NewRequestWithContext(d.ctx, "POST", u, strings.NewReader(form.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	} else {
		req, err = http.NewRequestWithContext(d.ctx, "GET", u, nil)
	}
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "*/*")
	var resp *http.Response
	for try := 0; try < 4; try++ {
		resp, err = d.http.Do(req.Clone(d.ctx))
		if form != nil {
			req.Body = io.NopCloser(strings.NewReader(form.Encode()))
		}
		if err == nil && resp.StatusCode == 200 {
			return resp, nil
		}
		if err == nil {
			resp.Body.Close()
			err = fmt.Errorf("%s: %s", u, resp.Status)
		}
		time.Sleep(time.Duration(5*(try+1)) * time.Second)
	}
	return nil, err
}

// file downloads once into the cache, refreshing after a month.
func (d *distiller) file(u, name string) (string, error) {
	p := filepath.Join(d.cache, name)
	if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) < 30*24*time.Hour {
		return p, nil
	}
	resp, err := d.get(u, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	tmp := p + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return p, os.Rename(tmp, p)
}

// cachedJSON keeps the result of a slow query between builds.
func (d *distiller) cachedJSON(name string, v any, fetch func() error) error {
	p := filepath.Join(d.cache, name+".json")
	if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) < 30*24*time.Hour {
		if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, v) == nil {
			return nil
		}
	}
	if err := fetch(); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

// --- USGS Geographic Names Information System (public domain) ---

type gnisRow struct {
	Name, Class string
	Lat, Lon    float64
}

func (d *distiller) loadGNIS() error {
	if d.gnis != nil {
		return nil
	}
	p, err := d.file("https://prd-tnm.s3.amazonaws.com/StagedProducts/GeographicNames/DomesticNames/DomesticNames_National_Text.zip", "gnis-domestic-names.zip")
	if err != nil {
		return err
	}
	z, err := zip.OpenReader(p)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".txt") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		r := csv.NewReader(rc)
		r.Comma, r.LazyQuotes, r.FieldsPerRecord, r.ReuseRecord = '|', true, -1, true
		head, err := r.Read()
		if err != nil {
			rc.Close()
			return err
		}
		col := map[string]int{}
		for i, h := range head {
			col[strings.TrimPrefix(h, "\ufeff")] = i
		}
		for {
			row, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil || len(row) <= col["prim_long_dec"] {
				continue
			}
			lat, e1 := strconv.ParseFloat(row[col["prim_lat_dec"]], 64)
			lon, e2 := strconv.ParseFloat(row[col["prim_long_dec"]], 64)
			if e1 != nil || e2 != nil || (lat == 0 && lon == 0) {
				continue
			}
			d.gnis = append(d.gnis, gnisRow{row[col["feature_name"]], row[col["feature_class"]], lat, lon})
		}
		rc.Close()
	}
	if len(d.gnis) == 0 {
		return errors.New("the place names file was empty")
	}
	return nil
}

func (d *distiller) gnisClasses(types map[string]string) ([]Point, error) {
	if err := d.loadGNIS(); err != nil {
		return nil, err
	}
	var out []Point
	for _, r := range d.gnis {
		t, ok := types[r.Class]
		if !ok {
			continue
		}
		if t == "Valley" && strings.Contains(strings.ToLower(r.Name), "canyon") {
			t = "Canyon"
		}
		out = append(out, Point{Name: r.Name, Lat: r.Lat, Lon: r.Lon, Type: t})
	}
	return out, nil
}

// --- ArcGIS map services (Forest Service and BLM; public domain) ---

type arcFeature struct {
	Attributes map[string]any `json:"attributes"`
	Geometry   struct {
		X     *float64       `json:"x"`
		Y     *float64       `json:"y"`
		Paths [][][2]float64 `json:"paths"`
	} `json:"geometry"`
}

// arcgis reads every feature of a layer, a few hundred at a time by ID.
func (d *distiller) arcgis(layer, where, fields string) ([]arcFeature, error) {
	var all []arcFeature
	name := "arcgis-" + regexp.MustCompile(`[^a-zA-Z0-9]+`).ReplaceAllString(strings.TrimPrefix(layer, "https://")+"-"+where+"-"+fields, "_")
	if len(name) > 180 {
		name = name[:180]
	}
	err := d.cachedJSON(name, &all, func() error {
		all = nil
		resp, err := d.get(layer+"/query", url.Values{"where": {where}, "returnIdsOnly": {"true"}, "f": {"json"}})
		if err != nil {
			return err
		}
		var ids struct {
			IDs []int64 `json:"objectIds"`
		}
		err = json.NewDecoder(resp.Body).Decode(&ids)
		resp.Body.Close()
		if err != nil {
			return err
		}
		for i := 0; i < len(ids.IDs); i += 400 {
			batch := ids.IDs[i:min(i+400, len(ids.IDs))]
			s := make([]string, len(batch))
			for k, id := range batch {
				s[k] = strconv.FormatInt(id, 10)
			}
			resp, err := d.get(layer+"/query", url.Values{"objectIds": {strings.Join(s, ",")}, "outFields": {fields}, "returnGeometry": {"true"},
				"outSR": {"4326"}, "maxAllowableOffset": {"0.002"}, "geometryPrecision": {"5"}, "f": {"json"}})
			if err != nil {
				return err
			}
			var page struct {
				Features []arcFeature `json:"features"`
				Error    *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			err = json.NewDecoder(resp.Body).Decode(&page)
			resp.Body.Close()
			if err != nil {
				return err
			}
			if page.Error != nil {
				return errors.New(page.Error.Message)
			}
			all = append(all, page.Features...)
		}
		return nil
	})
	return all, err
}

func str(a map[string]any, k string) string {
	for key, v := range a {
		if strings.EqualFold(key, k) && v != nil {
			return strings.TrimSpace(fmt.Sprint(v))
		}
	}
	return ""
}

// where a feature is: a point, or the middle of its longest line.
func (f *arcFeature) where() (lat, lon float64, ok bool) {
	if f.Geometry.X != nil && f.Geometry.Y != nil {
		return *f.Geometry.Y, *f.Geometry.X, true
	}
	var best [][2]float64
	for _, p := range f.Geometry.Paths {
		if len(p) > len(best) {
			best = p
		}
	}
	if len(best) == 0 {
		return 0, 0, false
	}
	m := best[len(best)/2]
	return m[1], m[0], true
}

const (
	fsTrails = "https://apps.fs.usda.gov/arcx/rest/services/EDW/EDW_TrailNFSPublish_01/MapServer/0"
	fsSites  = "https://apps.fs.usda.gov/arcx/rest/services/EDW/EDW_InfraRecreationSites_01/MapServer/0"
	fsOpps   = "https://apps.fs.usda.gov/arcx/rest/services/EDW/EDW_RecreationOpportunities_01/MapServer/0"
	fsMVUM   = "https://apps.fs.usda.gov/arcx/rest/services/EDW/EDW_MVUM_02/MapServer/2"
	blmGTLF  = "https://gis.blm.gov/arcgis/rest/services/transportation/BLM_Natl_GTLF_Public_Display/MapServer/"
	blmMTB   = "https://gis.blm.gov/arcgis/rest/services/recreation/BLM_Natl_MTB/MapServer/0"
)

func (d *distiller) loadSites() error {
	if d.sites != nil {
		return nil
	}
	fs, err := d.arcgis(fsSites, "1=1", "site_name,public_site_name,site_subtype")
	if err != nil {
		return err
	}
	for i := range fs {
		f := &fs[i]
		name := str(f.Attributes, "public_site_name")
		if name == "" {
			name = str(f.Attributes, "site_name")
		}
		if lat, lon, ok := f.where(); ok && name != "" {
			d.sites = append(d.sites, Point{Name: titleCase(name), Lat: lat, Lon: lon, Type: strings.ToUpper(str(f.Attributes, "site_subtype"))})
		}
	}
	return nil
}

func (d *distiller) loadOpps() error {
	if d.opps != nil {
		return nil
	}
	fs, err := d.arcgis(fsOpps, "1=1", "recareaname,markeractivity,latitude,longitude")
	if err != nil {
		return err
	}
	for i := range fs {
		f := &fs[i]
		lat, e1 := strconv.ParseFloat(str(f.Attributes, "latitude"), 64)
		lon, e2 := strconv.ParseFloat(str(f.Attributes, "longitude"), 64)
		if e1 != nil || e2 != nil {
			var ok bool
			if lat, lon, ok = f.where(); !ok {
				continue
			}
		}
		if n := str(f.Attributes, "recareaname"); n != "" {
			d.opps = append(d.opps, Point{Name: titleCase(n), Lat: lat, Lon: lon, Type: str(f.Attributes, "markeractivity")})
		}
	}
	return nil
}

func (d *distiller) sitesOf(typ string, subtypes ...string) []Point {
	var out []Point
	for _, s := range d.sites {
		if contains(subtypes, s.Type) {
			out = append(out, Point{Name: s.Name, Lat: s.Lat, Lon: s.Lon, Type: typ})
		}
	}
	return out
}

func (d *distiller) oppsOf(typ string, activities ...string) []Point {
	var out []Point
	for _, s := range d.opps {
		if contains(activities, s.Type) {
			out = append(out, Point{Name: s.Name, Lat: s.Lat, Lon: s.Lon, Type: typ})
		}
	}
	return out
}

// --- Recreation.gov (RIDB; public domain) ---

func (d *distiller) loadRIDB() error {
	if d.ridb != nil {
		return nil
	}
	p, err := d.file("https://ridb.recreation.gov/downloads/RIDBFullExport_V1_CSV.zip", "ridb-export.zip")
	if err != nil {
		return err
	}
	z, err := zip.OpenReader(p)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != "Facilities_API_v1.csv" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		r := csv.NewReader(rc)
		r.LazyQuotes, r.FieldsPerRecord = true, -1
		head, err := r.Read()
		if err != nil {
			rc.Close()
			return err
		}
		col := map[string]int{}
		for i, h := range head {
			col[strings.TrimPrefix(h, "\ufeff")] = i
		}
		for {
			row, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil || len(row) <= col["FacilityLatitude"] {
				continue
			}
			lat, e1 := strconv.ParseFloat(row[col["FacilityLatitude"]], 64)
			lon, e2 := strconv.ParseFloat(row[col["FacilityLongitude"]], 64)
			if e1 != nil || e2 != nil || (lat == 0 && lon == 0) {
				continue
			}
			d.ridb = append(d.ridb, Point{Name: titleCase(row[col["FacilityName"]]), Lat: lat, Lon: lon, Type: row[col["FacilityTypeDescription"]]})
		}
		rc.Close()
	}
	return nil
}

// --- OpenStreetMap through Overpass (ODbL) ---

type osmElement struct {
	Type   string                      `json:"type"`
	ID     int64                       `json:"id"`
	Lat    float64                     `json:"lat"`
	Lon    float64                     `json:"lon"`
	Center *struct{ Lat, Lon float64 } `json:"center"`
	Tags   map[string]string           `json:"tags"`
}

func (d *distiller) overpass(name, filter string) ([]osmElement, error) {
	var els []osmElement
	err := d.cachedJSON("osm-"+name, &els, func() error {
		// The public server is shared: pause between requests, wait when asked to,
		// and give each query a few minutes so a slow server can't stall the build.
		q := `[out:json][timeout:240];area["ISO3166-1"="US"][admin_level=2]->.a;(` + filter + `);out center tags;`
		var resp *http.Response
		for try := 0; ; try++ {
			if !d.lastOSM.IsZero() {
				time.Sleep(max(0, 20*time.Second-time.Since(d.lastOSM)))
			}
			ctx, cancel := context.WithTimeout(d.ctx, 5*time.Minute)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, "POST", "https://overpass-api.de/api/interpreter", strings.NewReader(url.Values{"data": {q}}.Encode()))
			if err != nil {
				return err
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("User-Agent", userAgent)
			resp, err = d.http.Do(req)
			d.lastOSM = time.Now()
			if err != nil {
				return err
			}
			if resp.StatusCode == 200 {
				break
			}
			resp.Body.Close()
			if try == 0 && (resp.StatusCode == 429 || resp.StatusCode >= 502) {
				time.Sleep(90 * time.Second)
				continue
			}
			return fmt.Errorf("OpenStreetMap: %s", resp.Status)
		}
		defer resp.Body.Close()
		var r struct {
			Elements []osmElement `json:"elements"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
			return err
		}
		els = r.Elements
		return nil
	})
	return els, err
}

func osmPoints(els []osmElement, typ string) []Point {
	var out []Point
	for _, e := range els {
		lat, lon := e.Lat, e.Lon
		if e.Center != nil {
			lat, lon = e.Center.Lat, e.Center.Lon
		}
		if n := e.Tags["name"]; n != "" && (lat != 0 || lon != 0) {
			out = append(out, Point{Name: n, Lat: lat, Lon: lon, Type: typ})
		}
	}
	return out
}

// usRegions split the US into bounding boxes (south,west,north,east).
var usRegions = []string{"24,-125,37,-104", "37,-125,49.5,-104", "24,-104,37,-87", "37,-104,49.5,-87", "24,-87,37,-66", "37,-87,48,-66", "51,-180,72,-129", "18,-161,23,-154"}

// --- the sets ---

func (d *distiller) hotSprings() ([]Point, error) {
	var out []Point
	if els, err := d.overpass("hot-springs", `nwr["natural"="hot_spring"](area.a);`); err == nil {
		out = append(out, osmPoints(els, "Hot spring")...)
	} else {
		log.Printf("places: hot springs from OpenStreetMap: %v", err)
	}
	if err := d.loadGNIS(); err != nil {
		return out, err
	}
	hot := regexp.MustCompile(`(?i)\b(hot|warm|thermal)\b`)
	for _, r := range d.gnis {
		if r.Class == "Spring" && hot.MatchString(r.Name) {
			out = append(out, Point{Name: r.Name, Lat: r.Lat, Lon: r.Lon, Type: "Hot spring"})
		}
	}
	return out, nil
}

func (d *distiller) trails() ([]Point, error) {
	fs, err := d.arcgis(fsTrails, "trail_name IS NOT NULL", "trail_name")
	if err != nil {
		return nil, err
	}
	var out []Point
	for i := range fs {
		if lat, lon, ok := fs[i].where(); ok {
			out = append(out, Point{Name: titleCase(str(fs[i].Attributes, "trail_name")), Lat: lat, Lon: lon, Type: "Trail"})
		}
	}
	for _, layer := range []string{"4", "5", "7"} {
		bs, err := d.arcgis(blmGTLF+layer, "ROUTE_PRMRY_NM IS NOT NULL", "ROUTE_PRMRY_NM")
		if err != nil {
			log.Printf("places: BLM trails layer %s: %v", layer, err)
			continue
		}
		for i := range bs {
			if lat, lon, ok := bs[i].where(); ok {
				out = append(out, Point{Name: titleCase(str(bs[i].Attributes, "ROUTE_PRMRY_NM")), Lat: lat, Lon: lon, Type: "Trail"})
			}
		}
	}
	return thinLines(out, 3), nil
}

// thinLines keeps a few points along each long trail rather than every segment.
func thinLines(pts []Point, km float64) []Point {
	type key struct {
		name string
		x, y int
	}
	cell := km / 111
	seen := map[key]bool{}
	var out []Point
	for _, p := range pts {
		k := key{strings.ToLower(p.Name), int(math.Floor(p.Lon / cell)), int(math.Floor(p.Lat / cell))}
		if !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	return out
}

func (d *distiller) trailheads() ([]Point, error) {
	var out []Point
	if err := d.loadSites(); err == nil {
		out = append(out, d.sitesOf("Trailhead", "TRAILHEAD")...)
	} else {
		log.Printf("places: Forest Service sites: %v", err)
	}
	if err := d.loadOpps(); err == nil {
		out = append(out, d.oppsOf("Trailhead", "Trailhead")...)
	}
	if err := d.loadRIDB(); err == nil {
		for _, r := range d.ridb {
			if strings.Contains(strings.ToLower(r.Name), "trailhead") {
				out = append(out, Point{Name: r.Name, Lat: r.Lat, Lon: r.Lon, Type: "Trailhead"})
			}
		}
	} else {
		log.Printf("places: Recreation.gov: %v", err)
	}
	if els, err := d.overpass("trailheads", `nwr["highway"="trailhead"](area.a);`); err == nil {
		out = append(out, osmPoints(els, "Trailhead")...)
	}
	if len(out) == 0 {
		return nil, errors.New("no trailheads from any source")
	}
	return out, nil
}

func (d *distiller) camping() ([]Point, error) {
	var out []Point
	if err := d.loadRIDB(); err == nil {
		for _, r := range d.ridb {
			if r.Type == "Campground" {
				out = append(out, Point{Name: r.Name, Lat: r.Lat, Lon: r.Lon, Type: "Campground"})
			}
		}
	}
	if err := d.loadSites(); err == nil {
		out = append(out, d.sitesOf("Campground", "CAMPGROUND", "GROUP CAMPGROUND", "HORSE CAMP")...)
		out = append(out, d.sitesOf("Camping area", "CAMPING AREA")...)
	}
	if err := d.loadOpps(); err == nil {
		out = append(out, d.oppsOf("Dispersed camping", "Dispersed Camping")...)
		out = append(out, d.oppsOf("Campground", "Campground Camping", "Group Camping", "RV Camping", "Horse Camping")...)
	}
	if len(out) == 0 {
		return nil, errors.New("no campgrounds from any source")
	}
	return out, nil
}

func (d *distiller) huts() ([]Point, error) {
	var out []Point
	if els, err := d.overpass("huts", `nwr["tourism"~"^(alpine_hut|wilderness_hut)$"](area.a);`); err == nil {
		out = append(out, osmPoints(els, "Hut")...)
	} else {
		log.Printf("places: huts from OpenStreetMap: %v", err)
	}
	if els, err := d.overpass("lookouts", `nwr["man_made"="tower"]["tower:type"="observation"]["name"~"Lookout",i](area.a);`); err == nil {
		out = append(out, osmPoints(els, "Fire lookout")...)
	}
	if err := d.loadSites(); err == nil {
		for _, s := range d.sitesOf("Cabin", "LOOKOUT/CABIN") {
			if strings.Contains(strings.ToLower(s.Name), "lookout") {
				s.Type = "Fire lookout"
			}
			out = append(out, s)
		}
	}
	if err := d.loadOpps(); err == nil {
		out = append(out, d.oppsOf("Cabin", "Cabin Rentals")...)
	}
	if err := d.loadRIDB(); err == nil {
		for _, r := range d.ridb {
			n := strings.ToLower(r.Name)
			switch {
			case strings.Contains(n, "lookout"):
				out = append(out, Point{Name: r.Name, Lat: r.Lat, Lon: r.Lon, Type: "Fire lookout"})
			case strings.Contains(n, "cabin") || strings.HasSuffix(n, " hut") || strings.Contains(n, " yurt"):
				out = append(out, Point{Name: r.Name, Lat: r.Lat, Lon: r.Lon, Type: "Cabin"})
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no huts from any source")
	}
	return out, nil
}

func (d *distiller) climbing() ([]Point, error) {
	var out []Point
	if err := d.loadSites(); err == nil {
		out = append(out, d.sitesOf("Climbing area", "CLIMBING AREA")...)
	}
	if err := d.loadOpps(); err == nil {
		out = append(out, d.oppsOf("Climbing area", "Rock Climbing", "Mountain Climbing")...)
	}
	for i, box := range usRegions { // smaller requests succeed where one national one times out
		els, err := d.overpass(fmt.Sprintf("climbing-%d", i), `nwr["climbing"~"^(crag|area)$"]["name"](`+box+`);`)
		if err != nil {
			log.Printf("places: climbing from OpenStreetMap, region %d: %v", i, err)
			continue
		}
		out = append(out, osmPoints(els, "Climbing area")...)
	}
	if ob, err := d.openBeta(); err == nil {
		out = append(out, ob...)
	} else {
		log.Printf("places: OpenBeta: %v", err)
	}
	if len(out) == 0 {
		return nil, errors.New("no climbing areas from any source")
	}
	return out, nil
}

// openBeta reads climbing areas a few levels below each state (CC0), one state
// per request so a busy server only costs that state.
// placeholderArea matches catch-all groupings rather than real places.
var placeholderArea = regexp.MustCompile(`(?i)\b(unsorted|misc\.?|miscellaneous|random|other areas?|various)\b`)

var usStateNames = strings.Fields("Alabama Alaska Arizona Arkansas California Colorado Connecticut Delaware Florida Georgia Hawaii Idaho Illinois Indiana Iowa Kansas Kentucky Louisiana Maine Maryland Massachusetts Michigan Minnesota Mississippi Missouri Montana Nebraska Nevada New_Hampshire New_Jersey New_Mexico New_York North_Carolina North_Dakota Ohio Oklahoma Oregon Pennsylvania Rhode_Island South_Carolina South_Dakota Tennessee Texas Utah Vermont Virginia Washington West_Virginia Wisconsin Wyoming")

func (d *distiller) openBeta() ([]Point, error) {
	type node struct {
		Name     string   `json:"area_name"`
		Climbs   int      `json:"totalClimbs"`
		Path     []string `json:"pathTokens"`
		Metadata struct {
			Lat float64 `json:"lat"`
			Lng float64 `json:"lng"`
		} `json:"metadata"`
		Children []node `json:"children"`
	}
	fields := "area_name totalClimbs metadata { lat lng }"
	nest := fields
	for i := 0; i < 3; i++ {
		nest = fields + " children { " + nest + " }"
	}
	var out []Point
	var walk func(n node, depth int)
	walk = func(n node, depth int) {
		if depth >= 2 && n.Climbs >= 5 && (n.Metadata.Lat != 0 || n.Metadata.Lng != 0) && !placeholderArea.MatchString(n.Name) {
			out = append(out, Point{Name: n.Name, Lat: n.Metadata.Lat, Lon: n.Metadata.Lng, Type: "Climbing area"})
		}
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	failed := 0
	for _, st := range usStateNames {
		st = strings.ReplaceAll(st, "_", " ")
		var areas []node
		err := d.cachedJSON("openbeta-"+strings.ReplaceAll(st, " ", "-"), &areas, func() error {
			body, _ := json.Marshal(map[string]string{"query": `{ areas(filter: {area_name: {match: "` + st + `", exactMatch: true}}) { pathTokens ` + nest + ` } }`})
			ctx, cancel := context.WithTimeout(d.ctx, 3*time.Minute)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, "POST", "https://api.openbeta.io/", strings.NewReader(string(body)))
			if err != nil {
				return err
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", userAgent)
			resp, err := d.http.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				return fmt.Errorf("OpenBeta: %s", resp.Status)
			}
			var r struct {
				Data struct {
					Areas []node `json:"areas"`
				} `json:"data"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
				return err
			}
			for _, a := range r.Data.Areas {
				if len(a.Path) == 2 && a.Path[0] == "USA" { // the state itself, not a crag sharing its name
					areas = append(areas, a)
				}
			}
			return nil
		})
		if err != nil {
			failed++
			continue
		}
		for _, a := range areas {
			walk(a, 1)
		}
	}
	if failed == len(usStateNames) {
		return nil, errors.New("OpenBeta couldn't be reached")
	}
	if failed > 0 {
		log.Printf("places: OpenBeta: %d states couldn't be read", failed)
	}
	return out, nil
}

func (d *distiller) mtb() ([]Point, error) {
	var out []Point
	fs, err := d.arcgis(fsTrails, "trail_name IS NOT NULL AND (bicycle_managed IS NOT NULL OR bicycle_accpt IS NOT NULL)", "trail_name")
	if err == nil {
		for i := range fs {
			if lat, lon, ok := fs[i].where(); ok {
				out = append(out, Point{Name: titleCase(str(fs[i].Attributes, "trail_name")), Lat: lat, Lon: lon, Type: "Mountain bike trail"})
			}
		}
	} else {
		log.Printf("places: Forest Service bike trails: %v", err)
	}
	if bs, err := d.arcgis(blmMTB, "1=1", "*"); err == nil {
		for i := range bs {
			name := ""
			for _, k := range []string{"TRAIL_NAME", "Name", "ROUTE_PRMRY_NM", "TrailName", "TRL_NAME"} {
				if name = str(bs[i].Attributes, k); name != "" {
					break
				}
			}
			if lat, lon, ok := bs[i].where(); ok && name != "" {
				out = append(out, Point{Name: titleCase(name), Lat: lat, Lon: lon, Type: "Mountain bike trail"})
			}
		}
	} else {
		log.Printf("places: BLM bike trails: %v", err)
	}
	if err := d.loadOpps(); err == nil {
		out = append(out, d.oppsOf("Mountain bike area", "Mountain Biking")...)
	}
	if els, err := d.overpass("mtb-routes", `relation["route"="mtb"](area.a);`); err == nil {
		out = append(out, osmPoints(els, "Mountain bike trail")...)
	} else {
		log.Printf("places: bike routes from OpenStreetMap: %v", err)
	}
	if len(out) == 0 {
		return nil, errors.New("no bike trails from any source")
	}
	return thinLines(out, 3), nil
}

func (d *distiller) offroad() ([]Point, error) {
	var out []Point
	fs, err := d.arcgis(fsMVUM, "1=1", "name,id,atv,motorcycle,fourwd_gt50inches,otherwheeled_ohv")
	if err == nil {
		for i := range fs {
			a := fs[i].Attributes
			name := str(a, "name")
			if name == "" {
				if id := str(a, "id"); id != "" {
					name = "Forest trail " + id
				}
			}
			if lat, lon, ok := fs[i].where(); ok && name != "" {
				out = append(out, Point{Name: titleCase(name), Lat: lat, Lon: lon, Type: "Off-road route"})
			}
		}
	} else {
		log.Printf("places: Forest Service motor vehicle trails: %v", err)
	}
	for _, layer := range []string{"2", "3"} {
		bs, err := d.arcgis(blmGTLF+layer, "ROUTE_PRMRY_NM IS NOT NULL", "ROUTE_PRMRY_NM")
		if err != nil {
			log.Printf("places: BLM motorized trails layer %s: %v", layer, err)
			continue
		}
		for i := range bs {
			if lat, lon, ok := bs[i].where(); ok {
				out = append(out, Point{Name: titleCase(str(bs[i].Attributes, "ROUTE_PRMRY_NM")), Lat: lat, Lon: lon, Type: "Off-road route"})
			}
		}
	}
	if err := d.loadSites(); err == nil {
		out = append(out, d.sitesOf("Off-road area", "OHV STAGING AREA")...)
	}
	if err := d.loadOpps(); err == nil {
		out = append(out, d.oppsOf("Off-road area", "OHV Trail Riding", "OHV Open Area Riding", "OHV Camping")...)
	}
	if len(out) == 0 {
		return nil, errors.New("no off-road routes from any source")
	}
	return thinLines(out, 3), nil
}
