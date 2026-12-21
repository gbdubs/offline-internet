package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gbdubs/offline-internet/internal/doctext"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/routing"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

func (a *agentLibrary) mapBook() string {
	var best findex.ArchiveInfo
	for _, b := range a.s.indexArchives() {
		if b.Category == "maps" && (best.Book == "" || b.StreetZoom > best.StreetZoom) && a.s.Find.HasStreets(b.Book) {
			best = b
		}
	}
	return best.Book
}

func (a *agentLibrary) mapDatasets() (llm.Hit, error) {
	var sets []string
	for _, b := range a.s.indexArchives() {
		if b.Category == "places" || b.Category == "maps" {
			sets = append(sets, b.Item)
		}
	}
	tiles, err := routing.Installed(a.s.Lib.Path("routing"))
	if err != nil {
		return llm.Hit{}, err
	}
	counts := map[string]int{}
	for _, t := range tiles {
		counts[t.Layer]++
	}
	for layer, n := range counts {
		sets = append(sets, fmt.Sprintf("%s (%d routing tiles)", layer, n))
	}
	if len(sets) == 0 {
		return llm.Hit{}, errors.New("no map datasets installed. Check Get Content")
	}
	slices.Sort(sets)
	return llm.Hit{Title: "Installed map datasets", Source: "Ark", Link: "#/maps", Snippet: strings.Join(slices.Compact(sets), ", ")}, nil
}

func (a *agentLibrary) searchMap(ctx context.Context, args []byte) ([]llm.Hit, error) {
	var req struct{ Query string }
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, err
	}
	q := strings.TrimSpace(req.Query)
	if q == "" {
		hit, err := a.mapDatasets()
		if err != nil {
			return nil, err
		}
		return []llm.Hit{hit}, nil
	}
	opt := findex.MapOptions{Book: a.mapBook(), Limit: 10}
	resp := a.s.Find.SearchMap(ctx, q, opt)
	a.s.packPins(ctx, q, opt, resp)
	var hits []llm.Hit
	for _, p := range resp.Pins[:min(len(resp.Pins), 10)] {
		link := fmt.Sprintf("#/maps?lat=%.5f&lon=%.5f&zoom=%d&label=%s", p.Lat, p.Lon, p.Zoom, url.QueryEscape(p.Title))
		hits = append(hits, llm.Hit{Title: p.Title, Source: p.Source, Link: link, Snippet: fmt.Sprintf("%s %s %.5f,%.5f", p.Type, p.Near, p.Lat, p.Lon)})
	}
	if len(hits) == 0 {
		return nil, errors.New("no local map results. Check the location, installed map coverage and indexing")
	}
	return hits, ctx.Err()
}

// Resolve positions locally, whether the model supplies names or user-provided
// coordinates. Do not silently use a relaxed match for a route endpoint.
func (a *agentLibrary) locations(ctx context.Context, book string, names []string) ([]findex.MapPin, error) {
	if len(names) < 1 || len(names) > 100 {
		return nil, errors.New("provide 1 to 100 locations")
	}
	var pins []findex.MapPin
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name = strings.TrimSpace(name)
		if name == "" || len(name) > 200 {
			return nil, errors.New("provide a place name up to 200 bytes")
		}
		if coords, err := positions(strings.ReplaceAll(name, ", ", ",")); err == nil && len(coords) == 1 {
			pins = append(pins, findex.MapPin{Title: name, Lat: coords[0][0], Lon: coords[0][1], Source: "Coordinates"})
			continue
		}
		opt := findex.MapOptions{Book: book, Limit: 5}
		r := a.s.Find.SearchMap(ctx, name, opt)
		var exact []findex.MapPin
		if r.Relaxed == "" {
			exact = findex.ExactMapPins(name, r.Pins)
		}
		if len(exact) == 0 {
			var pack findex.MapResponse
			a.s.packPins(ctx, name, opt, &pack)
			exact = findex.ExactMapPins(name, pack.Pins)
		}
		if len(exact) == 0 {
			return nil, llm.NeedsInput(fmt.Sprintf("I couldn’t locate %q reliably on the installed maps, so I didn’t save a map. Check offline coverage in Get Content or give me a more specific address or coordinates.", name))
		}
		p := exact[0]
		for _, other := range exact[1:] {
			if strings.EqualFold(other.Title, p.Title) && other.Kind == p.Kind && other.Near != p.Near {
				return nil, llm.NeedsInput(fmt.Sprintf("I found multiple matches for %q (%s and %s). Please specify a state, address or coordinates.", name, p.Near, other.Near))
			}
		}
		pins = append(pins, p)
	}
	return pins, nil
}

