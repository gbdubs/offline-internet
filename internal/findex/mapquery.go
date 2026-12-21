package findex

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// This file reads what someone types into the map. The map knows street names
// and places but not house numbers, so an address is reduced to the parts the
// data can answer, and the rest is remembered only to explain the result.

type usState struct {
	code, name             string
	lat1, lon1, lat2, lon2 float64
}

func (s *usState) has(lat, lon float64) bool {
	const m = 0.15 // state outlines are only approximated by these boxes
	return lat >= s.lat1-m && lat <= s.lat2+m && lon >= s.lon1-m && lon <= s.lon2+m
}

var usStates = []usState{
	{"al", "alabama", 30.14, -88.47, 35.01, -84.89}, {"ak", "alaska", 51.2, -179.99, 71.5, -129.9}, {"az", "arizona", 31.33, -114.82, 37, -109.04},
	{"ar", "arkansas", 33, -94.62, 36.5, -89.64}, {"ca", "california", 32.53, -124.41, 42.01, -114.13}, {"co", "colorado", 36.99, -109.06, 41, -102.04},
	{"ct", "connecticut", 40.98, -73.73, 42.05, -71.78}, {"de", "delaware", 38.45, -75.79, 39.84, -75.04}, {"dc", "district of columbia", 38.79, -77.12, 39, -76.91},
	{"fl", "florida", 24.4, -87.63, 31, -80.03}, {"ga", "georgia", 30.36, -85.61, 35, -80.84}, {"hi", "hawaii", 18.9, -160.25, 22.24, -154.8},
	{"id", "idaho", 42, -117.24, 49, -111.04}, {"il", "illinois", 36.97, -91.51, 42.51, -87.02}, {"in", "indiana", 37.77, -88.1, 41.76, -84.78},
	{"ia", "iowa", 40.37, -96.64, 43.5, -90.14}, {"ks", "kansas", 36.99, -102.05, 40, -94.59}, {"ky", "kentucky", 36.5, -89.57, 39.15, -81.96},
	{"la", "louisiana", 28.93, -94.04, 33.02, -88.82}, {"me", "maine", 43.06, -71.08, 47.46, -66.95}, {"md", "maryland", 37.91, -79.49, 39.72, -75.05},
	{"ma", "massachusetts", 41.24, -73.51, 42.89, -69.93}, {"mi", "michigan", 41.7, -90.42, 48.31, -82.41}, {"mn", "minnesota", 43.5, -97.24, 49.38, -89.49},
	{"ms", "mississippi", 30.17, -91.66, 35, -88.1}, {"mo", "missouri", 36, -95.77, 40.61, -89.1}, {"mt", "montana", 44.36, -116.05, 49, -104.04},
	{"ne", "nebraska", 40, -104.05, 43, -95.31}, {"nv", "nevada", 35, -120, 42, -114.04}, {"nh", "new hampshire", 42.7, -72.56, 45.31, -70.6},
	{"nj", "new jersey", 38.93, -75.56, 41.36, -73.89}, {"nm", "new mexico", 31.33, -109.05, 37, -103}, {"ny", "new york", 40.5, -79.76, 45.02, -71.85},
	{"nc", "north carolina", 33.84, -84.32, 36.59, -75.46}, {"nd", "north dakota", 45.94, -104.05, 49, -96.55}, {"oh", "ohio", 38.4, -84.82, 41.98, -80.52},
	{"ok", "oklahoma", 33.62, -103, 37, -94.43}, {"or", "oregon", 41.99, -124.57, 46.29, -116.46}, {"pa", "pennsylvania", 39.72, -80.52, 42.27, -74.69},
	{"ri", "rhode island", 41.15, -71.86, 42.02, -71.12}, {"sc", "south carolina", 32.03, -83.35, 35.22, -78.54}, {"sd", "south dakota", 42.48, -104.06, 45.95, -96.44},
	{"tn", "tennessee", 34.98, -90.31, 36.68, -81.65}, {"tx", "texas", 25.84, -106.65, 36.5, -93.51}, {"ut", "utah", 37, -114.05, 42, -109.04},
	{"vt", "vermont", 42.73, -73.44, 45.02, -71.46}, {"va", "virginia", 36.54, -83.68, 39.47, -75.24}, {"wa", "washington", 45.54, -124.85, 49, -116.92},
	{"wv", "west virginia", 37.2, -82.64, 40.64, -77.72}, {"wi", "wisconsin", 42.49, -92.89, 47.31, -86.25}, {"wy", "wyoming", 40.99, -111.06, 45.01, -104.05},
	{"pr", "puerto rico", 17.88, -67.95, 18.52, -65.22},
}

