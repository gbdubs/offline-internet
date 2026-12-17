package server

import (
	"net/http"

	"github.com/gbdubs/offline-internet/internal/userdata"
)

// Saved calculator sheets. Results are not stored: the browser works them out.
func (s *Server) apiSheets(w http.ResponseWriter, r *http.Request) (any, error) {
	sheets, folders, err := person(r).saved.Calculations()
	return map[string]any{"sheets": sheets, "folders": folders}, err
}

func (s *Server) apiSheetSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var sh userdata.Sheet
	if err := decode(r, &sh); err != nil {
		return nil, err
	}
	return person(r).saved.SaveSheet(sh)
}

func (s *Server) apiSheetRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).saved.RemoveSheet(req.ID)
}

// Organizing sheets: rename, move, copy, and folders.
func (s *Server) apiSheetRename(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID, Title string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return person(r).saved.RenameSheet(req.ID, req.Title)
}

func (s *Server) apiSheetMove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID, Folder string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return person(r).saved.MoveSheet(req.ID, req.Folder)
}

func (s *Server) apiSheetCopy(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return person(r).saved.CopySheet(req.ID)
}

func (s *Server) apiSheetFolderSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var f userdata.Folder
	if err := decode(r, &f); err != nil {
		return nil, err
	}
	return person(r).saved.SaveSheetFolder(f)
}

func (s *Server) apiSheetFolderRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).saved.RemoveSheetFolder(req.ID)
}
