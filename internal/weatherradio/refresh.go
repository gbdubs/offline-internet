package weatherradio

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	stationURL = "https://www.weather.gov/source/nwr/JS/ccl-data.js"
	countyURL  = "https://www.weather.gov/source/nwr/JS/CCL.js"
	sameURL    = "https://www.weather.gov/source/nwr/SameCode.txt"
)

var (
	codePattern    = regexp.MustCompile(`^[0-9]{6}$`)
	callPattern    = regexp.MustCompile(`^[A-Z][A-Z0-9]+$`)
	statePattern   = regexp.MustCompile(`^[A-Z]{2}$`)
	channelPattern = regexp.MustCompile(`^162\.(400|425|450|475|500|525|550)$`)
	countyField    = regexp.MustCompile(`^(ST|STATE|COUNTY|SAME|SITENAME|SITESTATE|FREQ|CALLSIGN|REMARKS)\[([0-9]+)\] = (".*");$`)
)

type sourceStation struct {
	Name      string `json:"sitename"`
	State     string `json:"sitestate"`
	Frequency string `json:"freq"`
	Latitude  string `json:"lat"`
	Longitude string `json:"lon"`
	Callsign  string
	Counties  []sourceCounty
}

type sourceCounty struct {
	Same, County, State, ST, Remarks string
}

func parseStations(src []byte) ([]sourceStation, error) {
	if !utf8.Valid(src) {
		return nil, fmt.Errorf("station data is not UTF-8")
	}
	js := strings.TrimSpace(string(src))
	payload, ok := strings.CutPrefix(js, "var cclData =")
	if !ok || !strings.HasSuffix(payload, ";") {
		return nil, fmt.Errorf("expected var cclData = [JSON];")
	}
	var stations []sourceStation
	if err := json.Unmarshal([]byte(strings.TrimSuffix(payload, ";")), &stations); err != nil {
		return nil, err
	}
	if len(stations) == 0 {
		return nil, fmt.Errorf("empty station list")
	}
	return stations, nil
}

type stateListing struct {
	code, county, state, stateName, callsign, name, siteState, frequency, note string
}

// The state pages use CCL.js, a parallel set of arrays populated by literal
// assignments. Compare the fields Ark uses without executing the script.
func compareStateListings(src []byte, stations []sourceStation) error {
	if !utf8.Valid(src) {
		return fmt.Errorf("state listings are not UTF-8")
	}
	rows := map[int]map[string]string{}
	for line := range strings.SplitSeq(string(src), "\n") {
		match := countyField.FindStringSubmatch(strings.TrimSpace(line))
		if match == nil {
			continue
		}
		index, err := strconv.Atoi(match[2])
		if err != nil {
			return err
		}
		var value string
		if err := json.Unmarshal([]byte(match[3]), &value); err != nil {
			return fmt.Errorf("state listing %s[%d]: %w", match[1], index, err)
		}
		if rows[index] == nil {
			rows[index] = map[string]string{}
		}
		if _, exists := rows[index][match[1]]; exists {
			return fmt.Errorf("duplicate state listing field %s[%d]", match[1], index)
		}
		rows[index][match[1]] = strings.TrimSpace(value)
	}
	counts := map[stateListing]int{}
	for i, row := range rows {
		if len(row) != 9 {
			return fmt.Errorf("incomplete state listing at index %d", i)
		}
		key := stateListing{row["SAME"], row["COUNTY"], row["ST"], row["STATE"], row["CALLSIGN"], row["SITENAME"], row["SITESTATE"], row["FREQ"], row["REMARKS"]}
		counts[key]++
	}
	for _, s := range stations {
		for _, c := range s.Counties {
			key := stateListing{c.Same, strings.TrimSpace(c.County), c.ST, strings.TrimSpace(c.State), s.Callsign, strings.TrimSpace(s.Name), s.State, s.Frequency, strings.TrimSpace(c.Remarks)}
			if counts[key] == 0 {
				return fmt.Errorf("station data and state listings disagree for %s / %q", c.Same, s.Callsign)
			}
			counts[key]--
		}
	}
	for key, n := range counts {
		if n > 0 {
			return fmt.Errorf("state listings contain extra rows for %s / %q", key.code, key.callsign)
		}
	}
	return nil
}

