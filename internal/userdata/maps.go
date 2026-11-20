package userdata

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Maps people make. Each map is a file of its own (user/maps/<id>.json)
// holding points, lines, tracks, areas and closures, and maps are kept in
// folders that can sit inside each other. Views choose which maps, or folders
// of maps, show on the map screen and how: each view also holds how the base
// map and Ark's own layers look, which only the page reads.

// Feature is one thing drawn on a map.
//
//   - point: one position, with an icon.
//   - line: positions joined straight, such as a fence or a boundary.
//   - track: a way to travel, which can follow trails or roads between
//     the positions clicked (Waypoints), or was recorded by GPS.
//   - area: a ring of positions, filled.
//   - closed: a road or area marked closed, which routes go around while it
//     shows: its one position is the middle and Meters how far around it is closed.
type Feature struct {
	ID        string       `json:"id"`
	Kind      string       `json:"kind"`
	Title     string       `json:"title,omitempty"`
	Note      string       `json:"note,omitempty"`
	Color     string       `json:"color,omitempty"`
	Icon      string       `json:"icon,omitempty"`  // a point's icon
	Width     float64      `json:"width,omitempty"` // a line's width in pixels; 0 is the usual
	Dash      string       `json:"dash,omitempty"`  // "", "dash" or "dot"
	Fill      int          `json:"fill,omitempty"`  // how strongly an area is filled, in percent
	Points    [][2]float64 `json:"points"`          // latitude, longitude
	Waypoints [][2]float64 `json:"waypoints,omitempty"`
	Mode      string       `json:"mode,omitempty"`   // how a track follows the map: straight, trail, walk, drive or gps
	Meters    float64      `json:"meters,omitempty"` // a track's or line's length, or how far around a closure reaches
	Hidden    bool         `json:"hidden,omitempty"`
	At        time.Time    `json:"at"`
}

// MapInfo describes a map without what is drawn on it.
type MapInfo struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Note    string         `json:"note,omitempty"`
	Folder  string         `json:"folder,omitempty"`
	Created time.Time      `json:"created"`
	Updated time.Time      `json:"updated"`
	Count   map[string]int `json:"count,omitempty"`  // features of each kind
	Bounds  []float64      `json:"bounds,omitempty"` // south, west, north, east
}

// Map is a map and everything drawn on it.
type Map struct {
	MapInfo
	Features []Feature `json:"features"`
}

// ViewLayer is a map, or a folder of maps, that a view shows.
type ViewLayer struct {
	Map          string  `json:"map,omitempty"`
	Folder       string  `json:"folder,omitempty"`
	Mode         string  `json:"mode"`                   // on, hi (highlighted) or off
	Opacity      int     `json:"opacity,omitempty"`      // percent; 0 is fully
	NoLabels     bool    `json:"noLabels,omitempty"`     // names aren't written on the map
	MinZoom      float64 `json:"minZoom,omitempty"`      // shows only this close in
	OpenClosures bool    `json:"openClosures,omitempty"` // routes ignore its closures
}

// MapView is one way of looking at the map: the maps it shows, and how the
// rest of the map looks (Layers, kept for the page).
type MapView struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Show   []ViewLayer     `json:"show"`
	Layers json.RawMessage `json:"layers,omitempty"`
}

// MapViews are the views, and which one the map screen uses.
type MapViews struct {
	Active string    `json:"active"`
	Views  []MapView `json:"views"`
}

// ShownMap is a map the active view shows, with how it shows.
type ShownMap struct {
	ViewLayer
	Via string `json:"via,omitempty"` // the folder it shows with, if not by itself
}

const (
	maxMaps        = 2000
	maxFeatures    = 5000
	maxMapPoints   = 200_000
	maxViews       = 50
	maxViewLayers  = 500
	maxViewLayersB = 64 << 10
)

// A closure reaches at least past the width of a road, and at most across a
// large fire.
const minClosedM, maxClosedM = 15, 50_000

