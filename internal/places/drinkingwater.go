package places

import (
	"bytes"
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
	"time"
)

const (
	DrinkingWaterSet = "places-drinking-water"
	DrinkingWater    = "Drinking water"
	BottleFiller     = "Bottle filler"
)

// WaterDetails describe mapped water sources. Date is the date of the source snapshot.
type WaterDetails struct {
	Date       string `json:"date,omitempty"`
	Access     string `json:"access,omitempty"`
	Bottle     string `json:"bottle,omitempty"`
	Seasonal   string `json:"seasonal,omitempty"`
	Fee        string `json:"fee,omitempty"`
	Hours      string `json:"hours,omitempty"`
	Wheelchair string `json:"wheelchair,omitempty"`
	Note       string `json:"note,omitempty"`
}

const waterEndpoint = "https://maps.mail.ru/osm/tools/overpass/api/interpreter"

// The restroom regions, extended to cover northern Maine, the Northwestern
// Hawaiian Islands and both sides of the antimeridian in the Aleutians.
// Overpass intersects each box with the US administrative area.
var waterRegions = []string{
	usRegions[0], "37,-125,49.5,-114", usRegions[2], usRegions[3], usRegions[4],
	"37,-87,44,-76", usRegions[6], "18,-180,32,-154",
	"37,-114,49.5,-104", "37,-76,43,-66", "44,-87,49.5,-76",
	"43,-76,49.5,-66", "51,172,55,180",
}

type waterRegion struct {
	OSM struct {
		Snapshot time.Time `json:"timestamp_osm_base"`
		Areas    time.Time `json:"timestamp_areas_base"`
	} `json:"osm3s"`
	Remark   string       `json:"remark"`
	Elements []osmElement `json:"elements"`
}

func readWaterRegion(r io.Reader) (waterRegion, error) {
	var region waterRegion
	dec := json.NewDecoder(r)
	if err := dec.Decode(&region); err != nil {
		return region, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return region, errors.New("invalid data after the Overpass response")
	}
	if region.Remark != "" {
		return region, fmt.Errorf("Overpass: %s", region.Remark)
	}
	n := len(region.Elements) - 1
	if region.OSM.Snapshot.IsZero() || region.OSM.Areas.IsZero() || n < 0 ||
		region.Elements[n].Type != "count" || region.Elements[n].Tags["total"] != strconv.Itoa(n) {
		return region, errors.New("Overpass response is missing its snapshot or final count")
	}
	region.Elements = region.Elements[:n]
	for _, e := range region.Elements {
		if e.ID <= 0 || (e.Type != "node" && e.Type != "way" && e.Type != "relation") || len(e.Tags) == 0 {
			return region, errors.New("Overpass response contains an incomplete object")
		}
	}
	return region, nil
}

func (d *distiller) waterRegion(i int, box string) (waterRegion, error) {
	path := filepath.Join(d.cache, fmt.Sprintf("osm-drinking-water-%d.json", i))
	var previous waterRegion
	if f, err := os.Open(path); err == nil {
		previous, err = readWaterRegion(f)
		f.Close()
		if err == nil {
			if fi, err := os.Stat(path); err == nil && time.Since(fi.ModTime()) < 30*24*time.Hour && os.Getenv("ARK_REFRESH_DRINKING_WATER") != "1" {
				return previous, nil
			}
		} else {
			log.Printf("places: ignoring drinking-water cache for region %d: %v", i, err)
			previous = waterRegion{}
		}
	}
	q := fmt.Sprintf(`[out:json][timeout:120];area["ISO3166-1"="US"][admin_level=2]->.us;(nwr["amenity"="drinking_water"](%[1]s);nwr["drinking_water"="yes"](%[1]s);)->.candidates;nwr.candidates(area.us);out center;out count;`, box)
	raw, err := d.fetchWaterRegion(q)
	if err != nil && d.ctx.Err() == nil {
		log.Printf("places: retrying drinking-water region %d (%s): %v", i, box, err)
		// Filtering while selecting candidates is faster on some regions.
		q = fmt.Sprintf(`[out:json][timeout:150];area["ISO3166-1"="US"][admin_level=2]->.us;(nwr["amenity"="drinking_water"](area.us)(%[1]s);nwr["drinking_water"="yes"](area.us)(%[1]s););out center;out count;`, box)
		raw, err = d.fetchWaterRegion(q)
	}
	if err != nil {
		return waterRegion{}, err
	}
	next, err := readWaterRegion(bytes.NewReader(raw))
	if err != nil {
		return waterRegion{}, err
	}
	if err := checkWaterCounts(i, previous, next); err != nil {
		return waterRegion{}, err
	}
	return next, writeAtomic(path, raw)
}

