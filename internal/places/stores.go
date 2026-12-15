package places

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Stores come from All the Places (CC0), which gathers the store finders of
// thousands of chains. Each store is kept as its chain's name when the chain
// is large enough to be worth asking for by name ("Home Depot", "Shell"), and
// otherwise as its kind ("Coffee", "Convenience store"). Positions are grouped
// under each name, so a chain's name is stored once however many stores it has.

const allThePlaces = "https://data.alltheplaces.xyz/runs/latest/output.zip"

// storeKinds sorts tagged places into the kinds people look for. Anything not
// listed is left out.
var storeKinds = map[string]string{
	"amenity=fuel": "Gas station", "highway=services": "Gas station", // travel centers
	"shop=supermarket": "Grocery", "shop=wholesale": "Grocery", "shop=greengrocer": "Grocery", "shop=grocery": "Grocery", "shop=food": "Grocery",
	"shop=convenience": "Convenience store",
	"amenity=cafe":     "Coffee", "shop=coffee": "Coffee",
	"amenity=pharmacy": "Pharmacy", "shop=chemist": "Pharmacy",
	"shop=doityourself": "Hardware", "shop=hardware": "Hardware", "shop=trade": "Hardware",
	"shop=electronics": "Electronics", "shop=computer": "Electronics",
	"shop=mobile_phone": "Phone store", "shop=telecommunication": "Phone store",
	"shop=department_store": "General store", "shop=variety_store": "General store", "shop=general": "General store",
	"shop=sports": "Outdoor store", "shop=outdoor": "Outdoor store", "shop=bicycle": "Outdoor store", "shop=hunting": "Outdoor store", "shop=fishing": "Outdoor store",
	"shop=car_parts":  "Auto parts",
	"shop=car_repair": "Car repair", "shop=tyres": "Car repair",
	"shop=country_store": "Farm supply", "shop=agrarian": "Farm supply",
	"amenity=clinic": "Clinic", "amenity=doctors": "Clinic", "healthcare=urgent_care": "Clinic",
	"amenity=hospital":    "Hospital",
	"amenity=bank":        "Bank",
	"amenity=post_office": "Post office",
	"tourism=hotel":       "Lodging", "tourism=motel": "Lodging",
	"amenity=fast_food":        "Fast food",
	"amenity=restaurant":       "Restaurant",
	"amenity=library":          "Library",
	"shop=gas":                 "Propane",
	"shop=water":               "Water store",
	"shop=pet":                 "Pet store",
	"amenity=veterinary":       "Veterinarian",
	"amenity=charging_station": "EV charging",
	"shop=clothes":             "Clothing", "shop=shoes": "Clothing",
	"shop=alcohol":        "Liquor store",
	"amenity=bus_station": "Bus station",
	"shop=laundry":        "Laundry",
}

// keepOwnName lists kinds whose places are known by their own names, such as
// "Saint Joseph Hospital", rather than by a chain's.
var keepOwnName = map[string]bool{"Library": true, "Hospital": true}

// chainSize is how many stores a chain needs to keep its name.
const chainSize = 25

var storeTagKeys = []string{"shop", "amenity", "tourism", "healthcare", "highway"}

type store struct {
	brand, name, kind string
	lat, lon          float64
}

// osmChains are large chains whose own store finders often fail. When
// OpenStreetMap knows of at least twice as many of their stores, its are used.
var osmChains = []struct{ wikidata, name, kind string }{
	{"Q38076", "McDonald's", "Fast food"},
	{"Q177054", "Burger King", "Fast food"},
	{"Q1373493", "Lowe's", "Hardware"},
	{"Q2940968", "Casey's", "Gas station"},
	{"Q15109925", "Tractor Supply Company", "Farm supply"},
}

