package findex

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gbdubs/offline-internet/internal/places"
	"github.com/gbdubs/offline-internet/internal/zim"
	"github.com/klauspost/compress/zstd"
)

// Street names exist only inside a map archive's vector tiles, so a one-time
// pass reads every detailed tile and keeps each distinct name once, with the
// places it occurs near. A name with thousands of occurrences ("Main Street")
// is therefore one searchable entry, which keeps the index small.

const (
	streetMagic    = "ARKSTR03"
	streetZoom     = "tiles/14/"
	maxStreetTiles = 30_000_000 // tiles held in memory at once; bigger maps are split
	streetBlock    = 256 << 10
	streetBudget   = 1_200_000 // "road" and "street" are on very long lists
	unitsPerTile   = 16        // positions are stored at zoom 18
	worldUnits     = 1 << 18
	maxOccurrences = 1 << 20
	cellsPerPlace  = 4 // positions kept along a street within one nearby place
)

var streetRoadRank = map[string]uint8{"motorway": 150, "trunk": 140, "primary": 130, "secondary": 115, "tertiary": 100,
	"minor": 80, "busway": 70, "service": 50, "track": 45, "path": 40, "ferry": 40}

var placeWeights = map[string]float32{"city": 8, "town": 4, "village": 2, "borough": 2, "suburb": 1.5, "quarter": 1.2,
	"neighbourhood": 1.2, "hamlet": 1, "isolated_dwelling": 0.5}

// streetWordGroups lists forms people use interchangeably in addresses.
var streetWords = func() map[string][]string {
	m := map[string][]string{}
	for _, g := range []string{"street st str", "avenue ave av", "road rd", "drive dr", "lane ln", "court ct", "place pl",
		"boulevard blvd", "highway hwy", "parkway pkwy", "terrace ter", "circle cir", "trail trl", "square sq", "route rte",
		"expressway expy", "freeway fwy", "turnpike tpke", "north n", "south s", "east e", "west w", "northeast ne",
		"northwest nw", "southeast se", "southwest sw", "saint st", "mount mt", "fort ft"} {
		f := strings.Fields(g)
		for _, a := range f {
			for _, b := range f {
				if a != b && !slices.Contains(m[Stem(a)], Stem(b)) {
					m[Stem(a)] = append(m[Stem(a)], Stem(b))
				}
			}
		}
	}
	return m
}()

// --- reading vector tiles ---

func pbFields(b []byte, fn func(field int, v uint64, d []byte)) {
	for i := 0; i < len(b); {
		k, n := binary.Uvarint(b[i:])
		if n <= 0 {
			return
		}
		i += n
		field := int(k >> 3)
		switch k & 7 {
		case 0:
			v, n := binary.Uvarint(b[i:])
			if n <= 0 {
				return
			}
			i += n
			fn(field, v, nil)
		case 1:
			i += 8
		case 2:
			l, n := binary.Uvarint(b[i:])
			if n <= 0 || l > uint64(len(b)-i-n) {
				return
			}
			i += n
			fn(field, 0, b[i:i+int(l)])
			i += int(l)
		case 5:
			i += 4
		default:
			return
		}
	}
}

type tileName struct {
	name, ref, class string
	x, y             uint32
	place            bool
	rank             int
	feature          uint8 // an index into featureTypes, or 0
}

// featureType is a kind of named thing, other than roads and towns, worth finding.
type featureType struct {
	label string
	words string // extra words that find it
	rank  int
	zoom  int
}