// PointIcons are the icons a point can have, all from web/icons.svg.
var PointIcons = []string{"pin", "flag", "star", "home", "tent", "droplet", "medical", "alert", "car", "mountain", "tree", "leaf",
	"camera", "compass", "anchor", "sailboat", "bolt", "wrench", "shield", "lifebuoy", "paw", "broadcast", "info", "question"}

var featureKinds = []string{"point", "line", "track", "area", "closed"}

var colorOK = func(c string) bool {
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	for _, r := range c[1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

func validPoint(p [2]float64) bool {
	return !math.IsNaN(p[0]) && !math.IsNaN(p[1]) && math.Abs(p[0]) <= 90 && math.Abs(p[1]) <= 180
}

func (s *Store) mapDir() string { return filepath.Join(s.dir, "maps") }

func (s *Store) mapPath(id string) string { return filepath.Join(s.mapDir(), id+".json") }

// mapIDOK keeps a map's ID usable as a file name.
func mapIDOK(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func (s *Store) loadMapsLocked() {
	if s.mapsLoaded {
		return
	}
	s.mapsLoaded = true
	s.maps, s.mapFolders, s.mapViews = nil, nil, MapViews{}
	readJSON(filepath.Join(s.mapDir(), "folders.json"), &s.mapFolders)
	readJSON(filepath.Join(s.mapDir(), "views.json"), &s.mapViews)
	entries, _ := os.ReadDir(s.mapDir())
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !mapIDOK(id) {
			continue
		}
		var m Map
		readJSON(s.mapPath(id), &m)
		if m.ID != id {
			continue
		}
		s.maps = append(s.maps, m.MapInfo)
	}
	s.migrateMapItemsLocked()
	if len(s.mapViews.Views) == 0 {
		s.mapViews = MapViews{Active: "v-main", Views: []MapView{{ID: "v-main", Name: "Main view"}}}
		for _, m := range s.maps {
			s.mapViews.Views[0].Show = append(s.mapViews.Views[0].Show, ViewLayer{Map: m.ID, Mode: "on"})
		}
	}
	if !slices.ContainsFunc(s.mapViews.Views, func(v MapView) bool { return v.ID == s.mapViews.Active }) {
		s.mapViews.Active = s.mapViews.Views[0].ID
	}
}

// legacyItem is how Ark kept what was drawn before maps were files: one list
// of markers, paths and closures, in flat folders.
type legacyItem struct {
	Kind      string       `json:"kind"`
	Title     string       `json:"title"`
	Note      string       `json:"note"`
	Color     string       `json:"color"`
	Folder    string       `json:"folder"`
	Points    [][2]float64 `json:"points"`
	Waypoints [][2]float64 `json:"waypoints"`
	Mode      string       `json:"mode"`
	Meters    float64      `json:"meters"`
	Hidden    bool         `json:"hidden"`
	At        time.Time    `json:"at"`
}

// migrateMapItemsLocked turns the old list into maps: each old folder becomes
// a map, and what wasn't in one goes in "My map". The old file is kept,
// renamed, so nothing is lost.
func (s *Store) migrateMapItemsLocked() {
	old := filepath.Join(s.dir, "maps.json")
	var f struct {
		Items   []legacyItem `json:"items"`
		Folders []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"folders"`
	}
	if _, err := os.Stat(old); err != nil {
		return
	}
	readJSON(old, &f)
	byFolder := map[string]*Map{}
	var order []*Map
	mapFor := func(folder string) *Map {
		if m := byFolder[folder]; m != nil {
			return m
		}
		name := "My map"
		for _, fo := range f.Folders {
			if fo.ID == folder && strings.TrimSpace(fo.Name) != "" {
				name = fo.Name
			}
		}
		m := &Map{MapInfo: MapInfo{Name: name}}
		byFolder[folder] = m
		order = append(order, m)
		return m
	}
	for _, it := range f.Items {
		ft := Feature{Title: it.Title, Note: it.Note, Color: it.Color, Points: it.Points, Waypoints: it.Waypoints, Mode: it.Mode, Meters: it.Meters, Hidden: it.Hidden, At: it.At}
		switch it.Kind {
		case "marker":
			ft.Kind, ft.Icon = "point", "pin"
		case "path":
			ft.Kind = "track"
			if it.Mode == "straight" && len(it.Waypoints) == 0 {
				ft.Kind = "line"
			}
		case "closed":
			ft.Kind = "closed"
		default:
			continue
		}
		m := mapFor(it.Folder)
		m.Features = append(m.Features, ft)
	}
	// Long old paths can take a map past its limits, so a map that is too
	// big is split; anything that can't be kept is left in the old file.
	var parts []Map
	for _, m := range order {
		parts = append(parts, splitMap(Map{MapInfo: m.MapInfo, Features: CleanFeatures(m.Features)})...)
	}
	var saved []string
	for _, m := range parts {
		got, err := s.saveMapLocked(m, true)
		if err != nil { // undo, and try again next time
			for _, id := range saved {
				_ = os.Remove(s.mapPath(id))
			}
			s.maps = slices.DeleteFunc(s.maps, func(x MapInfo) bool { return slices.Contains(saved, x.ID) })
			return
		}
		saved = append(saved, got.ID)
	}
	_ = os.Rename(old, filepath.Join(s.dir, "maps-before-files.json"))
	_ = os.Remove(old + ".bak")
}

func (s *Store) saveFoldersLocked() error {
	return writeJSON(filepath.Join(s.mapDir(), "folders.json"), s.mapFolders)
}

func (s *Store) saveViewsLocked() error {
	return writeJSON(filepath.Join(s.mapDir(), "views.json"), s.mapViews)
}

// Maps lists the maps, their folders and the views.
func (s *Store) Maps() ([]MapInfo, []Folder, MapViews) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	v := s.mapViews
	v.Views = slices.Clone(v.Views)
	for i := range v.Views {
		v.Views[i].Show = slices.Clone(v.Views[i].Show)
	}
	maps := slices.Clone(s.maps)
	slices.SortStableFunc(maps, func(a, b MapInfo) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return maps, folderSet(s.mapFolders).sorted(), v
}

// Map reads one map with everything on it.
func (s *Store) Map(id string) (*Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mapLocked(id)
}

func (s *Store) mapLocked(id string) (*Map, error) {
	s.loadMapsLocked()
	if !mapIDOK(id) || !slices.ContainsFunc(s.maps, func(m MapInfo) bool { return m.ID == id }) {
		return nil, errors.New("that map no longer exists")
	}
	var m Map
	readJSON(s.mapPath(id), &m)
	if m.ID != id {
		return nil, errors.New("that map can't be read")
	}
	if m.Features == nil {
		m.Features = []Feature{}
	}
	return &m, nil
}

// CleanFeatures keeps the features that can be saved, shortening names and
// notes that are too long, as when importing a file made elsewhere.
func CleanFeatures(in []Feature) []Feature {
	var out []Feature
	for _, f := range in {
		f.Title, f.Note = cut(strings.TrimSpace(f.Title), 200), cut(strings.TrimSpace(f.Note), 4000)
		if cleanFeature(&f) == nil {
			out = append(out, f)
		}
	}
	return out
}

// cut shortens s to at most n bytes, between characters.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// splitMap divides a map that holds too much into maps that fit: "Trip",
// "Trip 2" and so on. A single feature too big for any map is dropped.
func splitMap(m Map) []Map {
	var out []Map
	cur, points := Map{MapInfo: m.MapInfo}, 0
	for _, f := range m.Features {
		n := len(f.Points) + len(f.Waypoints)
		if n > maxMapPoints {
			continue
		}
		if len(cur.Features) >= maxFeatures || points+n > maxMapPoints {
			out = append(out, cur)
			cur, points = Map{MapInfo: m.MapInfo}, 0
			cur.Name = fmt.Sprintf("%s %d", m.Name, len(out)+1)
		}
		cur.Features = append(cur.Features, f)
		points += n
	}
	return append(out, cur)
}

// cleanFeature checks a feature and fills in what it leaves out.
func cleanFeature(f *Feature) error {
	f.Title, f.Note = strings.TrimSpace(f.Title), strings.TrimSpace(f.Note)
	if !slices.Contains(featureKinds, f.Kind) {
		return errors.New("unknown kind of map feature")
	}
	if len(f.Title) > 200 || len(f.Note) > 4000 {
		return errors.New("that name or note is too long")
	}
	if f.Color != "" && !colorOK(f.Color) {
		f.Color = ""
	}
	if f.Kind != "point" {
		f.Icon = ""
	} else if !slices.Contains(PointIcons, f.Icon) {
		f.Icon = "pin"
	}
	if math.IsNaN(f.Width) || f.Kind == "point" || f.Kind == "closed" {
		f.Width = 0
	}
	f.Width = math.Round(min(max(f.Width, 0), 16)*2) / 2
	if f.Dash != "dash" && f.Dash != "dot" || f.Kind == "point" || f.Kind == "closed" {
		f.Dash = ""
	}
	if f.Kind != "area" {
		f.Fill = 0
	}
	f.Fill = min(max(f.Fill, 0), 100)
	if math.IsNaN(f.Meters) || math.IsInf(f.Meters, 0) || f.Meters < 0 {
		f.Meters = 0
	}
	if f.Kind == "closed" {
		f.Meters = math.Round(min(max(f.Meters, minClosedM), maxClosedM))
	}
	if f.Kind != "track" {
		f.Waypoints, f.Mode = nil, ""
	}
	need := map[string]int{"point": 1, "closed": 1, "line": 2, "track": 2, "area": 3}[f.Kind]
	n := len(f.Points)
	if n == 0 || ((f.Kind == "point" || f.Kind == "closed") && n != 1) || n < need {
		return errors.New("that feature has the wrong number of points")
	}
	for _, p := range append(slices.Clone(f.Points), f.Waypoints...) {
		if !validPoint(p) {
			return errors.New("that feature has a position off the map")
		}
	}
	if f.Title == "" && f.Kind == "closed" {
		f.Title = "Closed road"
		if f.Meters > 100 {
			f.Title = "Closed area"
		}
	}
	if f.At.IsZero() {
		f.At = time.Now()
	}
	return nil
}

// summarize counts a map's features and finds where they are.
func summarize(m *Map) {
	m.Count, m.Bounds = map[string]int{}, nil
	for _, f := range m.Features {
		m.Count[f.Kind]++
		for _, p := range f.Points {
			if m.Bounds == nil {
				m.Bounds = []float64{p[0], p[1], p[0], p[1]}
			}
			m.Bounds[0], m.Bounds[1] = min(m.Bounds[0], p[0]), min(m.Bounds[1], p[1])
			m.Bounds[2], m.Bounds[3] = max(m.Bounds[2], p[0]), max(m.Bounds[3], p[1])
		}
	}
	if len(m.Count) == 0 {
		m.Count = nil
	}
}

// SaveMap creates a map, or replaces the one with its ID. A new map shows in
// the active view.
func (s *Store) SaveMap(m Map) (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	return s.saveMapLocked(m, true)
}

func (s *Store) saveMapLocked(m Map, show bool) (Map, error) {
	m.Name, m.Note = strings.TrimSpace(m.Name), strings.TrimSpace(m.Note)
	if m.Name == "" {
		m.Name = "Untitled map"
	}
	if len(m.Name) > 200 || len(m.Note) > 4000 {
		return m, errors.New("that name or note is too long")
	}
	if len(m.Features) > maxFeatures {
		return m, errors.New("a map holds at most 5,000 things. Split it into more maps")
	}
	points, seen := 0, map[string]bool{}
	for i := range m.Features {
		f := &m.Features[i]
		if err := cleanFeature(f); err != nil {
			return m, err
		}
		points += len(f.Points) + len(f.Waypoints)
		if f.ID == "" || len(f.ID) > 80 || seen[f.ID] {
			f.ID = s.newID("f")
		}
		seen[f.ID] = true
	}
	if points > maxMapPoints {
		return m, errors.New("that map has too many positions. Split it into more maps")
	}
	if m.Features == nil {
		m.Features = []Feature{}
	}
	if m.Folder != "" && folderSet(s.mapFolders).find(m.Folder) == nil {
		m.Folder = ""
	}
	i := slices.IndexFunc(s.maps, func(x MapInfo) bool { return x.ID == m.ID })
	if m.ID != "" && i >= 0 {
		m.Created = s.maps[i].Created
	} else {
		if len(s.maps) >= maxMaps {
			return m, errors.New("there are too many maps. Delete some first")
		}
		m.ID, m.Created = s.newID("m"), time.Now()
	}
	m.Updated = time.Now()
	summarize(&m)
	if err := os.MkdirAll(s.mapDir(), 0o755); err != nil {
		return m, err
	}
	if err := writeJSON(s.mapPath(m.ID), m); err != nil {
		return m, err
	}
	if i >= 0 {
		s.maps[i] = m.MapInfo
	} else {
		s.maps = append(s.maps, m.MapInfo)
		if show {
			s.showLocked(m.MapInfo)
		}
	}
	return m, nil
}

// showLocked adds a new map to the active view, unless its folder shows there already.
func (s *Store) showLocked(m MapInfo) {
	for vi := range s.mapViews.Views {
		v := &s.mapViews.Views[vi]
		if v.ID != s.mapViews.Active && s.mapViews.Active != "" {
			continue
		}
		covered := slices.ContainsFunc(v.Show, func(l ViewLayer) bool {
			return l.Folder != "" && l.Mode != "off" && folderSet(s.mapFolders).within(m.Folder, l.Folder)
		})
		if !covered {
			v.Show = append(v.Show, ViewLayer{Map: m.ID, Mode: "on"})
		}
		_ = s.saveViewsLocked()
	}
}

// CopyMap makes a copy of a map, beside it unless a folder is given.
func (s *Store) CopyMap(id, name string, folder *string) (Map, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.mapLocked(id)
	if err != nil {
		return Map{}, err
	}
	return s.copyMapLocked(*m, name, folder, true)
}

func (s *Store) copyMapLocked(m Map, name string, folder *string, show bool) (Map, error) {
	m.ID = ""
	if name = strings.TrimSpace(name); name != "" {
		m.Name = name
	} else {
		m.Name += " copy"
	}
	if folder != nil {
		m.Folder = *folder
	}
	for i := range m.Features {
		m.Features[i].ID = ""
	}
	return s.saveMapLocked(m, show)
}

// RemoveMaps deletes maps, and takes them out of every view.
func (s *Store) RemoveMaps(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	for _, id := range ids {
		if !mapIDOK(id) || !slices.ContainsFunc(s.maps, func(m MapInfo) bool { return m.ID == id }) {
			continue
		}
		if err := os.Remove(s.mapPath(id)); err != nil && !os.IsNotExist(err) {
			return err
		}
		_ = os.Remove(s.mapPath(id) + ".bak")
	}
	s.maps = slices.DeleteFunc(s.maps, func(m MapInfo) bool { return slices.Contains(ids, m.ID) })
	for vi := range s.mapViews.Views {
		v := &s.mapViews.Views[vi]
		v.Show = slices.DeleteFunc(v.Show, func(l ViewLayer) bool { return l.Map != "" && slices.Contains(ids, l.Map) })
	}
	return s.saveViewsLocked()
}

// MoveMaps puts maps in a folder, or in none.
func (s *Store) MoveMaps(ids []string, folder string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	if folder != "" && folderSet(s.mapFolders).find(folder) == nil {
		return errors.New("that folder no longer exists")
	}
	for _, id := range ids {
		m, err := s.mapLocked(id)
		if err != nil {
			continue
		}
		m.Folder = folder
		if _, err := s.saveMapLocked(*m, false); err != nil {
			return err
		}
	}
	return nil
}

// SaveMapFolder creates a folder for maps, or renames or moves one.
func (s *Store) SaveMapFolder(f Folder) (Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	if len(strings.TrimSpace(f.Name)) > 120 {
		return f, errors.New("that name is too long")
	}
	f, err := (*folderSet)(&s.mapFolders).save(f, func() string { return s.newID("mf") })
	if err != nil {
		return f, err
	}
	if err := os.MkdirAll(s.mapDir(), 0o755); err != nil {
		return f, err
	}
	return f, s.saveFoldersLocked()
}

// RemoveMapFolder deletes a folder. The maps and folders in it move up one
// level, and a view that showed the folder shows each of them instead.
func (s *Store) RemoveMapFolder(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	kids := []string{}
	for _, f := range s.mapFolders {
		if f.Parent == id {
			kids = append(kids, f.ID)
		}
	}
	parent, ok := (*folderSet)(&s.mapFolders).remove(id)
	if !ok {
		return nil
	}
	var moved []string
	for _, m := range s.maps {
		if m.Folder == id {
			moved = append(moved, m.ID)
			if mm, err := s.mapLocked(m.ID); err == nil {
				mm.Folder = parent
				if _, err := s.saveMapLocked(*mm, false); err != nil {
					return err
				}
			}
		}
	}
	for vi := range s.mapViews.Views {
		v := &s.mapViews.Views[vi]
		var show []ViewLayer
		for _, l := range v.Show {
			if l.Folder != id {
				show = append(show, l)
				continue
			}
			for _, k := range kids {
				show = append(show, ViewLayer{Folder: k, Mode: l.Mode, Opacity: l.Opacity, NoLabels: l.NoLabels, MinZoom: l.MinZoom, OpenClosures: l.OpenClosures})
			}
			for _, m := range moved {
				if slices.ContainsFunc(v.Show, func(x ViewLayer) bool { return x.Map == m }) {
					continue // it shows by itself already
				}
				show = append(show, ViewLayer{Map: m, Mode: l.Mode, Opacity: l.Opacity, NoLabels: l.NoLabels, MinZoom: l.MinZoom, OpenClosures: l.OpenClosures})
			}
		}
		v.Show = show
	}
	if err := s.saveViewsLocked(); err != nil {
		return err
	}
	return s.saveFoldersLocked()
}

// CopyMapFolder copies a folder, with every map and folder inside it, beside it.
func (s *Store) CopyMapFolder(id string) (Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	src := folderSet(s.mapFolders).find(id)
	if src == nil {
		return Folder{}, errors.New("that folder no longer exists")
	}
	var walk func(from, parent, name string) (Folder, error)
	walk = func(from, parent, name string) (Folder, error) {
		f, err := (*folderSet)(&s.mapFolders).save(Folder{Name: name, Parent: parent}, func() string { return s.newID("mf") })
		if err != nil {
			return f, err
		}
		for _, m := range slices.Clone(s.maps) {
			if m.Folder != from {
				continue
			}
			mm, err := s.mapLocked(m.ID)
			if err != nil {
				continue
			}
			if _, err := s.copyMapLocked(*mm, mm.Name, &f.ID, false); err != nil {
				return f, err
			}
		}
		for _, k := range slices.Clone(s.mapFolders) {
			if k.Parent == from && k.ID != f.ID {
				if _, err := walk(k.ID, f.ID, k.Name); err != nil {
					return f, err
				}
			}
		}
		return f, nil
	}
	f, err := walk(src.ID, src.Parent, src.Name+" copy")
	if err2 := s.saveFoldersLocked(); err == nil {
		err = err2
	}
	// The copy shows wherever the folder it came from does.
	for vi := range s.mapViews.Views {
		v := &s.mapViews.Views[vi]
		if i := slices.IndexFunc(v.Show, func(l ViewLayer) bool { return l.Folder == src.ID }); i >= 0 {
			l := v.Show[i]
			l.Folder = f.ID
			v.Show = append(v.Show, l)
		}
	}
	if err2 := s.saveViewsLocked(); err == nil {
		err = err2
	}
	return f, err
}

// SaveMapViews replaces the views. What a view shows must still exist.
func (s *Store) SaveMapViews(v MapViews) (MapViews, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	if len(v.Views) == 0 || len(v.Views) > maxViews {
		return v, errors.New("there must be between 1 and 50 views")
	}
	ids := map[string]bool{}
	for i := range v.Views {
		w := &v.Views[i]
		w.Name = strings.TrimSpace(w.Name)
		if w.Name == "" || len(w.Name) > 120 {
			return v, errors.New("give each view a name")
		}
		if w.ID == "" || ids[w.ID] || len(w.ID) > 80 {
			w.ID = s.newID("v")
		}
		ids[w.ID] = true
		if len(w.Layers) > maxViewLayersB || (len(w.Layers) > 0 && !json.Valid(w.Layers)) {
			w.Layers = nil
		}
		if len(w.Show) > maxViewLayers {
			return v, errors.New("a view shows too many maps")
		}
		seen := map[string]bool{}
		w.Show = slices.DeleteFunc(w.Show, func(l ViewLayer) bool {
			key := "m:" + l.Map + "|f:" + l.Folder
			ok := (l.Map != "") != (l.Folder != "") && !seen[key] &&
				(l.Map == "" || slices.ContainsFunc(s.maps, func(m MapInfo) bool { return m.ID == l.Map })) &&
				(l.Folder == "" || folderSet(s.mapFolders).find(l.Folder) != nil)
			seen[key] = true
			return !ok
		})
		if w.Show == nil {
			w.Show = []ViewLayer{}
		}
		for j := range w.Show {
			l := &w.Show[j]
			if l.Mode != "hi" && l.Mode != "off" {
				l.Mode = "on"
			}
			if l.Opacity != 0 {
				l.Opacity = min(max(l.Opacity, 10), 100)
			}
			if math.IsNaN(l.MinZoom) {
				l.MinZoom = 0
			}
			l.MinZoom = min(max(l.MinZoom, 0), 20)
		}
	}
	if !ids[v.Active] {
		v.Active = v.Views[0].ID
	}
	if err := os.MkdirAll(s.mapDir(), 0o755); err != nil {
		return v, err
	}
	s.mapViews = v
	return v, s.saveViewsLocked()
}

// ShownMaps lists the maps the active view shows, with how each shows. A map
// listed by itself shows as that says, even when its folder shows too.
func (s *Store) ShownMaps() map[string]ShownMap {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	return s.shownLocked()
}

func (s *Store) shownLocked() map[string]ShownMap {
	out := map[string]ShownMap{}
	var view *MapView
	for i := range s.mapViews.Views {
		if s.mapViews.Views[i].ID == s.mapViews.Active {
			view = &s.mapViews.Views[i]
		}
	}
	if view == nil {
		return out
	}
	for _, l := range view.Show {
		if _, ok := out[l.Map]; l.Map != "" && !ok {
			out[l.Map] = ShownMap{ViewLayer: l}
		}
	}
	for _, l := range view.Show {
		if l.Folder == "" {
			continue
		}
		for _, m := range s.maps {
			if _, ok := out[m.ID]; !ok && m.Folder != "" && folderSet(s.mapFolders).within(m.Folder, l.Folder) {
				x := l
				x.Folder, x.Map = "", m.ID
				out[m.ID] = ShownMap{ViewLayer: x, Via: l.Folder}
			}
		}
	}
	for id, m := range out {
		if m.Mode == "off" {
			delete(out, id)
		}
	}
	return out
}

// Closures are the roads and areas marked closed on the maps the active view
// shows, unless the view lets routes through that map's closures. Hiding one
// is how to route as if it were open again.
func (s *Store) Closures() []Feature {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	var out []Feature
	for id, sh := range s.shownLocked() {
		if sh.OpenClosures {
			continue
		}
		i := slices.IndexFunc(s.maps, func(m MapInfo) bool { return m.ID == id })
		if i < 0 || s.maps[i].Count["closed"] == 0 {
			continue
		}
		m, err := s.mapLocked(id)
		if err != nil {
			continue
		}
		for _, f := range m.Features {
			if f.Kind == "closed" && !f.Hidden && len(f.Points) == 1 {
				out = append(out, f)
			}
		}
	}
	return out
}