var stateByCode, stateByName = func() (map[string]*usState, map[string]*usState) {
	c, n := map[string]*usState{}, map[string]*usState{}
	for i := range usStates {
		s := &usStates[i]
		c[s.code], n[s.name] = s, s
	}
	return c, n
}()

// Words for kinds of road. The first of each group is the full form.
var streetTypeGroups = []string{"street st str strt", "avenue ave av aven avn avnue", "road rd", "drive dr drv", "lane ln", "court ct crt",
	"place pl", "boulevard blvd blv boul", "highway hwy hiway", "parkway pkwy pky parkwy", "terrace ter terr", "circle cir crcl", "trail trl",
	"square sq", "way wy", "loop lp", "alley aly", "bend bnd", "causeway cswy", "cove cv", "crossing xing", "expressway expy", "freeway fwy",
	"junction jct", "landing lndg", "pike pk", "plaza plz", "point pt", "ridge rdg", "route rte rt", "run", "turnpike tpke tpk", "row", "walk", "crescent cres",
	"esplanade esp", "bypass byp", "extension ext", "center ctr", "bridge brg", "heights hts", "hill hl", "view vw", "trace trce", "path", "pass"}

var directionGroups = []string{"north n no", "south s so", "east e", "west w", "northeast ne", "northwest nw", "southeast se", "southwest sw"}

// Words that are optional in a name: people drop them, or write them differently.
var titleGroups = []string{"doctor dr", "junior jr", "senior sr", "reverend rev", "president pres", "general gen", "saint st", "mount mt mtn", "fort ft"}

// Short forms that stand for several words.
var nameAliases = map[string][][]string{
	"mlk": {{"martin", "luther", "king"}, {"m", "l", "king"}, {"luther", "king"}}, "jfk": {{"john", "f", "kennedy"}, {"john", "fitzgerald", "kennedy"}, {"kennedy"}},
	"rfk": {{"robert", "f", "kennedy"}}, "fdr": {{"franklin", "d", "roosevelt"}, {"franklin", "delano", "roosevelt"}}, "lbj": {{"lyndon", "b", "johnson"}},
	"mass": {{"massachusetts"}}, "comm": {{"commonwealth"}}, "penn": {{"pennsylvania"}}, "pch": {{"pacific", "coast", "highway"}, {"pacific", "coast"}},
	"mopac": {{"missouri", "pacific"}}, "bqe": {{"brooklyn", "queens", "expressway"}}, "lie": {{"long", "island", "expressway"}},
}

// Places people shorten.
var placeAliases = map[string][][]string{
	"nyc": {{"new", "york"}, {"manhattan"}, {"brooklyn"}, {"queens"}, {"bronx"}, {"staten", "island"}, {"harlem"}}, "la": {{"los", "angeles"}}, "sf": {{"san", "francisco"}}, "dc": {{"washington"}}, "philly": {{"philadelphia"}},
	"vegas": {{"las", "vegas"}}, "nola": {{"new", "orleans"}}, "chi": {{"chicago"}}, "atl": {{"atlanta"}}, "slc": {{"salt", "lake", "city"}}, "kc": {{"kansas", "city"}},
	"okc": {{"oklahoma", "city"}}, "stl": {{"saint", "louis"}}, "pgh": {{"pittsburgh"}}, "hollywood": {{"hollywood"}, {"los", "angeles"}},
}

// roadPrefixes are words that make a number into a road.
var roadPrefixes = map[string]string{"i": "interstate", "interstate": "interstate", "us": "us", "usa": "us", "hwy": "highway", "highway": "highway", "route": "highway",
	"rte": "highway", "rt": "highway", "sr": "highway", "state": "highway", "cr": "county", "county": "county", "fm": "fm", "rr": "fm"}

const (
	termCore uint8 = iota
	termType
	termDirection
	termTitle
)