// featureTypes is stored by position in the index: only add to the end.
var featureTypes = []featureType{{},
	{"Peak", "peak mountain summit", 125, 13}, {"Volcano", "volcano peak mountain", 125, 12}, {"Pass", "pass saddle gap", 105, 13},
	{"Park", "park", 130, 10}, {"Lake", "lake water", 110, 12}, {"Campsite", "campsite campground camping camp", 100, 14},
	{"Shelter", "shelter hut", 100, 14}, {"Water", "water", 85, 14}, {"Viewpoint", "viewpoint overlook vista", 90, 14},
	{"Trailhead", "trailhead", 115, 14}, {"Waterfall", "waterfall falls", 105, 14}, {"Hospital", "hospital emergency medical", 120, 14},
	{"Fire station", "fire station", 90, 14}, {"Police", "police station", 85, 14}, {"Pharmacy", "pharmacy drugstore", 80, 14},
	{"Hot spring", "hot spring", 95, 14}, {"Toilet", "toilet restroom bathroom", 40, 14}, {"Parking", "parking", 40, 14},
	// Types from places sets.
	{"Range", "range mountains", 110, 10}, {"Ridge", "ridge", 95, 13}, {"Cliff", "cliff bluff", 80, 14}, {"Rock pillar", "rock pillar spire tower", 75, 14},
	{"Arch", "arch natural", 90, 14}, {"Crater", "crater", 90, 13}, {"Lava field", "lava field flow", 85, 12}, {"Glacier", "glacier ice", 100, 12},
	{"Valley", "valley", 90, 12}, {"Canyon", "canyon gorge", 100, 12}, {"Basin", "basin", 85, 12}, {"Flat", "flat meadow", 70, 13},
	{"Bench", "bench", 60, 13}, {"Plain", "plain", 70, 11}, {"Arroyo", "arroyo wash", 60, 13}, {"Slope", "slope", 55, 13},
	{"Spring", "spring water", 90, 14}, {"Rapids", "rapids", 80, 14}, {"Reservoir", "reservoir lake water", 95, 12}, {"Stream", "stream creek river water", 70, 13},
	{"Swamp", "swamp marsh wetland", 60, 13}, {"Trail", "trail hiking path", 85, 14}, {"Campground", "campground campsite camping camp", 105, 14},
	{"Camping area", "camping area campsite camp", 95, 14}, {"Dispersed camping", "dispersed camping campsite camp", 90, 13}, {"Hut", "hut shelter cabin backcountry", 110, 14},
	{"Cabin", "cabin rental shelter", 95, 14}, {"Fire lookout", "fire lookout tower", 100, 14}, {"Climbing area", "climbing crag bouldering rock", 100, 14},
	{"Mountain bike trail", "mountain bike mtb biking trail", 90, 14}, {"Mountain bike area", "mountain bike mtb biking", 90, 13},
	{"Off-road route", "offroad off-road ohv atv jeep 4x4 motorcycle trail", 85, 14}, {"Off-road area", "offroad off-road ohv atv riding area", 95, 13},
	{"Landmark", "", 80, 14},
	// Stores and services. They are shown only close in, and the chain's name is
	// what's searched for, so their words are short.
	{"Gas station", "gas station fuel", 70, 15}, {"Grocery", "grocery supermarket", 85, 15}, {"Convenience store", "convenience store", 45, 16},
	{"Coffee", "coffee cafe", 45, 16}, {"Hardware", "hardware store", 55, 15}, {"Electronics", "electronics store", 50, 15},
	{"Phone store", "phone store", 35, 16}, {"General store", "store", 55, 15}, {"Outdoor store", "outdoor sporting goods store", 55, 15},
	{"Auto parts", "auto parts", 45, 16}, {"Car repair", "car repair", 40, 16}, {"Farm supply", "farm supply store", 50, 15},
	{"Clinic", "clinic", 60, 15}, {"Bank", "bank", 35, 16}, {"Post office", "post office", 45, 15}, {"Lodging", "hotel", 45, 15},
	{"Fast food", "", 30, 16}, {"Restaurant", "restaurant", 30, 16}, {"Library", "library", 55, 15}, {"Propane", "propane", 45, 15},
	{"Water store", "water", 45, 15}, {"Pet store", "pet store", 35, 16}, {"Veterinarian", "veterinarian vet", 40, 16},
	{"EV charging", "charging station", 40, 15}, {"Clothing", "clothing store", 30, 16}, {"Liquor store", "liquor store", 30, 16},
	{"Bus station", "bus station", 50, 14}, {"Laundry", "laundry", 35, 16},
	// Public lands, from a lands file: found by name, drawn by the lands layer.
	{"National Forest", "national forest", 150, 8}, {"National Grassland", "national grassland", 120, 9}, {"National Park", "national park", 170, 8},
	{"National Monument", "national monument", 140, 9}, {"National Recreation Area", "national recreation area", 130, 9},
	{"National Seashore", "national seashore", 130, 9}, {"National Lakeshore", "national lakeshore", 130, 9},
	{"National Wildlife Refuge", "national wildlife refuge", 120, 9}, {"National Conservation Area", "national conservation area", 120, 9},
	{"Wilderness", "wilderness area", 140, 9}, {"BLM land", "blm public land", 90, 9}, {"State Park", "state park", 120, 11},
	{"State Forest", "state forest", 110, 10}, {"State Wildlife Area", "state wildlife area", 95, 11},
	{"State Recreation Area", "state recreation area", 100, 11}, {"State Trust Land", "state trust land", 60, 11},
	{"Tribal land", "tribal reservation", 110, 9}, {"Military land", "military", 70, 9}, {"Local Park", "park", 80, 13},
	{"Public land", "public land", 60, 11},
	// Health and food, from their own places sets.
	{"Emergency room", "emergency room er hospital", 130, 13}, {"Urgent care", "urgent care clinic walk-in", 85, 15},
	{"Community health center", "community health center clinic", 80, 15}, {"Farmers market", "farmers market farm", 55, 15},
	{"Specialty food", "butcher bakery seafood produce", 35, 16}, {"Food store", "food store groceries", 35, 16},
	{"Butcher", "butcher meat", 45, 16}, {"Bakery", "bakery bread", 40, 16}, {"Seafood market", "seafood fish market", 40, 16},
	{"Produce market", "produce fruit vegetables market", 45, 16},
	{"Water point", "water", 85, 14}, {mappedDrinkingWater, "water", 85, 14},
	{places.DrinkingWater, "drinking water fountain", 90, 14}, {places.BottleFiller, "drinking water fountain refill bottle", 95, 14},
	{places.PublicSpring, "public spring water", 110, 14}, {places.HistoricSpring, "historic spring", 110, 14},
}

const mappedDrinkingWater = "Mapped drinking water"

// isStore tells stores and services from the outdoors: there can be two of one
// chain on a street, where two peaks of one name are surely the same peak.
func isStore(f uint8) bool {
	return int(f) >= storeTypes && f <= lastStoreType || f == featureByLabel("Pharmacy") || f == featureByLabel("Hospital")
}

var storeTypes, lastStoreType = int(featureByLabel("Gas station")), featureByLabel("Produce market")

func featureByLabel(label string) uint8 {
	for i := range featureTypes {
		if featureTypes[i].label == label {
			return uint8(i)
		}
	}
	return 0
}

// featureOf decides whether a labeled map object is one of those things.
func featureOf(layer, class, sub, name string) uint8 {
	if name == "" {
		return 0
	}
	find := featureByLabel
	switch layer {
	case "mountain_peak":
		switch class {
		case "peak":
			return find("Peak")
		case "volcano":
			return find("Volcano")
		case "saddle":
			return find("Pass")
		}
	case "park":
		return find("Park")
	case "water_name":
		if class == "lake" {
			return find("Lake")
		}
	case "poi":
		switch sub {
		case "drinking_water":
			return find(mappedDrinkingWater)
		case "spring":
			return find("Spring")
		case "water_point":
			return find("Water point")
		}
		if strings.Contains(strings.ToLower(name), "trailhead") {
			return find("Trailhead")
		}
		switch sub {
		case "camp_site", "caravan_site", "wilderness_hut", "alpine_hut":
			if sub == "wilderness_hut" || sub == "alpine_hut" {
				return find("Shelter")
			}
			return find("Campsite")
		case "shelter":
			return find("Shelter")
		case "viewpoint":
			return find("Viewpoint")
		case "waterfall":
			return find("Waterfall")
		case "hot_spring":
			return find("Hot spring")
		case "hospital":
			return find("Hospital")
		case "fire_station":
			return find("Fire station")
		case "police":
			return find("Police")
		case "pharmacy":
			return find("Pharmacy")
		}
	}
	return 0
}

func isTrailClass(c string) bool { return c == "path" || c == "track" }

func unzigzag(u uint64) int { return int(u>>1) ^ -int(u&1) }

// firstPoint returns a feature's first position within its tile.
func firstPoint(g []byte) (int, int, bool) {
	c, n := binary.Uvarint(g)
	if n <= 0 || c&7 != 1 || c>>3 == 0 {
		return 0, 0, false
	}
	g = g[n:]
	dx, n := binary.Uvarint(g)
	if n <= 0 {
		return 0, 0, false
	}
	dy, m := binary.Uvarint(g[n:])
	if m <= 0 {
		return 0, 0, false
	}
	return unzigzag(dx), unzigzag(dy), true
}

func gunzipTile(b []byte) []byte {
	if len(b) < 2 || b[0] != 0x1f || b[1] != 0x8b {
		return b
	}
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	out, err := io.ReadAll(io.LimitReader(r, 16<<20))
	if err != nil {
		return nil
	}
	return out
}

