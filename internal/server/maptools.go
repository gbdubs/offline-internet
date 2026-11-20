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

// --- things people draw on maps ---

func (s *Server) apiMapItems(w http.ResponseWriter, r *http.Request) (any, error) {
	items, folders := s.Saved.MapItems()
	return map[string]any{"items": items, "folders": folders}, nil
}

func (s *Server) apiMapItemSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var it userdata.MapItem
	if err := decode(r, &it); err != nil {
		return nil, err
	}
	return s.Saved.SaveMapItem(it)
}

func (s *Server) apiMapItemsRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ IDs []string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.Saved.RemoveMapItems(req.IDs)
}

func (s *Server) apiMapItemsSet(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs    []string `json:"ids"`
		Folder *string  `json:"folder"`
		Hidden *bool    `json:"hidden"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.Saved.SetMapItems(req.IDs, req.Folder, req.Hidden)
}

func (s *Server) apiMapFolderSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var f userdata.MapFolder
	if err := decode(r, &f); err != nil {
		return nil, err
	}
	return s.Saved.SaveMapFolder(f)
}

func (s *Server) apiMapFolderRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID    string `json:"id"`
		Items bool   `json:"items"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.Saved.RemoveMapFolder(req.ID, req.Items)
}

// chooseFile asks with the Mac's own dialog. Tests pass a path instead.
func chooseFile(ctx context.Context, script string) (string, bool) {
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script).Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func (s *Server) apiMapExport(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs    []string `json:"ids"`
		Folder string   `json:"folder"`
		Name   string   `json:"name"`
		Path   string   `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	all, _ := s.Saved.MapItems()
	var items []userdata.MapItem
	for _, it := range all {
		if (req.Folder != "" && it.Folder == req.Folder) || containsString(req.IDs, it.ID) {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		return nil, errors.New("there's nothing to export")
	}
	name := strings.NewReplacer("/", "-", ":", "-", `"`, "", `\`, "").Replace(strings.TrimSpace(req.Name))
	if name == "" {
		name = "Ark map"
	}
	if req.Path == "" {
		p, ok := chooseFile(r.Context(), `POSIX path of (choose file name with prompt "Save the map file" default name "`+name+`.gpx")`)
		if !ok {
			return map[string]bool{"cancelled": true}, nil
		}
		req.Path = p
	}
	if filepath.Ext(req.Path) == "" {
		req.Path += ".gpx"
	}
	f, err := os.Create(req.Path)
	if err != nil {
		return nil, err
	}
	if err := userdata.WriteGPX(f, items); err != nil {
		f.Close()
		return nil, err
	}
	return map[string]any{"path": req.Path, "count": len(items)}, f.Close()
}

func (s *Server) apiMapImport(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Path   string `json:"path"`
		Folder string `json:"folder"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Path == "" {
		p, ok := chooseFile(r.Context(), `POSIX path of (choose file with prompt "Choose a GPX file")`)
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
	items, err := userdata.ReadGPX(f)
	if err != nil {
		return nil, err
	}
	if req.Folder == "" {
		base := strings.TrimSuffix(filepath.Base(req.Path), filepath.Ext(req.Path))
		if fo, err := s.Saved.SaveMapFolder(userdata.MapFolder{Name: base}); err == nil {
			req.Folder = fo.ID
		}
	}
	n := 0
	for _, it := range items {
		it.Folder = req.Folder
		if _, err := s.Saved.SaveMapItem(it); err == nil {
			n++
		}
	}
	return map[string]any{"count": n, "folder": req.Folder}, nil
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