func init() {
	for _, table := range []map[string][][]string{nameAliases, placeAliases} {
		for _, list := range table {
			for _, words := range list {
				for i := range words {
					words[i] = Stem(words[i])
				}
			}
		}
	}
}

var wordForms, wordClass = func() (map[string][]string, map[string]uint8) {
	forms, class := map[string][]string{}, map[string]uint8{}
	add := func(groups []string, c uint8) {
		for _, g := range groups {
			f := strings.Fields(g)
			for i := range f {
				f[i] = Stem(f[i])
			}
			for _, a := range f {
				if _, set := class[a]; !set {
					class[a] = c
				}
				for _, b := range f {
					if !slices.Contains(forms[a], b) {
						forms[a] = append(forms[a], b)
					}
				}
			}
		}
	}
	add(streetTypeGroups, termType)
	add(directionGroups, termDirection)
	add(titleGroups, termTitle)
	return forms, class
}()

var ordinalWords = []string{"", "first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth", "tenth", "eleventh", "twelfth",
	"thirteenth", "fourteenth", "fifteenth", "sixteenth", "seventeenth", "eighteenth", "nineteenth", "twentieth"}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

var ordinalRE = regexp.MustCompile(`^([0-9]+)(st|nd|rd|th)$`)

// numberForms lists the other ways to write a numbered street.
func numberForms(w string) []string {
	if m := ordinalRE.FindStringSubmatch(w); m != nil {
		n, _ := strconv.Atoi(m[1])
		out := []string{m[1]}
		if n > 0 && n < len(ordinalWords) {
			out = append(out, ordinalWords[n])
		}
		return out
	}
	if n, err := strconv.Atoi(w); err == nil && n > 0 && n < 1000 {
		out := []string{ordinal(n)}
		if n < len(ordinalWords) {
			out = append(out, ordinalWords[n])
		}
		return out
	}
	if i := slices.Index(ordinalWords, w); i > 0 {
		return []string{ordinal(i)}
	}
	return nil
}

type mapWord struct {
	text string
	seg  int // which comma-separated part it came from
}

// mapQuery is a map search broken into what it asks for.
type mapQuery struct {
	raw            string
	house          string // not on the map, but worth saying so
	unit           string
	zip            string
	state          *usState
	ambiguousState bool
	stateAs        []string  // the state's name, which can also be a place: "New York"
	words          []mapWord // what the map can answer
	cross          int       // index in words where a second street begins, or -1
	crossSur       bool      // written with "&", so certainly two streets
	all            []string  // every word, for matching names of landmarks
	rawWords       []string  // as typed, for recognizing a state's name
}

var (
	houseRE = regexp.MustCompile(`^[0-9]+[a-z]?(-[0-9]+[a-z]?)?$`)
	numRE   = regexp.MustCompile(`^[0-9]+$`)
	zipRE   = regexp.MustCompile(`^[0-9]{5}(-[0-9]{4})?$`)
	fracRE  = regexp.MustCompile(`^[0-9]+/[0-9]+$`)
)

var unitWords = map[string]bool{"apt": true, "apartment": true, "unit": true, "suite": true, "ste": true, "rm": true, "room": true, "floor": true, "flr": true, "fl": true, "bldg": true, "building": true, "lot": true, "dept": true, "#": true}

// ambiguousStates also read as parts of a street name, so they need more evidence.
var ambiguousStates = map[string]bool{"ct": true, "ne": true, "la": true, "pa": true, "mt": true, "pr": true, "de": true, "al": true, "me": true, "in": true, "hi": true, "oh": true, "id": true, "ok": true}

func isStreetType(w string) bool {
	return wordClass[Stem(w)] == termType && len(wordForms[Stem(w)]) > 0
}

// Strong road cues only. Words like Square, Hill and Bridge are common
// in names of landmarks too. wordForms puts the full form first.
func roadSuffix(word string) bool {
	if forms := wordForms[word]; len(forms) > 0 {
		switch forms[0] {
		case "street", "avenue", "road", "drive", "lane", "boulevard", "highway", "parkway", "freeway", "expressway", "turnpike":
			return true
		}
	}
	return false
}

func isRoadPrefix(w string) bool { _, ok := roadPrefixes[w]; return ok }