// tileNames appends the named roads and places in a tile.
func tileNames(tile []byte, tx, ty int, out []tileName) []tileName {
	pbFields(gunzipTile(tile), func(f int, _ uint64, layer []byte) {
		if f != 3 {
			return
		}
		var name string
		pbFields(layer, func(f int, _ uint64, d []byte) {
			if f == 1 {
				name = string(d)
			}
		})
		switch name {
		case "transportation_name", "place", "poi", "mountain_peak", "park", "water_name":
		default:
			return
		}
		layerName := name
		place := name == "place"
		var feats, keys, vals [][]byte
		var nums []int
		extent := 4096
		pbFields(layer, func(f int, v uint64, d []byte) {
			switch f {
			case 2:
				feats = append(feats, d)
			case 3:
				keys = append(keys, d)
			case 4:
				var s []byte
				num := 0
				pbFields(d, func(f int, v uint64, x []byte) {
					switch f {
					case 1:
						s = x
					case 4, 5:
						num = int(v)
					case 6:
						num = unzigzag(v)
					}
				})
				vals = append(vals, s)
				nums = append(nums, num)
			case 5:
				if v > 0 {
					extent = int(v)
				}
			}
		})
		nameKey, enKey, refKey, classKey, rankKey, subKey := -1, -1, -1, -1, -1, -1
		routeKeys := map[int]bool{}
		for i, k := range keys {
			if bytes.HasPrefix(k, []byte("route_")) && bytes.HasSuffix(k, []byte("_name")) {
				routeKeys[i] = true
			}
			switch string(k) {
			case "subclass":
				subKey = i
			case "name":
				nameKey = i
			case "name_en":
				enKey = i
			case "ref":
				refKey = i
			case "class":
				classKey = i
			case "rank":
				rankKey = i
			}
		}
		for _, ft := range feats {
			var tags, geom []byte
			pbFields(ft, func(f int, _ uint64, d []byte) {
				switch f {
				case 2:
					tags = d
				case 4:
					geom = d
				}
			})
			var r tileName
			var en, sub string
			var routes []string
			for i := 0; i < len(tags); {
				k, n := binary.Uvarint(tags[i:])
				if n <= 0 {
					break
				}
				i += n
				v, n := binary.Uvarint(tags[i:])
				if n <= 0 {
					break
				}
				i += n
				if v >= uint64(len(vals)) {
					continue
				}
				if routeKeys[int(k)] {
					routes = append(routes, string(vals[v]))
					continue
				}
				switch int(k) {
				case subKey:
					sub = string(vals[v])
				case nameKey:
					r.name = string(vals[v])
				case enKey:
					en = string(vals[v])
				case refKey:
					r.ref = string(vals[v])
				case classKey:
					r.class = string(vals[v])
				case rankKey:
					r.rank = nums[v]
				}
			}
			if place && en != "" {
				r.name = en
			}
			if layerName != "transportation_name" && !place {
				if sub == "drinking_water" && !tileWaterAllowed(tags, keys, func(i int) string { return string(vals[i]) }, len(vals)) {
					continue
				}
				if r.feature = featureOf(layerName, r.class, sub, r.name); r.feature == 0 {
					continue
				}
				r.ref = ""
			}
			if r.name == "" {
				r.name, r.ref = r.ref, ""
			}
			dx, dy, ok := firstPoint(geom)
			if (r.name == "" && len(routes) == 0) || !ok {
				continue
			}
			pos := func(tile, d int) uint32 {
				v := d * unitsPerTile / extent
				return uint32(tile*unitsPerTile + min(max(v, 0), unitsPerTile-1))
			}
			r.x, r.y, r.place = pos(tx, dx), pos(ty, dy), place
			if r.name != "" {
				out = append(out, r)
			}
			for _, route := range routes { // "Appalachian Trail" across its local names
				if route != "" && route != r.name {
					x := r
					x.name, x.ref = route, ""
					out = append(out, x)
				}
			}
		}
	})
	return out
}

func parseTileURL(u string) (x, y int, ok bool) {
	rest, found := strings.CutPrefix(u, streetZoom)
	if !found {
		return 0, 0, false
	}
	a, b, found := strings.Cut(rest, "/")
	if !found {
		return 0, 0, false
	}
	if i := strings.IndexByte(b, '.'); i > 0 {
		b = b[:i]
	}
	x, e1 := strconv.Atoi(a)
	y, e2 := strconv.Atoi(b)
	return x, y, e1 == nil && e2 == nil && x >= 0 && y >= 0 && x < 1<<14 && y < 1<<14
}

// --- building ---

type tileSlot struct {
	blob uint32
	x, y uint16
}

type streetOccRaw struct{ id, x, y uint32 }

type buildPlace struct {
	name   string
	x, y   uint32
	weight float32
	town   bool
	size   float32 // how prominent, for choosing which occurrence to show first
}

type streetBand struct {
	ids     map[string]uint32
	names   []string
	rank    []uint8
	trail   []bool // a footpath or track, kept apart from a road of the same name
	feature []uint8
	refs    map[uint32][]string
	occ     []streetOccRaw
	places  []buildPlace
	placeAt map[string]bool
	fine    bool // points from a places set: keep same-named ones that are close together
}

func (s *streetBand) add(r *tileName) {
	if r.place {
		w, ok := placeWeights[r.class]
		if !ok {
			return
		}
		key := r.name + "\x00" + strconv.Itoa(int(r.x>>8)) + "," + strconv.Itoa(int(r.y>>8))
		if !s.placeAt[key] {
			s.placeAt[key] = true
			size := w
			if (r.class == "city" || r.class == "town") && r.rank > 0 {
				size += float32(max(0, 12-r.rank)) * 3 // lower ranks are bigger places
			}
			s.places = append(s.places, buildPlace{r.name, r.x, r.y, w, r.class == "city" || r.class == "town" || r.class == "village", size})
		}
		return
	}
	key := r.name
	isTrail := r.feature == 0 && isTrailClass(r.class)
	if r.feature > 0 {
		key = string([]byte{0, r.feature}) + r.name
	} else if isTrail {
		key = "\x00\xff" + r.name
	}
	id, ok := s.ids[key]
	if !ok {
		id = uint32(len(s.names))
		s.ids[key] = id
		s.names = append(s.names, r.name)
		s.rank = append(s.rank, 0)
		s.trail = append(s.trail, isTrail)
		s.feature = append(s.feature, r.feature)
	}
	rank, known := streetRoadRank[strings.TrimSuffix(r.class, "_construction")]
	if !known {
		rank = 60
	}
	if r.feature > 0 {
		rank = uint8(featureTypes[r.feature].rank)
	} else if isTrail {
		rank = 75 // a named trail matters more than a driveway
	}
	s.rank[id] = max(s.rank[id], rank)
	if r.ref != "" && r.ref != r.name && len(s.refs[id]) < 6 && !slices.Contains(s.refs[id], r.ref) {
		s.refs[id] = append(s.refs[id], r.ref) // a road can carry several route numbers along its length
	}
	s.occ = append(s.occ, streetOccRaw{id, r.x, r.y})
}