func (d *distiller) fetchWaterRegion(q string) ([]byte, error) {
	timer := time.NewTimer(max(0, 20*time.Second-time.Since(d.lastOSM)))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-d.ctx.Done():
		return nil, d.ctx.Err()
	}
	ctx, cancel := context.WithTimeout(d.ctx, 190*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", waterEndpoint+"?"+url.Values{"data": {q}}.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := d.http.Do(req)
	d.lastOSM = time.Now()
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Overpass: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

func checkWaterCounts(i int, previous, next waterRegion) error {
	// The antimeridian sliver may legitimately have no mapped drinking water.
	if i != len(waterRegions)-1 && len(next.Elements) == 0 {
		return errors.New("unexpected empty region")
	}
	if previous.OSM.Snapshot.After(next.OSM.Snapshot) || previous.OSM.Areas.After(next.OSM.Areas) {
		return errors.New("Overpass snapshot went backwards")
	}
	if previous.OSM.Snapshot.IsZero() {
		return nil
	}
	count := func(r waterRegion) int {
		n := 0
		for _, e := range r.Elements {
			if _, ok := drinkingWaterPoint(e, ""); ok {
				n++
			}
		}
		return n
	}
	for _, v := range []struct {
		label         string
		before, after int
	}{
		{"OSM objects", len(previous.Elements), len(next.Elements)},
		{"eligible drinking points", count(previous), count(next)},
	} {
		if err := unusualWaterCount(v.label, v.before, v.after); err != nil {
			return err
		}
	}
	return nil
}

func unusualWaterCount(label string, before, after int) error {
	if after*4 < before*3 || after > before+max(10, before/2) {
		return fmt.Errorf("suspicious count change in %s: %d to %d; inspect the source before refreshing", label, before, after)
	}
	return nil
}

func checkPublishedWater(path string, count int) error {
	before := 0
	_, err := Read(path, func(Point) { before++ })
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading last good drinking-water set: %w", err)
	}
	return unusualWaterCount("the published set", before, count)
}

func collectDrinkingWater(load func(int, string) (waterRegion, error)) ([]Point, error) {
	type object struct {
		kind string
		id   int64
	}
	byID := map[object]Point{}
	var failures error
	for i, box := range waterRegions {
		r, err := load(i, box)
		if err == nil {
			err = checkWaterCounts(i, waterRegion{}, r)
		}
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("region %d (%s): %w", i, box, err))
			continue
		}
		date := r.OSM.Snapshot.Format(time.DateOnly)
		for _, e := range r.Elements {
			id := object{e.Type, e.ID}
			p, ok := drinkingWaterPoint(e, date)
			old, seen := byID[id]
			// A conflicting exclusion wins across overlapping snapshots.
			if !ok || !seen || old.Water != nil && old.Water.Date < date {
				byID[id] = p
			}
		}
	}
	if failures != nil {
		return nil, failures
	}
	// A node and an area can mark the same point. Keep the more informative
	// record when their coordinates round to the same meter.
	byPosition := map[[2]int32]Point{}
	for _, p := range byID {
		if p.Water == nil {
			continue
		}
		k := [2]int32{int32(math.Round(p.Lat * 1e5)), int32(math.Round(p.Lon * 1e5))}
		old, ok := byPosition[k]
		if !ok || waterPreference(p) > waterPreference(old) {
			byPosition[k] = p
		}
	}
	out := make([]Point, 0, len(byPosition))
	for _, p := range byPosition {
		out = append(out, p)
	}
	return out, nil
}

func waterPreference(p Point) string {
	d := p.Water
	// Use the same tie-break order on every build.
	b, _ := json.Marshal(d)
	return fmt.Sprintf("%t%t%t%s%s%s", d.Bottle == "yes", d.Access == "public", p.Name != p.Type, d.Date, p.Name, b)
}

func (d *distiller) drinkingWater() ([]Point, error) {
	return collectDrinkingWater(d.waterRegion)
}

func drinkingWaterPoint(e osmElement, date string) (Point, bool) {
	t := e.Tags
	switch t["drinking_water"] {
	case "yes":
	case "":
		if t["amenity"] != "drinking_water" {
			return Point{}, false
		}
	default:
		return Point{}, false
	}
	for _, tag := range []string{"access:conditional", "foot:conditional", "drinking_water:conditional"} {
		if t[tag] != "" {
			return Point{}, false
		}
	}
	d := &WaterDetails{Date: date, Seasonal: clean(t["seasonal"]), Fee: clean(t["fee"]),
		Hours: clean(t["opening_hours"]), Wheelchair: clean(t["wheelchair"])}
	for _, tag := range []string{"access", "foot", "drinking_water:access"} {
		switch t[tag] {
		case "":
		case "yes", "public", "designated":
			if d.Access == "" {
				d.Access = "public"
			}
		case "permissive":
			d.Access = "permissive"
		default:
			return Point{}, false
		}
	}
	if t["disused"] == "yes" || t["abandoned"] == "yes" || t["opening_hours"] == "off" {
		return Point{}, false
	}
	lat, lon := e.Lat, e.Lon
	if e.Center != nil {
		lat, lon = e.Center.Lat, e.Center.Lon
	}
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 || lat == 0 && lon == 0 {
		return Point{}, false
	}
	kind := DrinkingWater
	switch t["bottle"] {
	case "no":
		d.Bottle = "no"
	case "yes":
		d.Bottle, kind = "yes", BottleFiller
	default:
		if t["drinking_water:refill"] == "yes" {
			d.Bottle, kind = "yes", BottleFiller
		}
	}
	name := clean(t["name"])
	if name == "" {
		name = kind
	}
	return Point{Name: name, Lat: lat, Lon: lon, Type: kind, Water: d}, true
}
