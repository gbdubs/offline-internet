package userdata

import (
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// MapItem is a marker, path or closure someone drew on a map. A closure is a
// road or area marked closed, which routes go around while it shows: its one
// point is the middle and Meters how far around it is closed.
type MapItem struct {
	ID        string       `json:"id"`
	Kind      string       `json:"kind"` // marker, path or closed
	Title     string       `json:"title"`
	Note      string       `json:"note,omitempty"`
	Color     string       `json:"color,omitempty"`
	Folder    string       `json:"folder,omitempty"`
	Points    [][2]float64 `json:"points"`              // latitude, longitude
	Waypoints [][2]float64 `json:"waypoints,omitempty"` // where the person clicked, for a path
	Mode      string       `json:"mode,omitempty"`      // how the path follows roads or trails
	Meters    float64      `json:"meters,omitempty"`    // a path's length, or how far around a closure reaches
	Hidden    bool         `json:"hidden,omitempty"`
	At        time.Time    `json:"at"`
}

// MapFolder groups map items.
type MapFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

const maxMapItems = 5000
const maxMapPoints = 100_000

// A closure reaches at least past the width of a road, and at most across a
// large fire.
const minClosedM, maxClosedM = 15, 50_000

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

func (s *Store) loadMapsLocked() {
	if s.mapsLoaded {
		return
	}
	s.mapsLoaded = true
	var f struct {
		Items   []MapItem   `json:"items"`
		Folders []MapFolder `json:"folders"`
	}
	readJSON(filepath.Join(s.dir, "maps.json"), &f)
	s.mapItems, s.mapFolders = f.Items, f.Folders
}

func (s *Store) saveMapsLocked() error {
	return writeJSON(filepath.Join(s.dir, "maps.json"), map[string]any{"items": s.mapItems, "folders": s.mapFolders})
}

// MapItems returns everything drawn, and the folders.
func (s *Store) MapItems() ([]MapItem, []MapFolder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	return append([]MapItem{}, s.mapItems...), append([]MapFolder{}, s.mapFolders...)
}

func validPoint(p [2]float64) bool {
	return !math.IsNaN(p[0]) && !math.IsNaN(p[1]) && math.Abs(p[0]) <= 90 && math.Abs(p[1]) <= 180
}

// SaveMapItem adds an item, or replaces the one with its ID.
func (s *Store) SaveMapItem(it MapItem) (MapItem, error) {
	it.Title = strings.TrimSpace(it.Title)
	if it.Kind != "marker" && it.Kind != "path" && it.Kind != "closed" {
		return it, errors.New("unknown kind of map item")
	}
	if it.Kind == "closed" {
		if math.IsNaN(it.Meters) {
			it.Meters = 0
		}
		it.Meters = math.Round(min(max(it.Meters, minClosedM), maxClosedM))
	}
	if it.Title == "" {
		it.Title = map[string]string{"marker": "Marker", "path": "Path", "closed": "Closed road"}[it.Kind]
		if it.Kind == "closed" && it.Meters > 100 {
			it.Title = "Closed area"
		}
	}
	if len(it.Title) > 200 || len(it.Note) > 4000 {
		return it, errors.New("that name or note is too long")
	}
	if it.Color != "" && !colorOK(it.Color) {
		it.Color = ""
	}
	if n := len(it.Points); n == 0 || n > maxMapPoints || (it.Kind != "path" && n != 1) || (it.Kind == "path" && n < 2) {
		return it, errors.New("that item has the wrong number of points")
	}
	for _, p := range append(slices.Clone(it.Points), it.Waypoints...) {
		if !validPoint(p) {
			return it, errors.New("that item has a position off the map")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	if it.Folder != "" && !slices.ContainsFunc(s.mapFolders, func(f MapFolder) bool { return f.ID == it.Folder }) {
		it.Folder = ""
	}
	if i := slices.IndexFunc(s.mapItems, func(x MapItem) bool { return x.ID == it.ID }); it.ID != "" && i >= 0 {
		it.At = s.mapItems[i].At
		s.mapItems[i] = it
	} else {
		if len(s.mapItems) >= maxMapItems {
			return it, errors.New("there are too many map items. Delete some first")
		}
		it.ID, it.At = s.newID("m"), time.Now()
		s.mapItems = append(s.mapItems, it)
	}
	return it, s.saveMapsLocked()
}

// RemoveMapItems deletes items.
func (s *Store) RemoveMapItems(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	s.mapItems = slices.DeleteFunc(s.mapItems, func(x MapItem) bool { return slices.Contains(ids, x.ID) })
	return s.saveMapsLocked()
}

// SetMapItems changes the folder or visibility of several items at once.
func (s *Store) SetMapItems(ids []string, folder *string, hidden *bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	if folder != nil && *folder != "" && !slices.ContainsFunc(s.mapFolders, func(f MapFolder) bool { return f.ID == *folder }) {
		return errors.New("that folder no longer exists")
	}
	for i := range s.mapItems {
		if slices.Contains(ids, s.mapItems[i].ID) {
			if folder != nil {
				s.mapItems[i].Folder = *folder
			}
			if hidden != nil {
				s.mapItems[i].Hidden = *hidden
			}
		}
	}
	return s.saveMapsLocked()
}

// SaveMapFolder creates or renames a folder.
func (s *Store) SaveMapFolder(f MapFolder) (MapFolder, error) {
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" || len(f.Name) > 120 {
		return f, errors.New("give the folder a name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	if i := slices.IndexFunc(s.mapFolders, func(x MapFolder) bool { return x.ID == f.ID }); f.ID != "" && i >= 0 {
		s.mapFolders[i].Name = f.Name
		return s.mapFolders[i], s.saveMapsLocked()
	}
	f.ID = s.newID("mf")
	s.mapFolders = append(s.mapFolders, f)
	return f, s.saveMapsLocked()
}

// RemoveMapFolder deletes a folder. Its items move out of it unless deleted too.
func (s *Store) RemoveMapFolder(id string, withItems bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMapsLocked()
	s.mapFolders = slices.DeleteFunc(s.mapFolders, func(f MapFolder) bool { return f.ID == id })
	if withItems {
		s.mapItems = slices.DeleteFunc(s.mapItems, func(x MapItem) bool { return x.Folder == id })
	} else {
		for i := range s.mapItems {
			if s.mapItems[i].Folder == id {
				s.mapItems[i].Folder = ""
			}
		}
	}
	return s.saveMapsLocked()
}