type placeGrid struct {
	places []buildPlace
	near   map[uint32][]int32 // zoom 12 cells, every place
	towns  map[uint32][]int32 // zoom 10 cells, towns and larger
}

func cellKey(x, y uint32) uint32 { return x<<16 | y }

func newPlaceGrid(p []buildPlace) *placeGrid {
	g := &placeGrid{places: p, near: map[uint32][]int32{}, towns: map[uint32][]int32{}}
	for i := range p {
		k := cellKey(p[i].x>>6, p[i].y>>6)
		g.near[k] = append(g.near[k], int32(i))
		if p[i].town {
			k = cellKey(p[i].x>>8, p[i].y>>8)
			g.towns[k] = append(g.towns[k], int32(i))
		}
	}
	return g
}

func (g *placeGrid) best(cells map[uint32][]int32, shift uint, x, y uint32, reach float64) int32 {
	cx, cy := int(x>>shift), int(y>>shift)
	best, score := int32(-1), math.MaxFloat64
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			if cx+dx < 0 || cy+dy < 0 {
				continue
			}
			for _, i := range cells[cellKey(uint32(cx+dx), uint32(cy+dy))] {
				p := &g.places[i]
				d := math.Hypot(float64(p.x)-float64(x), float64(p.y)-float64(y))
				if s := d / float64(p.weight); d <= reach && s < score {
					best, score = i, s
				}
			}
		}
	}
	return best
}

type streetOcc struct {
	near, town int32
	x, y       uint32
}

// BuildStreets indexes the street names in a map archive, returning the base
// names of the files written to dir.
func BuildStreets(ctx context.Context, a *zim.Archive, dir string, opt BuildOptions) (names []string, docs, terms int, size int64, err error) {
	report := func(f float64) {
		if opt.Progress != nil {
			opt.Progress(f)
		}
	}
	// Name tables are large, so keep the garbage collector close behind.
	defer debug.SetGCPercent(debug.SetGCPercent(40))
	defer debug.FreeOSMemory()
	var perColumn [1 << 14]int
	total, seen := 0, 0
	err = a.Scan(func(e *zim.Entry) bool {
		if seen++; seen%65536 == 0 && ctx.Err() != nil {
			return false
		}
		if e.Namespace == 'C' && !e.IsRedirect {
			if x, _, ok := parseTileURL(e.URL); ok {
				perColumn[x]++
				total++
			}
		}
		return true
	})
	if err != nil {
		return nil, 0, 0, 0, err
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, 0, err
	}
	if total == 0 {
		return nil, 0, 0, 0, nil
	}
	type band struct{ lo, hi int }
	var bands []band
	lo, n := 0, 0
	for x, c := range perColumn {
		if n > 0 && n+c > maxStreetTiles {
			bands = append(bands, band{lo, x})
			lo, n = x, 0
		}
		n += c
	}
	bands = append(bands, band{lo, len(perColumn)})
	for i, b := range bands {
		base := float64(i) / float64(len(bands))
		step := func(f float64) { report(0.02 + 0.98*(base+f/float64(len(bands)))) }
		name := fmt.Sprintf("streets%02d", i)
		d, t, sz, err := buildStreetBand(ctx, a, filepath.Join(dir, name), b.lo, b.hi, opt, step)
		if err != nil {
			return nil, 0, 0, 0, err
		}
		if d > 0 {
			names = append(names, name)
			docs, terms, size = docs+d, terms+t, size+sz
		}
	}
	return names, docs, terms, size, nil
}