func (d *distiller) chainsFromOSM(all []store) []store {
	var ids []string
	for _, c := range osmChains {
		ids = append(ids, c.wikidata)
	}
	osm := map[string][]store{}
	for i, box := range usRegions {
		els, err := d.overpass(fmt.Sprintf("chains-%d", i), `nwr["brand:wikidata"~"^(`+strings.Join(ids, "|")+`)$"](`+box+`);`)
		if err != nil {
			log.Printf("places: stores: chains from OpenStreetMap, region %d: %v", i, err)
			continue
		}
		for _, e := range els {
			lat, lon := e.Lat, e.Lon
			if e.Center != nil {
				lat, lon = e.Center.Lat, e.Center.Lon
			}
			for _, c := range osmChains {
				if e.Tags["brand:wikidata"] == c.wikidata && (lat != 0 || lon != 0) {
					osm[c.name] = append(osm[c.name], store{c.name, c.name, c.kind, lat, lon})
				}
			}
		}
	}
	for _, c := range osmChains {
		have := 0
		for _, s := range all {
			if strings.EqualFold(s.brand, c.name) {
				have++
			}
		}
		if len(osm[c.name]) < 2*have {
			continue
		}
		log.Printf("places: stores: %s: %d stores from OpenStreetMap instead of %d", c.name, len(osm[c.name]), have)
		all = slices.DeleteFunc(all, func(s store) bool { return strings.EqualFold(s.brand, c.name) })
		all = append(all, osm[c.name]...)
	}
	return all
}

// spider is what one store finder found.
type spider struct {
	size   uint64  // bytes in the run's archive
	wanted int     // places in the US of a kind worth keeping, with a position or not
	stores []store // the ones with a position
}

