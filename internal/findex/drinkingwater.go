package findex

import (
	"cmp"
	"encoding/binary"
	"slices"
	"strings"

	"github.com/gbdubs/offline-internet/internal/places"
)

// The base map usually drops these tags. Honor exclusions when a tile carries
// them, even for the descriptive fallback in a broad water search.
func tileWaterAllowed(tags []byte, keys [][]byte, value func(int) string, count int) bool {
	for len(tags) > 0 {
		k, n := binary.Uvarint(tags)
		if n <= 0 {
			return false
		}
		v, m := binary.Uvarint(tags[n:])
		if m <= 0 || k >= uint64(len(keys)) || v >= uint64(count) {
			return false
		}
		tags = tags[n+m:]
		switch string(keys[k]) {
		case "drinking_water":
			if value(int(v)) != "yes" {
				return false
			}
		case "access", "foot", "drinking_water:access":
			switch value(int(v)) {
			case "", "yes", "public", "designated", "permissive":
			default:
				return false
			}
		case "access:conditional", "foot:conditional", "drinking_water:conditional":
			return false
		}
	}
	return true
}

var drinkingWaterPhrases = []struct {
	words       []string
	bottlesOnly bool
}{
	{strings.Fields("drinking water"), false},
	{strings.Fields("potable water"), false},
	{strings.Fields("drinking fountain"), false},
	{strings.Fields("water fountain"), false},
	{strings.Fields("water refill"), false},
	{strings.Fields("refill water"), false},
	{strings.Fields("bottle refill"), true},
	{strings.Fields("bottle filler"), true},
}

func drinkingWaterQuery(q *mapQuery) (location []string, bottlesOnly, ok bool) {
	words := wordsOf(q.words)
	for len(words) > 0 && fillerWords[words[0]] {
		words = words[1:]
	}
	for _, phrase := range drinkingWaterPhrases {
		n := len(phrase.words)
		if len(words) >= n && slices.EqualFunc(words[:n], phrase.words, func(word, plain string) bool {
			return word == Stem(plain)
		}) {
			return words[n:], phrase.bottlesOnly, true
		}
	}
	return nil, false, false
}

func (ms *mapSearch) searchDrinkingWater(resp *MapResponse, set *archiveIndex, streets []*mapShard, location []string, bottlesOnly bool, limit int) {
	if set == nil {
		resp.DrinkingWater = "install"
		return
	}
	var mapIndex *mapShard
	if len(streets) > 0 {
		mapIndex = streets[0]
	}
	center, ok := ms.nearbyCenter(streets, location, 8)
	if !ok || ms.q.state != nil && !ms.q.state.has(center[0], center[1]) {
		resp.DrinkingWater = "location"
		return
	}
	wanted := map[uint8]bool{
		featureByLabel(places.DrinkingWater): !bottlesOnly,
		featureByLabel(places.BottleFiller):  true,
	}
	hits := placesNear([]*archiveIndex{set}, center[0], center[1], 40, wanted)
	hits = slices.DeleteFunc(hits, func(h placeHit) bool {
		return h.water == nil || ms.q.state != nil && !ms.q.state.has(h.lat, h.lon)
	})
	slices.SortFunc(hits, func(a, b placeHit) int {
		return cmp.Or(cmp.Compare(a.km, b.km), strings.Compare(a.name, b.name), cmp.Compare(a.lat, b.lat), cmp.Compare(a.lon, b.lon))
	})
	resp.Total = len(hits)
	resp.DrinkingWater = "empty"
	for _, h := range hits[:min(limit, len(hits))] {
		near := ""
		if mapIndex != nil {
			x, y := unitsOf(h.lat, h.lon)
			n, t := mapIndex.pl.nearest(x, y)
			near = mapIndex.pl.label(n, t, h.name)
		}
		resp.Pins = append(resp.Pins, MapPin{
			Title: h.name, Kind: "feature", Type: featureTypes[h.kind].label, Lat: h.lat, Lon: h.lon,
			score: nearbyCategoryScore - 3*h.km,
			Zoom:  15, Near: near, Link: mapLink(ms.book, h.lat, h.lon, 15), Source: h.source, Water: h.water,
		})
		resp.DrinkingWater = "results"
	}
}