func buildStreetBand(ctx context.Context, a *zim.Archive, base string, lo, hi int, opt BuildOptions, step func(float64)) (int, int, int64, error) {
	byCluster := map[uint32][]tileSlot{}
	seen := 0
	err := a.Scan(func(e *zim.Entry) bool {
		if seen++; seen%65536 == 0 && ctx.Err() != nil {
			return false
		}
		if e.Namespace == 'C' && !e.IsRedirect && e.Mime != "" {
			if x, y, ok := parseTileURL(e.URL); ok && x >= lo && x < hi {
				byCluster[e.Cluster] = append(byCluster[e.Cluster], tileSlot{e.Blob, uint16(x), uint16(y)})
			}
		}
		return true
	})
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return 0, 0, 0, err
	}
	clusters := make([]uint32, 0, len(byCluster))
	for c := range byCluster {
		clusters = append(clusters, c)
	}
	slices.Sort(clusters)
	sb := &streetBand{ids: map[string]uint32{}, refs: map[uint32][]string{}, placeAt: map[string]bool{}}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	jobs := make(chan uint32)
	results := make(chan []tileName, 16)
	var wg sync.WaitGroup
	for w := 0; w < max(2, min(runtime.NumCPU(), 8)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				raw, err := a.RawCluster(c)
				if err != nil {
					if errors.Is(err, zim.ErrCorrupt) {
						results <- nil // skip one damaged cluster
					} else {
						cancel(err) // the drive itself is failing
					}
					continue
				}
				cl, err := zim.DecodeCluster(raw)
				if err != nil {
					results <- nil
					continue
				}
				var out []tileName
				for _, s := range byCluster[c] {
					if b, err := zim.Blob(cl, s.blob); err == nil {
						out = tileNames(b, int(s.x), int(s.y), out)
					}
				}
				select {
				case results <- out:
				case <-ctx.Done():
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, c := range clusters {
			if opt.Pace != nil {
				opt.Pace()
			}
			select {
			case jobs <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { wg.Wait(); close(results) }()
	done := 0
	for rs := range results {
		for i := range rs {
			sb.add(&rs[i])
		}
		if done++; done%32 == 0 {
			step(0.8 * float64(done) / float64(max(1, len(clusters))))
		}
	}
	if err := context.Cause(ctx); err != nil {
		return 0, 0, 0, err
	}
	byCluster = nil
	return sb.write(ctx, base, step)
}

func (sb *streetBand) write(ctx context.Context, base string, step func(float64)) (int, int, int64, error) {
	if len(sb.names) == 0 {
		return 0, 0, 0, nil
	}
	cell := func(o streetOccRaw) uint64 { return uint64(cellKey(o.x>>6, o.y>>6)) }
	if sb.fine { // every point of a places set is its own, however close
		cell = func(o streetOccRaw) uint64 { return uint64(o.x)<<32 | uint64(o.y) }
	}
	slices.SortFunc(sb.occ, func(a, b streetOccRaw) int { return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(cell(a), cell(b))) })
	sb.occ = slices.CompactFunc(sb.occ, func(a, b streetOccRaw) bool { return a.id == b.id && cell(a) == cell(b) })
	grid := newPlaceGrid(sb.places)
	near, town := make([]int32, len(sb.occ)), make([]int32, len(sb.occ))
	var wg sync.WaitGroup
	workers := max(2, runtime.NumCPU())
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := len(sb.occ) * w / workers; i < len(sb.occ)*(w+1)/workers; i++ {
				o := sb.occ[i]
				town[i] = grid.best(grid.towns, 8, o.x, o.y, 256)
				near[i] = grid.best(grid.near, 6, o.x, o.y, 64)
				if near[i] < 0 {
					near[i] = town[i]
				}
			}
		}(w)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return 0, 0, 0, err
	}
	step(0.84)

	// Group by name, keeping one occurrence per nearby place.
	weight := func(i int32) float32 {
		if i < 0 {
			return 0
		}
		return grid.places[i].size
	}
	groups := make([][]streetOcc, len(sb.names))
	for i := 0; i < len(sb.occ); {
		id := sb.occ[i].id
		seen := map[int64]int{}
		var list []streetOcc
		for ; i < len(sb.occ) && sb.occ[i].id == id; i++ {
			o := sb.occ[i]
			k := int64(near[i])
			if k < 0 {
				k = -1 - int64(o.x>>10)<<20 - int64(o.y>>10)
			}
			limit := cellsPerPlace
			switch {
			case sb.fine: // separate peaks, or stores, of one name can be close together
				k, limit = int64(o.x)<<24|int64(o.y), 1
			case sb.feature[id] > 0: // labels repeat in every tile: keep one per area
				k, limit = int64(o.x>>8)<<20|int64(o.y>>8), 1
			}
			if seen[k] < limit && len(list) < maxOccurrences {
				seen[k]++
				list = append(list, streetOcc{near[i], town[i], o.x, o.y})
			}
		}
		slices.SortStableFunc(list, func(a, b streetOcc) int {
			return cmp.Compare(2*weight(b.town)+weight(b.near), 2*weight(a.town)+weight(a.near))
		})
		groups[id] = list
	}
	sb.occ, near, town = nil, nil, nil

	// Towns and neighborhoods become entries too, so they can be found by name.
	streets := len(sb.names)
	byName := map[string][]streetOcc{}
	for i := range sb.places {
		p := &sb.places[i]
		byName[p.name] = append(byName[p.name], streetOcc{int32(i), grid.best(grid.towns, 8, p.x, p.y, 256), p.x, p.y})
	}
	for name, list := range byName {
		slices.SortStableFunc(list, func(a, b streetOcc) int { return cmp.Compare(weight(b.near), weight(a.near)) })
		sb.names = append(sb.names, name)
		sb.rank = append(sb.rank, uint8(min(200, 90+int(weight(list[0].near))*4)))
		groups = append(groups, list)
	}

	alpha := make([]uint32, len(sb.names))
	for i := range alpha {
		alpha[i] = uint32(i)
	}
	slices.SortFunc(alpha, func(a, b uint32) int { return strings.Compare(sb.names[a], sb.names[b]) })
	recordOf := make([]uint32, len(sb.names))
	for r, id := range alpha {
		recordOf[id] = uint32(r)
	}
	placeNames := make([]string, len(sb.places))
	placeTokens := make([][]string, len(sb.places))
	for i := range sb.places {
		placeNames[i] = sb.places[i].name
		for _, t := range Tokenize(sb.places[i].name) {
			if !IsStop(t.Text) && len(t.Text) > 1 {
				placeTokens[i] = append(placeTokens[i], t.Text)
			}
		}
	}

	type streetDoc struct {
		id   uint32
		imp  uint8
		az   uint64
		toks []Token
	}
	kindOf := func(id uint32) uint8 {
		switch {
		case int(id) >= streets:
			return KindPlace
		case sb.feature[id] > 0:
			return KindFeature
		case sb.trail[id]:
			return KindTrail
		}
		return KindStreet
	}
	list := make([]streetDoc, 0, len(sb.names))
	for id, name := range sb.names {
		toks := Tokenize(name)
		if len(toks) == 0 || len(groups[id]) == 0 {
			continue
		}
		list = append(list, streetDoc{uint32(id), uint8(min(255, int(sb.rank[id])+min(50, 6*bits.Len(uint(len(groups[id])))))), azKey(Fold(name)), toks})
	}
	slices.SortFunc(list, func(a, b streetDoc) int {
		return cmp.Or(cmp.Compare(b.imp, a.imp), cmp.Compare(a.az, b.az), cmp.Compare(a.id, b.id))
	})
	docs := make([]doc, len(list))
	sink := newSink()
	for i := range list {
		d := &list[i]
		id := int32(i)
		docs[i] = doc{ref: recordOf[d.id], az: d.az, tlen: uint8(min(titleStats(d.toks), 255)), kind: kindOf(d.id), imp: d.imp}
		sink.addName(d.toks, id, maskTitle)
		for _, t := range d.toks {
			for _, alt := range streetWords[t.Text] {
				sink.add(alt, id, maskTitle)
			}
		}
		if int(d.id) < streets && sb.feature[d.id] > 0 {
			for _, t := range Tokenize(featureTypes[sb.feature[d.id]].words) {
				sink.add(t.Text, id, maskAlias)
			}
		}
		for _, refs := range sb.refs[d.id] {
			for _, ref := range strings.Split(refs, ";") {
				sink.addName(Tokenize(ref), id, maskAlias)
				if c := compactRoadCode(ref); c != "" {
					sink.add(c, id, maskAlias)
				}
			}
		}
		if c := compactRoadCode(sb.names[d.id]); c != "" {
			sink.add(c, id, maskTitle)
		}
		done := map[string]bool{}
		for _, o := range groups[d.id] {
			for _, p := range []int32{o.near, o.town} {
				if p < 0 {
					continue
				}
				for _, t := range placeTokens[p] {
					if !done[t] {
						done[t] = true
						sink.add(t, id, maskExtra)
					}
				}
			}
		}
	}
	step(0.9)
	f, err := os.Create(base + ".idx")
	if err != nil {
		return 0, 0, 0, err
	}
	n, err := writeShard(f, docs, sink.terms, sink.pairs)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, 0, 0, err
	}
	step(0.96)
	m, err := writeStreetDB(base+".dat", placeNames, sb.places, len(alpha), func(r int, buf []byte) []byte {
		id := alpha[r]
		cls := uint8(0)
		if int(id) < streets {
			cls = sb.feature[id]
		}
		return appendStreetRecord(buf, sb.names[id], cls, groups[id])
	})
	if err != nil {
		return 0, 0, 0, err
	}
	return len(docs), len(sink.terms), n + m, nil
}