func (d *distiller) stores() ([]Point, error) {
	path, err := d.file(allThePlaces, "alltheplaces.zip")
	if err != nil {
		return nil, err
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	found := d.readSpiders(zr.File)
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(path); err == nil {
		d.fillFromEarlierRuns(found, fi.Size())
	}
	var all []store
	for _, sp := range found {
		all = append(all, sp.stores...)
	}
	all = d.chainsFromOSM(all)
	if len(all) == 0 {
		return nil, errors.New("no stores found")
	}
	return nameStores(all), nil
}

// nameStores names each store by its chain when the chain is large enough,
// and otherwise by its kind.
func nameStores(all []store) []Point {
	size := map[[2]string]int{}
	for _, s := range all {
		size[[2]string{s.brand, s.kind}]++
	}
	out := make([]Point, 0, len(all))
	for _, s := range all {
		name := s.kind
		switch {
		case keepOwnName[s.kind] && s.name != "":
			name = s.name
		case s.brand != "" && size[[2]string{s.brand, s.kind}] >= chainSize:
			name = s.brand
		}
		out = append(out, Point{Name: name, Lat: s.lat, Lon: s.lon, Type: s.kind})
	}
	return out
}

// readSpiders reads every store finder in a run's archive, several at once.
func (d *distiller) readSpiders(files []*zip.File) map[string]*spider {
	jobs := make(chan *zip.File)
	type result struct {
		name string
		sp   *spider
	}
	results := make(chan result)
	var wg sync.WaitGroup
	for range max(2, runtime.NumCPU()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				sp := &spider{size: f.UncompressedSize64}
				if r, err := f.Open(); err == nil {
					sp.wanted, sp.stores, err = readStores(r)
					r.Close()
					if err != nil && len(sp.stores) == 0 && strings.HasSuffix(f.Name, "_us.geojson") {
						log.Printf("places: stores: %s: %v", f.Name, err)
					}
				}
				results <- result{spiderName(f.Name), sp}
			}
		}()
	}
	go func() {
		for _, f := range files {
			if strings.HasSuffix(f.Name, ".geojson") && d.ctx.Err() == nil {
				jobs <- f
			}
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()
	out := map[string]*spider{}
	for r := range results {
		out[r.name] = r.sp
	}
	return out
}

func spiderName(file string) string {
	return strings.TrimSuffix(file[strings.LastIndex(file, "/")+1:], ".geojson")
}

// fillFromEarlierRuns covers for store finders that broke this week. A chain
// whose finder came back much smaller than before, or without positions, is
// read from an earlier weekly run instead, fetching only that chain's file.
func (d *distiller) fillFromEarlierRuns(found map[string]*spider, latestSize int64) {
	var runs []struct {
		ID   string `json:"run_id"`
		URL  string `json:"output_url"`
		Size int64  `json:"size_bytes"`
	}
	if err := d.cachedJSON("alltheplaces-runs", &runs, func() error {
		resp, err := d.get("https://data.alltheplaces.xyz/runs/history.json", nil)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		return json.NewDecoder(resp.Body).Decode(&runs)
	}); err != nil {
		log.Printf("places: stores: earlier runs: %v", err)
		return
	}
	// The latest run is the one already read; look at the six before it.
	runs = slices.DeleteFunc(runs, func(r struct {
		ID   string `json:"run_id"`
		URL  string `json:"output_url"`
		Size int64  `json:"size_bytes"`
	}) bool {
		return r.Size == latestSize
	})
	if len(runs) > 6 {
		runs = runs[len(runs)-6:]
	}
	// A chain is worth a second look when its stores came without positions,
	// when its finder came back much smaller, or when a US finder found nothing.
	worse := func(name string, sp *spider, f *zip.File) bool {
		switch {
		case sp.wanted > 0 && len(sp.stores) < sp.wanted/2:
			return true
		case sp.wanted > 0 && f.UncompressedSize64 > sp.size*3/2+20000:
			return true
		}
		return strings.HasSuffix(name, "_us") && sp.size < 2000 && f.UncompressedSize64 > 20000
	}
	replaced := 0
	for i := len(runs) - 1; i >= 0 && d.ctx.Err() == nil; i-- {
		run := runs[i]
		ra := &rangeReader{d: d, url: run.URL, size: run.Size, blocks: map[int64][]byte{}}
		zr, err := zip.NewReader(ra, run.Size)
		if err != nil {
			log.Printf("places: stores: run %s: %v", run.ID, err)
			continue
		}
		var want []*zip.File
		for _, f := range zr.File {
			name := spiderName(f.Name)
			sp := found[name]
			if sp == nil || !strings.HasSuffix(f.Name, ".geojson") {
				continue
			}
			if worse(name, sp, f) {
				want = append(want, f)
			}
		}
		for _, f := range want {
			name := spiderName(f.Name)
			cached := filepath.Join(d.cache, "alltheplaces-"+run.ID, name+".geojson")
			if _, err := os.Stat(cached); err != nil {
				if err := copyEntry(f, cached); err != nil {
					log.Printf("places: stores: %s from run %s: %v", name, run.ID, err)
					continue
				}
			}
			r, err := os.Open(cached)
			if err != nil {
				continue
			}
			wanted, stores, _ := readStores(r)
			r.Close()
			if sp := found[name]; len(stores) > len(sp.stores)*6/5+10 {
				log.Printf("places: stores: %s: %d stores from run %s instead of %d", name, len(stores), run.ID, len(sp.stores))
				found[name] = &spider{size: f.UncompressedSize64, wanted: wanted, stores: stores}
				replaced++
			}
		}
	}
	log.Printf("places: stores: %d store finders taken from earlier runs", replaced)
}

func copyEntry(f *zip.File, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	tmp := path + ".part"
	w, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// rangeReader reads parts of a file on a web server, a megabyte at a time, so
// one entry of a large archive can be read without downloading the rest.
type rangeReader struct {
	d      *distiller
	url    string
	size   int64
	mu     sync.Mutex
	blocks map[int64][]byte
	order  []int64
}

const rangeBlock = 1 << 20

func (r *rangeReader) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		at := off + int64(n)
		if at >= r.size {
			return n, io.EOF
		}
		b, err := r.block(at / rangeBlock)
		if err != nil {
			return n, err
		}
		n += copy(p[n:], b[at%rangeBlock:])
	}
	return n, nil
}

