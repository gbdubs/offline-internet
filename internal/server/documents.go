package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gbdubs/offline-internet/internal/userdata"
)

func (s *Server) apiDocuments(w http.ResponseWriter, r *http.Request) (any, error) {
	store := person(r).saved
	items, err := store.Documents()
	return map[string]any{"root": store.DocumentsDir(), "items": items}, err
}

// Each multipart filename is a percent-encoded selection-relative path.
// Parse the request before locking the profile for the batch copy.
func (s *Server) apiAddDocuments(w http.ResponseWriter, r *http.Request) (any, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 513<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return nil, errors.New("could not read this selection. For large folders, copy in Finder")
	}
	defer r.MultipartForm.RemoveAll()
	var entries []userdata.IncomingDocument
	for _, file := range r.MultipartForm.File["items"] {
		path, err := url.PathUnescape(file.Filename)
		if err != nil || file.Size > 128<<20 {
			return nil, errors.New("use Finder for files over 128 MB or with unusual names")
		}
		item := userdata.IncomingDocument{Path: strings.TrimSuffix(path, "/")}
		if !strings.HasSuffix(path, "/") {
			item.Open = func() (io.ReadCloser, error) { return file.Open() }
		}
		entries = append(entries, item)
	}
	if len(entries) == 0 {
		return nil, errors.New("choose at least one file or folder")
	}
	n, err := person(r).saved.AddDocuments(r.URL.Query().Get("folder"), entries)
	return map[string]int{"count": n}, err
}

type destination struct {
	Name      string `json:"name"`
	Folder    string `json:"folder"`
	Elsewhere bool   `json:"elsewhere"`
}

// Keep the suggested filename out of the script. Only the system chooser
// can grant a destination outside this profile.
const savePanel = `on run argv
try
 return POSIX path of (choose file name with prompt "Save a new file" default location (POSIX file (item 1 of argv)) default name (item 2 of argv))
on error number -128
 return ""
end try
end run`

func saveDocument(r *http.Request, to destination, data []byte) (any, error) {
	store := person(r).saved
	if !to.Elsewhere {
		return store.NewDocument(to.Folder, to.Name, data)
	}
	dir, _, err := store.DocumentFile(to.Folder, false)
	if err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(r.Context(), "/usr/bin/osascript", "-e", savePanel, dir, filepath.Base(to.Name)).Output()
	if err != nil {
		return nil, errors.New("could not open the Mac save dialog")
	}
	path := strings.TrimSuffix(string(out), "\n")
	if path == "" {
		return map[string]bool{"cancelled": true}, nil
	}
	if filepath.Ext(path) == "" {
		path += filepath.Ext(to.Name)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return nil, errors.New("that file already exists. Choose a new name")
	}
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	return map[string]string{"path": path}, nil
}

func (s *Server) apiDocument(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		destination
		ID, Action, Text, MapFolder string
		IDs                         []string
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	store := person(r).saved
	switch req.Action {
	case "folder":
		return store.SaveFolder(userdata.Folder{Name: req.Name, Parent: req.Folder})
	case "star", "move", "rename":
		return store.ChangeDocument(req.ID, req.Action, req.Folder, req.Name)
	case "finder", "open":
		path, _, err := store.DocumentFile(req.ID, false)
		if err != nil {
			return nil, err
		}
		args := []string{"-a", "Finder", path}
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("file no longer exists")
		} else if !info.IsDir() {
			if req.Action == "finder" {
				args = []string{"-R", path}
			} else {
				switch strings.ToLower(filepath.Ext(path)) {
				case ".txt", ".md", ".markdown", ".json", ".geojson", ".gpx", ".csv", ".tsv":
					args = []string{"-a", "TextEdit", path}
				case ".pdf", ".png", ".jpeg", ".jpg":
					args = []string{"-a", "Preview", path}
				default:
					return nil, errors.New("open this file from Finder")
				}
			}
		}
		return true, exec.CommandContext(r.Context(), "/usr/bin/open", args...).Run()
	case "calculation":
		return store.CalculationFromText(req.ID)
	case "copy":
		if !req.Elsewhere {
			return store.CopyDocument(req.ID, req.Folder, req.Name)
		}
		_, data, err := store.DocumentFile(req.ID, true)
		if err != nil {
			return nil, err
		}
		return saveDocument(r, req.destination, data)
	case "plan":
		if req.Elsewhere && (strings.HasSuffix(req.Name, userdata.CoverageExt) || strings.HasSuffix(req.Name, userdata.PlantingExt)) && json.Valid([]byte(req.Text)) {
			return saveDocument(r, req.destination, []byte(req.Text))
		}
	case "text":
		switch strings.ToLower(filepath.Ext(req.Name)) {
		case ".txt", ".md", ".markdown", ".tsv", ".csv":
			return saveDocument(r, req.destination, []byte(req.Text))
		}
	case "gpx", "geojson":
		features, err := person(r).saved.MapFeatures(req.IDs, req.MapFolder)
		if err != nil {
			return nil, err
		}
		if len(features) == 0 {
			return nil, errors.New("there is nothing to export")
		}
		write := userdata.WriteGeoJSON
		if req.Action == "gpx" {
			write = userdata.WriteGPX
		}
		var buf bytes.Buffer
		if err := write(&buf, features); err != nil {
			return nil, err
		}
		return saveDocument(r, req.destination, buf.Bytes())
	}
	return nil, errors.New("unknown document action or file type")
}

// Reader PDFs are temporary inputs, even on cancellation. No copy of a
// library book is stored just to count or extract pages.
func (s *Server) apiDocumentPDF(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	var data []byte
	var err error
	store := person(r).saved
	switch {
	case q.Get("id") != "":
		_, data, err = store.DocumentFile(q.Get("id"), true)
	case q.Get("asset") != "":
		_, data, err = store.DocumentFile(q.Get("asset"), true)
	default:
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<20))
	}
	if err != nil || http.DetectContentType(data) != "application/pdf" {
		return nil, errors.New("choose a PDF up to 128 MB")
	}
	dir, err := os.MkdirTemp("", "ark-pages-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	src, out := filepath.Join(dir, "source.pdf"), filepath.Join(dir, "pages.pdf")
	if err = os.WriteFile(src, data, 0600); err != nil {
		return nil, err
	}
	if !q.Has("pages") {
		count, err := pdfOutput(r.Context(), src, 0)
		if err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(strings.TrimSpace(string(count)))
		return map[string]int{"pages": n}, err
	}
	var pages []int
	if json.Unmarshal([]byte(q.Get("pages")), &pages) != nil || len(pages) == 0 || len(pages) > 5000 {
		return nil, errors.New("choose 1 to 5,000 pages")
	}
	name := q.Get("name")
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		return nil, errors.New("use a PDF filename")
	}
	if _, err = runPDF(r.Context(), src, "extract", out, q.Get("pages"), q.Get("credit")); err != nil {
		return nil, err
	}
	data, err = os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	return saveDocument(r, destination{name, q.Get("folder"), q.Get("elsewhere") == "true"}, data)
}