// parseMapQuery separates the parts of what was typed.
func parseMapQuery(raw string) *mapQuery {
	if len(raw) > 300 {
		raw = raw[:300]
	}
	q := &mapQuery{raw: raw, cross: -1}
	type piece struct {
		text  string
		seg   int
		upper bool
	}
	var p []piece
	clean := strings.NewReplacer("&", " & ", "@", " @ ", ";", ",", "\n", ",", " + ", " & ")
	for seg, part := range strings.Split(clean.Replace(raw), ",") {
		for _, f := range strings.Fields(part) {
			orig := strings.Trim(f, `."'“”()[]:`)
			if orig == "" {
				continue
			}
			t := strings.ReplaceAll(Fold(orig), ".", "")
			if t != "" {
				p = append(p, piece{t, seg, orig == strings.ToUpper(orig)})
			}
		}
	}
	for _, x := range p { // every word, for names that contain numbers or states
		if zipRE.MatchString(x.text) || x.text == "&" || x.text == "@" {
			continue
		}
		for _, t := range Tokenize(x.text) {
			if !t.Extra {
				q.all = append(q.all, t.Text)
			}
		}
	}
	for _, x := range p {
		q.rawWords = append(q.rawWords, x.text)
	}
	has := func(i int, words ...string) bool { return i >= 0 && i < len(p) && slices.Contains(words, p[i].text) }
	// "corner of", "intersection of"
	if len(p) > 2 && (has(0, "corner", "intersection") && has(1, "of")) {
		p = p[2:]
	}
	// Country.
	if n := len(p); n > 2 && has(n-2, "united") && has(n-1, "states") {
		p = p[:n-2]
	} else if n > 1 && has(n-1, "usa") || n > 2 && has(n-1, "us") && p[n-1].seg != p[n-2].seg {
		p = p[:n-1]
	}
	// ZIP code.
	if n := len(p); n > 1 && zipRE.MatchString(p[n-1].text) && !isRoadPrefix(p[n-2].text) {
		q.zip = p[n-1].text
		p = p[:n-1]
	}
	// State, by name or code, when something else remains.
	if n := len(p); n > 2 {
		if s := stateByName[p[n-3].text+" "+p[n-2].text+" "+p[n-1].text]; s != nil {
			q.state, p = s, p[:n-3]
		}
	}
	if n := len(p); q.state == nil && n > 2 {
		if s := stateByName[p[n-2].text+" "+p[n-1].text]; s != nil {
			q.state = s
			q.stateAs = []string{Stem(p[n-2].text), Stem(p[n-1].text)}
			p = p[:n-2]
		}
	}
	if n := len(p); q.state == nil && n > 1 {
		last, prev := p[n-1], p[n-2]
		if s := stateByName[last.text]; s != nil {
			q.state, q.stateAs = s, []string{Stem(last.text)}
			p = p[:n-1]
		} else if s := stateByCode[last.text]; s != nil {
			apart := last.seg != prev.seg
			afterStreet := isStreetType(prev.text) || wordClass[Stem(prev.text)] == termDirection
			if _, isCity := placeAliases[last.text]; isCity && afterStreet && !apart {
				// "Figueroa St LA": the city
			} else if !ambiguousStates[last.text] || apart || last.upper && !isStreetType(last.text) || afterStreet || last.text == "la" {
				q.state = s
				q.ambiguousState = ambiguousStates[last.text]
				if last.text == "la" { // could still be Los Angeles
					q.stateAs = []string{"la"}
				}
				p = p[:n-1]
			}
		}
	}
	// "near me" adds nothing the map's position doesn't already say.
	if n := len(p); n > 2 && has(n-2, "near", "around") && has(n-1, "me", "here") {
		p = p[:n-2]
	}
	// Apartment and suite numbers, and PO boxes.
	for i := 0; i < len(p); {
		t := p[i].text
		switch {
		case strings.HasPrefix(t, "#") && len(p) > 1:
			if t == "#" && i+1 < len(p) {
				q.unit = p[i+1].text
				p = slices.Delete(p, i, i+2)
			} else {
				q.unit = t[1:]
				p = slices.Delete(p, i, i+1)
			}
		case unitWords[t] && i+1 < len(p) && len(p) > 2 && len(p[i+1].text) <= 5 && (numRE.MatchString(strings.TrimRight(p[i+1].text, "abcdefgh")) || len(p[i+1].text) == 1):
			q.unit = p[i+1].text
			p = slices.Delete(p, i, i+2)
		case (t == "po" || t == "pob") && has(i+1, "box") && i+2 < len(p):
			q.unit = "PO Box " + p[i+2].text
			p = slices.Delete(p, i, i+3)
		default:
			i++
		}
	}
	// House numbers begin a part of the address.
	for i := 0; i < len(p); i++ {
		if i > 0 && p[i-1].seg == p[i].seg && !has(i-1, "&", "@", "and", "at") {
			continue
		}
		t := p[i].text
		if !houseRE.MatchString(t) || i+1 >= len(p) || p[i+1].seg != p[i].seg || has(i+1, "&", "@", "and", "at") {
			continue
		}
		next := p[i+1].text
		if isStreetType(next) && numRE.MatchString(t) { // "42 St" is 42nd Street, but "12 St Charles Ave" is an address
			another := false
			for j := i + 2; j < len(p) && p[j].seg == p[i].seg; j++ {
				another = another || isStreetType(p[j].text)
			}
			if !another {
				continue
			}
		}
		q.house = t
		p = slices.Delete(p, i, i+1)
		if i < len(p) && fracRE.MatchString(p[i].text) {
			p = slices.Delete(p, i, i+1)
		}
		i--
	}
	// "Hauptstrasse 12": a number after the street.
	if n := len(p); n > 1 && q.house == "" && numRE.MatchString(p[n-1].text) && !isRoadPrefix(p[n-2].text) && !(isStreetType(p[n-2].text) && n == 2) && !has(n-2, "avenue", "ave", "road", "rd", "street", "st", "&", "@") {
		q.house = p[n-1].text
		p = p[:n-1]
	}
	// Words and street crossings.
	seg := -1
	for i, x := range p {
		if x.text == "in" || x.text == "near" || x.text == "around" {
			if i > 0 && i+1 < len(p) { // "main st in denver": what follows is a place
				p[i+1].seg += 1000
				for j := i + 2; j < len(p); j++ {
					p[j].seg += 1000
				}
				continue
			}
		}
		if x.text == "&" || x.text == "@" {
			if len(q.words) > 0 && i+1 < len(p) {
				q.cross, q.crossSur = len(q.words), true
			}
			continue
		}
		if (x.text == "and" || x.text == "at") && q.cross < 0 && len(q.words) > 0 && i+1 < len(p) {
			q.cross = len(q.words)
			continue
		}
		seg = x.seg
		for _, t := range Tokenize(x.text) {
			if !t.Extra {
				q.words = append(q.words, mapWord{t.Text, seg})
			}
		}
	}
	return q
}