func shortTitle(s string) string {
	for len(s) > 200 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

func (a *agentLibrary) saveAgentMap(ctx context.Context, m userdata.Map) ([]llm.Hit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(m.Name) == "" {
		return nil, errors.New("provide a map name")
	}
	saved, err := a.profile.saved.SaveMap(m)
	if err != nil {
		return nil, err
	}
	return []llm.Hit{documentHit(saved.ID, saved.Name, saved.Note)}, nil
}

func (a *agentLibrary) createMap(ctx context.Context, args []byte) ([]llm.Hit, error) {
	var req struct {
		Name      string
		Locations []string
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, err
	}
	pins, err := a.locations(ctx, a.mapBook(), req.Locations)
	if err != nil {
		return nil, err
	}
	m := userdata.Map{MapInfo: userdata.MapInfo{Name: req.Name, Note: fmt.Sprintf("%d pins", len(pins))}}
	for _, p := range pins {
		m.Features = append(m.Features, userdata.Feature{Kind: "point", Title: shortTitle(p.Title), Note: strings.TrimSpace(p.Near + " " + p.Source), Points: [][2]float64{{p.Lat, p.Lon}}})
	}
	return a.saveAgentMap(ctx, m)
}

func (a *agentLibrary) mapRoute(ctx context.Context, args []byte) ([]llm.Hit, error) {
	var req struct {
		Name, Category, Mode string
		Stops                []string
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, err
	}
	if len(req.Stops) < 2 {
		return nil, errors.New("provide at least two stops in travel order")
	}
	if req.Mode == "" {
		req.Mode = "drive"
	}
	if req.Mode != "walk" && req.Mode != "drive" && req.Mode != "bike" {
		return nil, errors.New("choose drive, walk or bike")
	}
	book := a.mapBook()
	pins, err := a.locations(ctx, book, req.Stops)
	if err != nil {
		return nil, err
	}
	o := routing.Options{Mode: req.Mode, TownCenters: make(map[routing.Point]bool)}
	for _, p := range pins {
		point := routing.Point{p.Lat, p.Lon}
		o.Stops = append(o.Stops, point)
		if p.Kind == "place" && p.Type == "" {
			o.TownCenters[point] = true
		}
	}
	v := url.Values{"book": {book}}
	result, err := a.s.planRoute(ctx, a.profile, o, v)
	if book != "" && o.Mode != "bike" && routing.ExceedsDetail(err) {
		// Estimate the entire trip with the street map. Never splice
		// networks or retry around access restrictions or closures.
		o.Provider = "zim"
		result, err = a.s.planRoute(ctx, a.profile, o, v)
	}
	if err != nil {
		return nil, llm.NeedsInput(fmt.Sprintf("I couldn’t plan this trip offline (%s). Check street map and routing coverage or try a shorter stretch.", err))
	}
	track := userdata.Feature{Kind: "track", Mode: o.Mode, Waypoints: o.Stops, Title: shortTitle(req.Stops[0] + " to " + req.Stops[len(req.Stops)-1])}
	var warnings []string
	switch trip := result.(type) {
	case *routing.Result:
		track.Points, track.Meters, warnings = trip.Points, trip.Meters, trip.Warnings
	case *findex.RouteResult:
		if len(trip.Gaps) > 0 {
			return nil, llm.NeedsInput("I couldn’t find a continuous route in the offline map. Check coverage and closures.")
		}
		track.Points, track.Meters, warnings = trip.Points, trip.Meters, trip.Warnings
		if o.Provider == "zim" {
			warnings = append(warnings, "Trip exceeds detailed routing limits. Using a street map estimate.")
		}
	default:
		return nil, errors.New("no offline route")
	}
	m := userdata.Map{MapInfo: userdata.MapInfo{Name: req.Name}, Features: []userdata.Feature{track}}
	distance := func(km float64) string {
		if a.miles {
			return fmt.Sprintf("%.1f mi", km/1.609344)
		}
		return fmt.Sprintf("%.1f km", km)
	}
	reach := "2 km"
	if a.miles {
		reach = "about 1.24 mi"
	}
	m.Note = fmt.Sprintf("%s (%s). %s", track.Title, distance(track.Meters/1000), strings.Join(warnings, " "))
	if category := strings.TrimSpace(req.Category); category != "" {
		found, err := a.s.Find.PlacesAlong(ctx, track.Points, category)
		if err != nil {
			return nil, llm.NeedsInput("I couldn’t save a map with those stops. " + err.Error())
		}
		m.Note += fmt.Sprintf(" %d matches for %s within %s of the route in indexed Places datasets. Distances are straight-line offsets. Coverage may be incomplete. Check road access and opening hours.", len(found), category, reach)
		for _, p := range found {
			offset := fmt.Sprintf("%.0f m", p.Offset*1000)
			if a.miles {
				offset = fmt.Sprintf("%.0f ft", p.Offset*1000/0.3048)
			}
			note := fmt.Sprintf("%s from start, %s from route. %s", distance(p.Ahead), offset, p.Source)
			m.Features = append(m.Features, userdata.Feature{Kind: "point", Title: shortTitle(distance(p.Ahead) + " · " + p.Name), Note: note, Points: [][2]float64{{p.Lat, p.Lon}}})
		}
	}
	hits, err := a.saveAgentMap(ctx, m)
	if err == nil {
		hits[0].Notice = strings.Join(warnings, " ")
	}
	return hits, err
}

// Put the pins and notes within reach even when a track has thousands of
// vertices. The original geometry remains in the linked document.
func (a *agentLibrary) readPersonal(ctx context.Context, id string) (string, string, error) {
	path, _, err := a.profile.saved.DocumentFile(id, false)
	if err != nil {
		return "", "", err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".geojson", ".gpx":
		m, err := a.profile.saved.Map(id)
		if err != nil {
			return "", "", err
		}
		var text strings.Builder
		fmt.Fprintf(&text, "%s\n%s\nPin count: %d. Feature coordinates are latitude, longitude.\n", m.Name, m.Note, m.Count["point"])
		for _, f := range m.Features {
			if len(f.Points) == 0 {
				continue
			}
			fmt.Fprintf(&text, "%s %s %v", f.Kind, f.Title, f.Points[0])
			if len(f.Points) > 1 {
				fmt.Fprintf(&text, " to %v (%d positions, %.0f meters)", f.Points[len(f.Points)-1], len(f.Points), f.Meters)
			}
			fmt.Fprintln(&text, " ", f.Note)
			if text.Len() > doctext.MaxText {
				text.WriteString("Further features omitted.")
				break
			}
		}
		return m.Name, text.String(), ctx.Err()
	}
	return a.profile.documentText(ctx, id)
}