func (r *rangeReader) block(i int64) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b, ok := r.blocks[i]; ok {
		return b, nil
	}
	end := min((i+1)*rangeBlock, r.size) - 1
	req, err := http.NewRequestWithContext(r.d.ctx, "GET", r.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", i*rangeBlock, end))
	var b []byte
	for try := 0; ; try++ {
		resp, err := r.d.ranged.Do(req)
		if err == nil {
			if resp.StatusCode == http.StatusPartialContent {
				b, err = io.ReadAll(io.LimitReader(resp.Body, rangeBlock+1))
				if err == nil && int64(len(b)) != end-i*rangeBlock+1 {
					err = errors.New("short read")
				}
			} else { // a file the server hasn't touched lately can come whole at first
				err = fmt.Errorf("the server sent %s, not part of the file", resp.Status)
			}
			resp.Body.Close()
			if err == nil {
				break
			}
		}
		if try == 3 {
			return nil, err
		}
		time.Sleep(time.Duration(try+1) * 3 * time.Second)
	}
	r.blocks[i] = b
	r.order = append(r.order, i)
	if len(r.order) > 16 { // a few megabytes is plenty: entries are read front to back
		delete(r.blocks, r.order[0])
		r.order = r.order[1:]
	}
	return b, nil
}

// readStores reads one store finder's results, keeping places in the US with
// a position and a kind worth keeping. wanted counts those with or without a
// position.
func readStores(r io.Reader) (wanted int, out []store, err error) {
	dec := json.NewDecoder(r)
	for { // skip to the list of features
		t, err := dec.Token()
		if err == io.EOF {
			return 0, nil, nil
		}
		if err != nil {
			return 0, nil, err
		}
		if t == "features" {
			if _, err := dec.Token(); err != nil {
				return 0, nil, err
			}
			break
		}
	}
	for dec.More() {
		var ft struct {
			Properties map[string]any `json:"properties"`
			Geometry   *struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		}
		if err := dec.Decode(&ft); err != nil {
			return wanted, out, err // a finder cut off partway still has what came before
		}
		p := ft.Properties
		switch str(p, "addr:country") {
		case "US", "PR", "VI", "GU", "AS", "MP":
		default:
			continue
		}
		kind := ""
		for _, k := range storeTagKeys {
			if v := str(p, k); v != "" {
				if kind = storeKinds[k+"="+v]; kind != "" {
					break
				}
			}
		}
		if kind == "" {
			continue
		}
		wanted++
		g := ft.Geometry
		var at []float64
		if g == nil || g.Type != "Point" || json.Unmarshal(g.Coordinates, &at) != nil || len(at) < 2 {
			continue
		}
		lon, lat := at[0], at[1]
		if (lat == 0 && lon == 0) || lat < -15 || lat > 72 || lon > -60 && lon < 140 {
			continue
		}
		brand := storeNumber.ReplaceAllString(strings.TrimSpace(str(p, "brand")), "")
		name := storeNumber.ReplaceAllString(strings.TrimSpace(str(p, "name")), "")
		if brand == "" && name != "" && !keepOwnName[kind] {
			brand = name // some finders only give the name, which is then the chain's
		}
		out = append(out, store{brand, name, kind, lat, lon})
	}
	return wanted, out, nil
}

// storeNumber is a store's number after its chain's name: "CVS Pharmacy #1234".
var storeNumber = regexp.MustCompile(`\s*(#|No\.?\s|Store\s|Unit\s)\s*\d+$`)

// restrooms are public toilets from OpenStreetMap, region by region.
func (d *distiller) restrooms() ([]Point, error) {
	var out []Point
	for i, box := range usRegions {
		els, err := d.overpass(fmt.Sprintf("toilets-%d", i), `nwr["amenity"="toilets"]["access"!~"^(private|no|customers|permit)$"](`+box+`);`)
		if err != nil {
			log.Printf("places: restrooms from OpenStreetMap, region %d: %v", i, err)
			continue
		}
		for _, e := range els {
			lat, lon := e.Lat, e.Lon
			if e.Center != nil {
				lat, lon = e.Center.Lat, e.Center.Lon
			}
			name := e.Tags["name"]
			if name == "" || strings.EqualFold(name, "toilet") || strings.EqualFold(name, "toilets") || strings.EqualFold(name, "restroom") || strings.EqualFold(name, "restrooms") {
				name = "Restroom"
			}
			if lat != 0 || lon != 0 {
				out = append(out, Point{Name: name, Lat: lat, Lon: lon, Type: "Toilet"})
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no restrooms from OpenStreetMap")
	}
	return out, nil
}