// describe is what the search understood, for the person to check.
type MapUnderstood struct {
	House string `json:"house,omitempty"`
	Unit  string `json:"unit,omitempty"`
	Zip   string `json:"zip,omitempty"`
	State string `json:"state,omitempty"`
	Place string `json:"place,omitempty"`
}

// ExactMapPins keeps only named results suitable for automatic placement.
// Interactive search also suggests partial and similar names (for example,
// Denver Street for Denver). A saved destination must match the whole name.
func ExactMapPins(raw string, pins []MapPin) []MapPin {
	q := parseMapQuery(raw)
	name := strings.Join(q.rawWords, " ")
	for _, suffix := range []string{" united states", " usa", " us"} {
		name = strings.TrimSuffix(name, suffix)
	}
	if q.state != nil {
		name = strings.TrimSuffix(strings.TrimSuffix(name, " "+q.state.code), " "+q.state.name)
	}
	var exact []MapPin
	for _, pin := range pins {
		if q.state != nil && !q.state.has(pin.Lat, pin.Lon) {
			continue
		}
		title := strings.Join(parseMapQuery(pin.Title).rawWords, " ")
		if name == title {
			exact = append(exact, pin)
		} else if town, ok := strings.CutPrefix(name, title+" "); ok {
			for _, near := range strings.Split(pin.Near, ",") {
				if Fold(strings.TrimSpace(near)) == town {
					exact = append(exact, pin)
					break
				}
			}
		}
	}
	return exact
}