// compactRoadCode turns "I 25" or "US-101" into the "i25" form queries use.
func compactRoadCode(s string) string {
	var words []string
	for _, t := range Tokenize(s) {
		if !t.Extra {
			words = append(words, t.Text)
		}
	}
	if len(words) != 2 {
		return ""
	}
	return RoadCode(words[0], words[1])
}

// RoadCode joins a short letter prefix and a number, or returns "".
func RoadCode(a, b string) string {
	if len(a) > 3 || len(b) > 5 || a == "" || b == "" {
		return ""
	}
	for i := 0; i < len(a); i++ {
		if a[i] < 'a' || a[i] > 'z' {
			return ""
		}
	}
	for i := 0; i < len(b); i++ {
		if b[i] < '0' || b[i] > '9' {
			return ""
		}
	}
	return a + b
}

func appendStreetRecord(b []byte, name string, feature uint8, occ []streetOcc) []byte {
	b = binary.AppendUvarint(b, uint64(len(name)))
	b = append(b, name...)
	b = append(b, feature)
	b = binary.AppendUvarint(b, uint64(len(occ)))
	var px, py int64
	for _, o := range occ {
		b = binary.AppendUvarint(b, uint64(o.near+1))
		b = binary.AppendUvarint(b, uint64(o.town+1))
		b = binary.AppendVarint(b, int64(o.x)-px)
		b = binary.AppendVarint(b, int64(o.y)-py)
		px, py = int64(o.x), int64(o.y)
	}
	return b
}

type streetBlockRef struct {
	First int   `json:"f"`
	Off   int64 `json:"o"`
	Len   int   `json:"l"`
}

type streetTOC struct {
	Records   int              `json:"records"`
	PlacesOff int64            `json:"placesOff"`
	PlacesLen int              `json:"placesLen"`
	GeoOff    int64            `json:"geoOff"` // each place's position and size
	GeoLen    int              `json:"geoLen"`
	Blocks    []streetBlockRef `json:"blocks"`
}

func writeStreetDB(path string, places []string, info []buildPlace, records int, appendRecord func(int, []byte) []byte) (int64, error) {
	f, err := os.Create(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBetterCompression))
	if err != nil {
		return 0, err
	}
	defer enc.Close()
	var off int64
	put := func(b []byte) error {
		_, err := f.Write(b)
		off += int64(len(b))
		return err
	}
	if err := put([]byte(streetMagic)); err != nil {
		return 0, err
	}
	toc := streetTOC{Records: records, PlacesOff: off}
	z := enc.EncodeAll([]byte(strings.Join(places, "\n")), nil)
	toc.PlacesLen = len(z)
	if err := put(z); err != nil {
		return 0, err
	}
	var geo []byte
	for i := range info {
		p := &info[i]
		flag := byte(0)
		if p.town {
			flag = 1
		}
		geo = binary.LittleEndian.AppendUint32(geo, p.x)
		geo = binary.LittleEndian.AppendUint32(geo, p.y)
		geo = binary.LittleEndian.AppendUint32(geo, math.Float32bits(p.size))
		geo = append(geo, flag)
	}
	toc.GeoOff = off
	z = enc.EncodeAll(geo, z[:0])
	toc.GeoLen = len(z)
	if err := put(z); err != nil {
		return 0, err
	}
	var raw []byte
	first := 0
	flush := func(next int) error {
		if len(raw) == 0 {
			return nil
		}
		z = enc.EncodeAll(raw, z[:0])
		toc.Blocks = append(toc.Blocks, streetBlockRef{first, off, len(z)})
		raw, first = raw[:0], next
		return put(z)
	}
	for r := 0; r < records; r++ {
		raw = appendRecord(r, raw)
		if len(raw) >= streetBlock {
			if err := flush(r + 1); err != nil {
				return 0, err
			}
		}
	}
	if err := flush(records); err != nil {
		return 0, err
	}
	tocAt := off
	tb, err := json.Marshal(toc)
	if err != nil {
		return 0, err
	}
	if err := put(tb); err != nil {
		return 0, err
	}
	var tail [16]byte
	binary.LittleEndian.PutUint64(tail[:], uint64(tocAt))
	copy(tail[8:], streetMagic)
	if err := put(tail[:]); err != nil {
		return 0, err
	}
	return off, f.Sync()
}

// --- reading ---

var streetDecoder, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(1<<30))

type streetChunk struct {
	data []byte
	offs []uint32
}

// streetDB holds street records, read a compressed block at a time.
type streetDB struct {
	f   *os.File
	toc streetTOC

	placesOnce sync.Once
	places     []string
	placesErr  error

	indexOnce sync.Once
	index     *placeIndex
	indexErr  error

	mu    sync.Mutex
	cache map[int]*streetChunk
	order []int
}

func openStreetDB(path string) (*streetDB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	var tail [16]byte
	size := fi.Size()
	if size < 24 {
		f.Close()
		return nil, errBadShard
	}
	if _, err := f.ReadAt(tail[:], size-16); err != nil {
		f.Close()
		return nil, err
	}
	at := int64(binary.LittleEndian.Uint64(tail[:]))
	if string(tail[8:]) != streetMagic || at < 8 || at > size-16 || size-16-at > 16<<20 {
		f.Close()
		return nil, errBadShard
	}
	tb := make([]byte, size-16-at)
	if _, err := f.ReadAt(tb, at); err != nil {
		f.Close()
		return nil, err
	}
	d := &streetDB{f: f, cache: map[int]*streetChunk{}}
	if json.Unmarshal(tb, &d.toc) != nil {
		f.Close()
		return nil, errBadShard
	}
	return d, nil
}

func (d *streetDB) readZ(off int64, n int) ([]byte, error) {
	if off < 8 || n < 0 || n > 1<<28 {
		return nil, errBadShard
	}
	z := make([]byte, n)
	if _, err := d.f.ReadAt(z, off); err != nil {
		return nil, err
	}
	b, err := streetDecoder.DecodeAll(z, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errBadShard, err)
	}
	return b, nil
}