func mergeDirectory(stations []sourceStation, codes []byte) (directory, error) {
	d := directory{States: map[string]string{}, Stations: map[string]station{}}
	areas := map[string]*area{}
	seenNoCoverage := false
	for _, s := range stations {
		s.Name = strings.TrimSpace(s.Name)
		noCoverage := s.Callsign == ""
		if noCoverage {
			if seenNoCoverage || !strings.EqualFold(strings.Join(strings.Fields(strings.Trim(s.Name, "-")), " "), "No NWR Coverage") || s.Frequency != "" || s.State != "" {
				return d, fmt.Errorf("unexpected blank callsign record %q", s.Name)
			}
			seenNoCoverage = true
		} else {
			if _, exists := d.Stations[s.Callsign]; exists || !callPattern.MatchString(s.Callsign) || s.Name == "" || !statePattern.MatchString(s.State) || !channelPattern.MatchString(s.Frequency) {
				return d, fmt.Errorf("invalid or duplicate transmitter %q", s.Callsign)
			}
			entry := station{Name: s.Name, State: s.State, Frequency: s.Frequency}
			if lat, a := strconv.ParseFloat(s.Latitude, 64); a == nil {
				lon, b := strconv.ParseFloat(s.Longitude, 64)
				if b == nil && math.Abs(lat) <= 90 && math.Abs(lon) <= 180 && (lat != 0 || lon != 0) {
					entry.Point = &[2]float64{lat, lon}
				}
			}
			d.Stations[s.Callsign] = entry
		}
		if len(s.Counties) == 0 {
			return d, fmt.Errorf("no county records for %q", s.Callsign)
		}
		codesSeen := map[string]bool{}
		for _, c := range s.Counties {
			name, stateName := strings.TrimSpace(c.County), strings.TrimSpace(c.State)
			if !codePattern.MatchString(c.Same) || !statePattern.MatchString(c.ST) || name == "" || stateName == "" || codesSeen[c.Same] {
				return d, fmt.Errorf("invalid or duplicate county record %q for %q", c.Same, s.Callsign)
			}
			codesSeen[c.Same] = true
			if previous := d.States[c.ST]; previous != "" && previous != stateName {
				return d, fmt.Errorf("conflicting names for %s", c.ST)
			}
			d.States[c.ST] = stateName
			whole := "0" + c.Same[1:]
			a := areas[whole]
			if a == nil {
				a = &area{Code: whole, Name: name, State: c.ST}
				areas[whole] = a
			}
			if a.State != c.ST || a.Name != name || (noCoverage && (c.Same != whole || len(a.Listings) > 0)) || (!noCoverage && a.NoCoverage) {
				return d, fmt.Errorf("conflicting coverage or locality for %s", whole)
			}
			if noCoverage {
				a.NoCoverage = true
				continue
			}
			l := listing{Callsign: s.Callsign, Note: strings.TrimSpace(c.Remarks)}
			if c.Same != whole {
				l.Partial = c.Same
			}
			a.Listings = append(a.Listings, l)
		}
	}
	for call, s := range d.Stations {
		if d.States[s.State] == "" {
			return d, fmt.Errorf("unknown transmitter state %q for %s", s.State, call)
		}
	}

	if !utf8.Valid(codes) {
		return d, fmt.Errorf("SAME text file is not UTF-8")
	}
	reader := csv.NewReader(bytes.NewReader(codes))
	reader.FieldsPerRecord = 3
	seen := map[string]bool{}
	for {
		fields, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return d, err
		}
		code, name, state := fields[0], strings.TrimSpace(fields[1]), strings.TrimSpace(fields[2])
		if !codePattern.MatchString(code) || name == "" || d.States[state] == "" || seen[code] {
			return d, fmt.Errorf("invalid or duplicate SAME cross-reference %q", code)
		}
		seen[code] = true
		if a := areas[code]; a != nil {
			if a.State != state {
				return d, fmt.Errorf("state mismatch in SAME cross-reference for %s", code)
			}
			d.sameMatches++
			if a.Name != name {
				a.Alias = name
			}
		} else {
			if code[0] != '0' {
				return d, fmt.Errorf("SAME cross-reference lists partial code %s without matching station data", code)
			}
			areas[code] = &area{Code: code, Name: name, State: state}
		}
	}
	if len(seen) == 0 {
		return d, fmt.Errorf("empty SAME cross-reference")
	}
	for _, a := range areas {
		slices.SortFunc(a.Listings, func(x, y listing) int {
			if x.Partial != y.Partial {
				return strings.Compare(x.Partial, y.Partial)
			}
			return strings.Compare(x.Callsign, y.Callsign)
		})
		d.Areas = append(d.Areas, *a)
	}
	slices.SortFunc(d.Areas, func(a, b area) int { return strings.Compare(a.Code, b.Code) })
	return d, nil
}

// Refresh replaces the bundled file only after validating all three NWS inputs.
func Refresh(ctx context.Context, out string) error {
	client := &http.Client{Timeout: 45 * time.Second}
	stationData, modified, err := download(ctx, client, stationURL)
	if err != nil {
		return err
	}
	stateData, _, err := download(ctx, client, countyURL)
	if err != nil {
		return err
	}
	codes, _, err := download(ctx, client, sameURL)
	if err != nil {
		return err
	}
	return refreshSnapshot(out, stationData, stateData, codes, time.Now().UTC(), modified)
}

func download(ctx context.Context, client *http.Client, url string) ([]byte, time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, time.Time{}, fmt.Errorf("%s: HTTP %s", url, resp.Status)
	}
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("%s: %w", url, err)
	}
	if len(data) > limit {
		return nil, time.Time{}, fmt.Errorf("%s: exceeds %d bytes", url, limit)
	}
	modified, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	return data, modified, nil
}

func refreshSnapshot(out string, stationData, stateData, codes []byte, retrieved, modified time.Time) error {
	stations, err := parseStations(stationData)
	if err != nil {
		return fmt.Errorf("station data: %w", err)
	}
	d, err := mergeDirectory(stations, codes)
	if err != nil {
		return err
	}
	if err := compareStateListings(stateData, stations); err != nil {
		return err
	}
	// Catch valid-looking but incomplete national downloads before replacement.
	if len(d.Stations) < 900 || len(d.Areas) < 3000 || len(d.States) < 57 {
		return fmt.Errorf("incomplete US directory (%d transmitters, %d areas, %d jurisdictions)", len(d.Stations), len(d.Areas), len(d.States))
	}
	if d.sameMatches < 3000 {
		return fmt.Errorf("incomplete national SAME cross-reference (%d matched codes)", d.sameMatches)
	}
	if modified.IsZero() || modified.After(retrieved) {
		return fmt.Errorf("missing or invalid station data Last-Modified date")
	}
	d.Retrieved = retrieved.Format(time.DateOnly)
	d.SourceDate = modified.UTC().Format(time.DateOnly)
	file, err := os.CreateTemp(filepath.Dir(out), ".weather-radio-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(d)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Chmod(file.Name(), 0644); err != nil {
		return err
	}
	return os.Rename(file.Name(), out)
}
