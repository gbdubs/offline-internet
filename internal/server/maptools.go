package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/gbdubs/offline-internet/internal/userdata"
)

// --- maps people make ---

func (s *Server) apiMaps(w http.ResponseWriter, r *http.Request) (any, error) {
	maps, folders, views := person(r).saved.Maps()
	return map[string]any{"maps": maps, "folders": folders, "views": views, "shown": person(r).saved.ShownMaps(), "icons": userdata.PointIcons}, nil
}

func (s *Server) apiMap(w http.ResponseWriter, r *http.Request) (any, error) {
	return person(r).saved.Map(r.URL.Query().Get("id"))
}

func (s *Server) apiMapSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var m userdata.Map
	if err := decode(r, &m); err != nil {
		return nil, err
	}
	return person(r).saved.SaveMap(m)
}

func (s *Server) apiMapCopy(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	m, err := person(r).saved.CopyMap(req.ID, req.Name, nil)
	return m.MapInfo, err
}

func (s *Server) apiMapsRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).saved.RemoveMaps(req.IDs)
}

func (s *Server) apiMapsMove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs    []string `json:"ids"`
		Folder string   `json:"folder"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).saved.MoveMaps(req.IDs, req.Folder)
}

func (s *Server) apiMapFolderSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var f userdata.Folder
	if err := decode(r, &f); err != nil {
		return nil, err
	}
	return person(r).saved.SaveMapFolder(f)
}

func (s *Server) apiMapFolderRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).saved.RemoveMapFolder(req.ID)
}

func (s *Server) apiMapFolderCopy(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return person(r).saved.CopyMapFolder(req.ID)
}

func (s *Server) apiMapViews(w http.ResponseWriter, r *http.Request) (any, error) {
	var v userdata.MapViews
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	saved, err := person(r).saved.SaveMapViews(v)
	if err != nil {
		return nil, err
	}
	return map[string]any{"views": saved, "shown": person(r).saved.ShownMaps()}, nil
}

// chooseFile asks with the Mac's own dialog. Tests pass a path instead.
func chooseFile(ctx context.Context, script string) (string, bool) {
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script).Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

// mapsIn lists the maps given, and every map inside the folder given.
func (s *Server) mapsIn(r *http.Request, ids []string, folder string) []*userdata.Map {
	all, folders, _ := person(r).saved.Maps()
	inside := func(id string) bool {
		for hops := 0; id != "" && hops <= len(folders); hops++ {
			if id == folder {
				return true
			}
			next := ""
			for _, f := range folders {
				if f.ID == id {
					next = f.Parent
				}
			}
			id = next
		}
		return false
	}
	var out []*userdata.Map
	for _, m := range all {
		if containsString(ids, m.ID) || (folder != "" && inside(m.Folder)) {
			if mm, err := person(r).saved.Map(m.ID); err == nil {
				out = append(out, mm)
			}
		}
	}
	return out
}

// apiMapExport writes maps to a file other map apps read: GPX, or GeoJSON
// when the file's name ends in .geojson or .json.
func (s *Server) apiMapExport(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs    []string `json:"ids"`
		Folder string   `json:"folder"`
		Name   string   `json:"name"`
		Format string   `json:"format"`
		Path   string   `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	var features []userdata.Feature
	for _, m := range s.mapsIn(r, req.IDs, req.Folder) {
		features = append(features, m.Features...)
	}
	if len(features) == 0 {
		return nil, errors.New("there's nothing on that map to export")
	}
	name := strings.NewReplacer("/", "-", ":", "-", `"`, "", `\`, "").Replace(strings.TrimSpace(req.Name))
	if name == "" {
		name = "Ark map"
	}
	ext := ".gpx"
	if req.Format == "geojson" {
		ext = ".geojson"
	}
	if req.Path == "" {
		p, ok := chooseFile(r.Context(), `POSIX path of (choose file name with prompt "Save the map file" default name "`+name+ext+`")`)
		if !ok {
			return map[string]bool{"cancelled": true}, nil
		}
		req.Path = p
	}
	if filepath.Ext(req.Path) == "" {
		req.Path += ext
	}
	f, err := os.Create(req.Path)
	if err != nil {
		return nil, err
	}
	write := userdata.WriteGPX
	if e := strings.ToLower(filepath.Ext(req.Path)); e == ".geojson" || e == ".json" {
		write = userdata.WriteGeoJSON
	}
	if err := write(f, features); err != nil {
		f.Close()
		return nil, err
	}
	return map[string]any{"path": req.Path, "count": len(features)}, f.Close()
}

// apiMapImport reads a GPX or GeoJSON file into a new map named after it, or
// into the map given.
func (s *Server) apiMapImport(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Path   string `json:"path"`
		Folder string `json:"folder"`
		Into   string `json:"into"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Path == "" {
		p, ok := chooseFile(r.Context(), `POSIX path of (choose file with prompt "Choose a GPX or GeoJSON file")`)
		if !ok {
			return map[string]bool{"cancelled": true}, nil
		}
		req.Path = p
	}
	f, err := os.Open(req.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	read := userdata.ReadGPX
	if e := strings.ToLower(filepath.Ext(req.Path)); e == ".geojson" || e == ".json" {
		read = userdata.ReadGeoJSON
	}
	features, err := read(f)
	if err != nil {
		return nil, err
	}
	if features = userdata.CleanFeatures(features); len(features) == 0 {
		return nil, errors.New("nothing in that file has a position on the map")
	}
	var m userdata.Map
	if req.Into != "" {
		cur, err := person(r).saved.Map(req.Into)
		if err != nil {
			return nil, err
		}
		m = *cur
	} else {
		m.Name, m.Folder = strings.TrimSuffix(filepath.Base(req.Path), filepath.Ext(req.Path)), req.Folder
	}
	m.Features = append(m.Features, features...)
	saved, err := person(r).saved.SaveMap(m)
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": len(features), "map": saved.MapInfo}, nil
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// --- GPS receiver ---

func (s *Server) apiGPS(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.GPS.Status(), nil
}

func (s *Server) apiGPSStop(w http.ResponseWriter, r *http.Request) (any, error) {
	s.GPS.Stop()
	return map[string]bool{"ok": true}, nil
}