func (d *streetDB) placeNames() ([]string, error) {
	d.placesOnce.Do(func() {
		b, err := d.readZ(d.toc.PlacesOff, d.toc.PlacesLen)
		if err != nil {
			d.placesErr = err
			return
		}
		if len(b) > 0 {
			d.places = strings.Split(string(b), "\n")
		}
	})
	return d.places, d.placesErr
}

func skipStreetRecord(b []byte, p int) (int, bool) {
	uv := func() (uint64, bool) {
		if p > len(b) {
			return 0, false
		}
		v, n := binary.Uvarint(b[p:])
		p += n
		return v, n > 0
	}
	sv := func() bool {
		if p > len(b) {
			return false
		}
		_, n := binary.Varint(b[p:])
		p += n
		return n > 0
	}
	l, ok := uv()
	if !ok || l > uint64(len(b)-p) {
		return 0, false
	}
	p += int(l) + 1
	n, ok := uv()
	if !ok {
		return 0, false
	}
	for ; n > 0; n-- {
		_, a := uv()
		_, c := uv()
		if !a || !c || !sv() || !sv() {
			return 0, false
		}
	}
	return p, true
}

func (d *streetDB) chunk(i int) (*streetChunk, error) {
	d.mu.Lock()
	c := d.cache[i]
	d.mu.Unlock()
	if c != nil {
		return c, nil
	}
	ref := d.toc.Blocks[i]
	b, err := d.readZ(ref.Off, ref.Len)
	if err != nil {
		return nil, err
	}
	c = &streetChunk{data: b}
	for p := 0; p < len(b); {
		c.offs = append(c.offs, uint32(p))
		next, ok := skipStreetRecord(b, p)
		if !ok {
			return nil, errBadShard
		}
		p = next
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cache[i] == nil {
		d.cache[i] = c
		d.order = append(d.order, i)
		if len(d.order) > 96 {
			delete(d.cache, d.order[0])
			d.order = d.order[1:]
		}
	}
	return c, nil
}

// record returns a name, its feature type and its occurrences, most significant place first.
func (d *streetDB) record(r uint32) (string, uint8, []streetOcc, error) {
	blocks := d.toc.Blocks
	i := sortSearchBlocks(blocks, int(r))
	if i < 0 {
		return "", 0, nil, errBadShard
	}
	c, err := d.chunk(i)
	if err != nil {
		return "", 0, nil, err
	}
	at := int(r) - blocks[i].First
	if at < 0 || at >= len(c.offs) {
		return "", 0, nil, errBadShard
	}
	b := c.data
	p := int(c.offs[at])
	l, n := binary.Uvarint(b[p:])
	p += n
	name := string(b[p : p+int(l)])
	p += int(l)
	feature := b[p]
	p++
	count, n := binary.Uvarint(b[p:])
	p += n
	occ := make([]streetOcc, 0, count)
	var x, y int64
	for ; count > 0; count-- {
		near, n := binary.Uvarint(b[p:])
		p += n
		town, n := binary.Uvarint(b[p:])
		p += n
		dx, n := binary.Varint(b[p:])
		p += n
		dy, n := binary.Varint(b[p:])
		p += n
		x, y = x+dx, y+dy
		occ = append(occ, streetOcc{int32(near) - 1, int32(town) - 1, uint32(x), uint32(y)})
	}
	return name, feature, occ, nil
}

func sortSearchBlocks(b []streetBlockRef, r int) int {
	lo, hi := 0, len(b)
	for lo < hi {
		mid := (lo + hi) / 2
		if b[mid].First <= r {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo - 1
}

func streetLatLon(x, y uint32) (lat, lon float64) {
	lon = (float64(x)+0.5)/worldUnits*360 - 180
	lat = math.Atan(math.Sinh(math.Pi*(1-2*(float64(y)+0.5)/worldUnits))) * 180 / math.Pi
	return lat, lon
}

func coordText(lat, lon float64) string {
	ns, ew := "N", "E"
	if lat < 0 {
		ns, lat = "S", -lat
	}
	if lon < 0 {
		ew, lon = "W", -lon
	}
	return fmt.Sprintf("%.3f° %s, %.3f° %s", lat, ns, lon, ew)
}

// hydrateStreet fills in a street result, choosing the occurrence that best
// fits any town named in the query. Other towns become "also in" links.
func (m *Manager) hydrateStreet(h *hit, r *Result) (*Result, error) {
	fail := func(err error) (*Result, error) {
		h.s.fail(err)
		return nil, err
	}
	db := h.s.streets
	ref, err := h.s.s.ref(h.id)
	if err != nil {
		return fail(err)
	}
	name, feature, occ, err := db.record(ref)
	if err != nil {
		return fail(err)
	}
	places, err := db.placeNames()
	if err != nil {
		return fail(err)
	}
	if len(occ) == 0 {
		return nil, errBadShard
	}
	// Words of the query the name doesn't explain must be about the place.
	var open []map[string]bool
	allowed := 0
	if p := h.plan; p != nil {
		allowed = max(0, len(p.clauses)-p.need)
		for i, c := range p.clauses {
			if h.inName&(1<<i) == 0 {
				words := map[string]bool{}
				for _, v := range c.variants {
					words[v.word] = true
				}
				open = append(open, words)
			}
		}
	}
	placeName := func(i int32) string {
		if i >= 0 && int(i) < len(places) {
			return places[i]
		}
		return ""
	}
	memo := map[int32]uint32{}
	matches := func(i int32) uint32 {
		if i < 0 || len(open) == 0 {
			return 0
		}
		v, ok := memo[i]
		if !ok {
			for _, t := range Tokenize(placeName(i)) {
				for c, words := range open {
					if words[t.Text] {
						v |= 1 << c
					}
				}
			}
			memo[i] = v
		}
		return v
	}
	score := func(o *streetOcc) int { return bits.OnesCount32(matches(o.near) | matches(o.town)) }
	label := func(o *streetOcc) string {
		a, b := placeName(o.near), placeName(o.town)
		switch {
		case a == "":
			return b
		case b == "" || a == b:
			return a
		}
		return a + ", " + b
	}
	best := 0
	top := score(&occ[0])
	for i := 1; i < len(occ) && len(open) > 0 && top < len(open); i++ {
		if s := score(&occ[i]); s > top {
			best, top = i, s
		}
	}
	if top < len(open)-allowed {
		return nil, nil // the street exists, but not in the place asked for
	}
	order := occ
	if h.plan != nil && h.plan.near != nil { // closest to the map's center first
		c := h.plan.near
		order = make([]streetOcc, 0, len(occ))
		for i := range occ {
			if score(&occ[i]) == top {
				order = append(order, occ[i])
			}
		}
		km := make(map[[2]uint32]float64, len(order))
		for _, o := range order {
			lat, lon := streetLatLon(o.x, o.y)
			km[[2]uint32{o.x, o.y}] = distanceKM(c[0], c[1], lat, lon)
		}
		slices.SortStableFunc(order, func(a, b streetOcc) int {
			return cmp.Compare(km[[2]uint32{a.x, a.y}], km[[2]uint32{b.x, b.y}])
		})
		best = 0
	}
	o := &order[best]
	lat, lon := streetLatLon(o.x, o.y)
	book := h.s.owner.info.Book
	isPlace := h.s.s.kind[h.id] == KindPlace
	zoom := 14
	r.Near = label(o)
	if isPlace {
		zoom = 12
		r.Near = placeName(o.town)
		if r.Near == name {
			r.Near = ""
		}
	}
	r.Title, r.Lat, r.Lon, r.Zoom = name, lat, lon, zoom
	r.Link = mapLink(book, lat, lon, zoom)
	r.Snippet = coordText(lat, lon)
	if r.Near != "" {
		r.Snippet = "Near " + r.Near + " · " + r.Snippet
	}
	if int(feature) < len(featureTypes) && feature > 0 {
		r.Snippet = featureTypes[feature].label + " · " + r.Snippet
		r.Zoom = featureTypes[feature].zoom
		r.Link = mapLink(book, lat, lon, r.Zoom)
	}
	areas := map[int32]bool{}
	for i := range occ {
		areas[occ[i].near] = true
	}
	if len(areas) > 1 {
		r.Snippet += fmt.Sprintf(" · %d areas", len(areas))
	}
	used := map[string]bool{r.Near: true, "": true}
	for i := range order {
		x := &order[i]
		l := label(x)
		if isPlace { // places of one name are told apart by the town near them
			l = placeName(x.town)
			if l == name || l == "" {
				l = fmt.Sprintf("%.2f, %.2f", streetLat(x), streetLon(x))
			}
		}
		if !used[l] && score(x) == top {
			used[l] = true
			la, lo := streetLatLon(x.x, x.y)
			r.Also = append(r.Also, AlsoIn{Source: l, Link: mapLink(book, la, lo, zoom), Lat: la, Lon: lo})
			if len(r.Also) == 6 {
				break
			}
		}
	}
	return r, nil
}

func streetLat(o *streetOcc) float64 { lat, _ := streetLatLon(o.x, o.y); return lat }
func streetLon(o *streetOcc) float64 { _, lon := streetLatLon(o.x, o.y); return lon }

func mapLink(book string, lat, lon float64, zoom int) string {
	return fmt.Sprintf("/kiwix/content/%s/index.html#lat=%.5f&lon=%.5f&zoom=%d", book, lat, lon, zoom)
}

func distanceKM(lat1, lon1, lat2, lon2 float64) float64 {
	const r = math.Pi / 180
	a := math.Pow(math.Sin((lat2-lat1)*r/2), 2) + math.Cos(lat1*r)*math.Cos(lat2*r)*math.Pow(math.Sin((lon2-lon1)*r/2), 2)
	return 12742 * math.Asin(math.Min(1, math.Sqrt(a)))
}

var placeSpotRE = regexp.MustCompile(`#lat=(-?[0-9.]+)&(?:amp;)?lon=(-?[0-9.]+)&(?:amp;)?zoom=([0-9.]+)`)

// placeSpot reads the position from a map archive's page for a place.
func placeSpot(page []byte) (lat, lon float64, zoom int, ok bool) {
	m := placeSpotRE.FindSubmatch(page)
	if m == nil {
		return 0, 0, 0, false
	}
	lat, e1 := strconv.ParseFloat(string(m[1]), 64)
	lon, e2 := strconv.ParseFloat(string(m[2]), 64)
	z, e3 := strconv.ParseFloat(string(m[3]), 64)
	return lat, lon, int(z), e1 == nil && e2 == nil && e3 == nil
}

// MapPin is one spot to mark on the map.
type MapPin struct {
	Title  string               `json:"title"`
	Kind   string               `json:"kind"`
	Lat    float64              `json:"lat"`
	Lon    float64              `json:"lon"`
	Zoom   int                  `json:"zoom"`
	Near   string               `json:"near,omitempty"`
	Link   string               `json:"link"`
	Source string               `json:"source"`
	Type   string               `json:"type,omitempty"` // "Campsite", "Peak" and so on
	Water  *places.WaterDetails `json:"water,omitempty"`
	// Article is an encyclopedia page about this place, when one is known.
	Article string `json:"article,omitempty"`

	score float64
}

// SetMapLink gives the pin a bookmarkable location on the selected map.
func (p *MapPin) SetMapLink(book string) {
	p.Link = mapLink(book, p.Lat, p.Lon, p.Zoom)
}

// MapPins turns results into spots, favoring those around the map's center.
// How strongly depends on zoom: a street nearby matters more the closer you look.
func MapPins(r *Response, near *[2]float64, zoom float64, limit int) []MapPin {
	reach := 40075 / math.Pow(2, max(zoom, 0)) * 1.5
	var out []MapPin
	seen := map[string]bool{}
	add := func(p MapPin, score float64) {
		key := fmt.Sprintf("%s|%.3f|%.3f", p.Title, p.Lat, p.Lon)
		if seen[key] {
			return
		}
		seen[key] = true
		p.score = score
		if p.Kind == "place" {
			p.score *= 1.6 // a town outranks a street named after it
		}
		if near != nil {
			p.score /= 1 + distanceKM(near[0], near[1], p.Lat, p.Lon)/reach
		}
		out = append(out, p)
	}
	for i := range r.Results {
		x := &r.Results[i]
		if x.Lat == 0 && x.Lon == 0 {
			continue
		}
		base := MapPin{Title: x.Title, Kind: x.Kind, Lat: x.Lat, Lon: x.Lon, Zoom: x.Zoom, Near: x.Near, Link: x.Link, Source: x.Source}
		add(base, x.Score)
		for k, a := range x.Also {
			if k == 4 {
				break
			}
			p := base
			p.Lat, p.Lon, p.Near, p.Link = a.Lat, a.Lon, a.Source, a.Link
			add(p, x.Score*0.9)
		}
	}
	slices.SortStableFunc(out, func(a, b MapPin) int { return cmp.Compare(b.score, a.score) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
