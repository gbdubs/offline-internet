package userdata

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	sheetExt     = ".calc.txt"
	markExt      = ".bookmark.json"
	mapExt       = ".ark.geojson"
	chatExt      = ".chat.json"
	viewExt      = ".view.json"
	layoutExt    = ".document.json"
	equipmentExt = ".equipment.json"
	CoverageExt  = ".coverage.json"
	PlantingExt  = ".planting.json"
)

// The files contain the work. The private index keeps Ark references across
// Finder renames (file number) and editor replacements (same path).
type fileTag struct {
	ID      string
	Inode   uint64
	Chat    string `json:",omitempty"`
	Starred bool   `json:",omitempty"`
	Title   string `json:",omitempty"` // only when a title isn't a usable filename
}

type documentIndex struct {
	Migrated    bool
	Portable    bool
	PlanImports map[string]bool
	ActiveView  string
	Print       PrintSettings
	Tags        map[string]fileTag
}

type Document struct {
	ID       string    `json:"id"`
	Path     string    `json:"path"`
	Folder   string    `json:"folder,omitempty"`
	Kind     string    `json:"kind"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Starred  bool      `json:"starred,omitempty"`
}

type documents struct {
	*os.Root
	store *Store
	index documentIndex
	files map[string]Document
}

func (s *Store) DocumentsDir() string { return filepath.Join(s.dir, "Ark Documents") }

func (d *documents) persist() error {
	return writeJSON(filepath.Join(d.store.dir, "documents.json"), d.index)
}

// Finder inserts " copy" or a number before the last extension, e.g.
// "Water.calc copy.txt". Keep the copy label in the displayed title.
var documentSuffix = regexp.MustCompile(`(?i)\.(calc|bookmark|ark|chat|view|document|equipment|coverage|planting)((?: (?:copy|[0-9]+))*)\.(txt|json|geojson)$`)

func documentName(path string) (title, kind string) {
	name := filepath.Base(path)
	if m := documentSuffix.FindStringSubmatch(name); m != nil {
		ext := strings.ToLower("." + m[1] + "." + m[3])
		switch ext {
		case sheetExt, markExt, mapExt, chatExt, viewExt, layoutExt, equipmentExt, CoverageExt, PlantingExt:
			return strings.TrimSuffix(name, m[0]) + m[2], ext
		}
	}
	ext := filepath.Ext(name)
	switch kind := strings.ToLower(ext); kind {
	case ".gpx", ".geojson":
		return strings.TrimSuffix(name, ext), kind
	}
	return name, "file"
}

func documentKind(path string, dir bool) string {
	if dir {
		return "folder"
	}
	_, kind := documentName(path)
	return kind
}

func (f Document) isMap() bool {
	return f.Kind == mapExt || f.Kind == ".gpx" || f.Kind == ".geojson"
}

// Never mark an unreadable collection as successfully imported. Decode
// the backup into a fresh value so a partial decode cannot leak into it.
func readCollection[T any](path string, dest *T) error {
	var problem error
	for _, p := range []string{path, path + ".bak"} {
		b, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			continue
		}
		var value T
		if err == nil {
			err = json.Unmarshal(b, &value)
		}
		if err == nil {
			*dest = value
			return nil
		}
		problem = fmt.Errorf("cannot read %s: %w", filepath.Base(p), err)
	}
	return problem
}

func (s *Store) documentsLocked() (*documents, error) {
	dir := s.DocumentsDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil, errors.New("Ark Documents must be a real folder")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	d := &documents{Root: root, store: s}
	path := filepath.Join(s.dir, "documents.json")
	if err := readCollection(path, &d.index); err != nil {
		root.Close()
		return nil, err
	}
	if d.index.Tags == nil {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			root.Close()
			return nil, errors.New("cannot read the Documents index")
		}
		d.index.Tags = map[string]fileTag{}
	}
	err = d.scan()
	if err == nil && !d.index.Migrated {
		err = d.upgrade()
	}
	if err == nil && !d.index.Portable {
		err = d.upgradeProjects()
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	return d, nil
}

func (d *documents) scan() error {
	old := d.index.Tags
	byNumber := map[uint64]string{}
	for path, t := range old {
		if t.Inode != 0 {
			byNumber[t.Inode] = path
		}
	}
	next := map[string]fileTag{}
	d.files = map[string]Document{}
	err := fs.WalkDir(d.FS(), ".", func(path string, e fs.DirEntry, err error) error {
		if path != "." && os.IsNotExist(err) {
			return nil
		} // Finder moved an entry during the scan
		if err != nil {
			return err
		}
		if path == "." {
			return nil
		}
		if strings.HasPrefix(e.Name(), ".") || !utf8.ValidString(e.Name()) || strings.Count(path, "/") > 64 {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !e.IsDir() && !e.Type().IsRegular() {
			return nil
		}
		info, err := e.Info()
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil
		}
		n := uint64(info.Sys().(*syscall.Stat_t).Ino)
		kind := documentKind(path, e.IsDir())
		prior := path
		if p := byNumber[n]; p != "" && p != path && old[path].ID == "" {
			if prev, err := d.Lstat(p); os.IsNotExist(err) || (err == nil && os.SameFile(prev, info) && strings.EqualFold(p, path)) {
				prior = p
			}
		}
		t := old[prior]
		if t.ID == "" || d.files[t.ID].ID != "" || documentKind(prior, e.IsDir()) != kind {
			t = fileTag{ID: d.store.newID("d")}
		}
		if filepath.Base(prior) != e.Name() {
			t.Title = ""
		}
		t.Inode = n
		next[path] = t
		d.files[t.ID] = Document{t.ID, path, next[filepath.Dir(path)].ID, kind, info.Size(), info.ModTime().UTC(), t.Starred}
		return nil
	})
	if err != nil {
		return err
	}
	d.index.Tags = next
	if !maps.Equal(next, old) {
		d.store.mapsLoaded = false
		return d.persist()
	}
	return nil
}

func (d *documents) folders() folderSet {
	fs := folderSet{}
	for _, f := range d.files {
		if f.Kind == "folder" {
			fs = append(fs, Folder{f.ID, filepath.Base(f.Path), f.Folder})
		}
	}
	return fs.sorted()
}

func (d *documents) folder(id string) (string, error) {
	if id == "" {
		return ".", nil
	}
	if f := d.files[id]; f.Kind == "folder" {
		return f.Path, nil
	}
	return "", errors.New("that folder no longer exists")
}

func usableName(name string) bool {
	return name != "" && len(name) <= 255 && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/:\\") && strings.IndexFunc(name, unicode.IsControl) < 0 && utf8.ValidString(name)
}

func fileStem(title string) string {
	name := strings.TrimLeft(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("/:\\", r) {
			return '-'
		}
		return r
	}, title), ". ")
	if name == "" {
		name = "Untitled"
	}
	return cut(name, 200)
}

func (d *documents) target(folder, name string) (string, error) {
	dir, err := d.folder(folder)
	if err != nil {
		return "", err
	}
	if !usableName(name) {
		return "", errors.New("choose a shorter file name without a leading dot, colon or slash")
	}
	path := filepath.Join(dir, name)
	if strings.Count(path, "/") > 64 {
		return "", errors.New("too many nested folders")
	}
	return path, nil
}

func (d *documents) available(path, old string) error {
	if path == old {
		return nil
	}
	if _, err := d.Lstat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("that name is taken. Choose another name")
}

func (d *documents) unique(folder, title, ext, old string) (string, error) {
	stem := fileStem(title)
	for i := 1; i <= 10000; i++ {
		name := stem
		if i > 1 {
			name += fmt.Sprintf(" %d", i)
		}
		p, err := d.target(folder, name+ext)
		if err != nil {
			return "", err
		}
		if p == old {
			return p, nil
		}
		if _, err := d.Lstat(p); os.IsNotExist(err) {
			return p, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("too many copies")
}

func (d *documents) title(f Document) string {
	if t := d.index.Tags[f.Path].Title; t != "" {
		return t
	}
	title, _ := documentName(f.Path)
	return title
}

func (d *documents) read(f Document, limit int64) ([]byte, error) {
	info, err := d.Lstat(f.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("missing or oversized document")
	}
	file, err := d.Open(f.Path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("document too large")
	}
	return data, err
}

// Include the filename so a stale editor cannot silently undo a Finder
// rename. Moving the file to another directory preserves the revision.
func revision(path string, data []byte) string {
	h := sha256.New()
	io.WriteString(h, filepath.Base(path)+"\x00")
	h.Write(data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (d *documents) check(f Document, rev string) error {
	if rev == "" {
		return nil
	}
	data, err := d.read(f, 64<<20)
	if err != nil || revision(f.Path, data) != rev {
		return errors.New("file changed on disk. Save a copy or reopen it")
	}
	return nil
}

// Commit a complete file. New destinations never replace existing files.
// Reserve the name exclusively first, including on exFAT without hard links.
func (d *documents) put(path string, tag fileTag, data []byte, rev string) error {
	old := d.files[tag.ID]
	tmp := filepath.Join(filepath.Dir(path), "."+d.store.newID("writing-"))
	f, err := d.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer d.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = d.check(old, rev); err != nil {
		return err
	}
	if old.Path != path {
		placeholder, err := d.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		placeholder.Close()
	}
	if err = d.Rename(tmp, path); err != nil {
		if old.Path != path {
			d.Remove(path)
		}
		return err
	}
	if old.Path != "" && old.Path != path {
		if err = d.Remove(old.Path); err != nil {
			return err
		}
		delete(d.index.Tags, old.Path)
	}
	info, err := d.Stat(path)
	if err != nil {
		return err
	}
	tag.Inode = uint64(info.Sys().(*syscall.Stat_t).Ino)
	d.index.Tags[path] = tag
	d.files[tag.ID] = Document{tag.ID, path, d.index.Tags[filepath.Dir(path)].ID, documentKind(path, false), info.Size(), info.ModTime().UTC(), tag.Starred}
	return d.persist()
}

func (d *documents) move(f Document, to string) error {
	if to == f.Path {
		return nil
	}
	if err := d.available(to, f.Path); err != nil {
		return err
	}
	if f.Kind == "folder" {
		for path := range d.index.Tags {
			if strings.HasPrefix(path, f.Path+"/") && strings.Count(to+strings.TrimPrefix(path, f.Path), "/") > 64 {
				return errors.New("too many nested folders")
			}
		}
	}
	if filepath.Dir(f.Path) != filepath.Dir(to) && (f.Kind == viewExt || f.Kind == layoutExt || f.Kind == equipmentExt || f.Kind == chatExt) {
		if data, err := d.read(f, 64<<20); err == nil {
			if adjusted := d.rebase(f, to, data); !bytes.Equal(data, adjusted) {
				return d.put(to, d.index.Tags[f.Path], adjusted, revision(f.Path, data))
			}
		}
	}
	if err := d.Rename(f.Path, to); err != nil {
		return err
	}
	for path, t := range maps.Clone(d.index.Tags) {
		if path == f.Path || strings.HasPrefix(path, f.Path+"/") {
			if path == f.Path && filepath.Base(path) != filepath.Base(to) {
				t.Title = ""
			}
			delete(d.index.Tags, path)
			d.index.Tags[to+strings.TrimPrefix(path, f.Path)] = t
		}
	}
	if err := d.persist(); err != nil {
		return err
	}
	return d.scan()
}

func (d *documents) remove(id, kind string) error {
	f := d.files[id]
	if f.Kind != kind {
		return errors.New("file no longer exists")
	}
	if err := d.Remove(f.Path); err != nil {
		return err
	}
	delete(d.index.Tags, f.Path)
	delete(d.files, id)
	return d.persist()
}

func (d *documents) saveFolder(f Folder) (Folder, error) {
	f.Name = strings.TrimSpace(f.Name)
	to, err := d.target(f.Parent, f.Name)
	if err != nil {
		return f, err
	}
	if f.ID != "" {
		old := d.files[f.ID]
		if old.Kind != "folder" || strings.HasPrefix(to, old.Path+"/") {
			return f, errors.New("invalid folder move")
		}
		return f, d.move(old, to)
	}
	f.ID = d.store.newID("d")
	return f, d.mkdir(f.ID, to)
}

func (d *documents) mkdir(id, path string) error {
	if err := d.Mkdir(path, 0700); err != nil {
		return err
	}
	d.index.Tags[path] = fileTag{ID: id}
	return d.scan()
}

// Removing a folder promotes every child. Check for collisions and unseen
// entries before moving anything. Never recursively delete a user's folder.
func (d *documents) promote(id string) error {
	f := d.files[id]
	if f.Kind != "folder" {
		return errors.New("folder not found")
	}
	entries, err := fs.ReadDir(d.FS(), f.Path)
	if err != nil {
		return err
	}
	var children []Document
	for _, e := range entries {
		child := d.files[d.index.Tags[filepath.Join(f.Path, e.Name())].ID]
		if child.ID == "" {
			return errors.New("this folder has hidden items. Organize it in Finder")
		}
		if err := d.available(filepath.Join(filepath.Dir(f.Path), e.Name()), ""); err != nil {
			return err
		}
		children = append(children, child)
	}
	for _, c := range children {
		if err := d.move(c, filepath.Join(filepath.Dir(f.Path), filepath.Base(c.Path))); err != nil {
			return err
		}
	}
	return d.remove(id, "folder")
}

func (s *Store) Documents() ([]Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return nil, err
	}
	defer d.Close()
	files := slices.Collect(maps.Values(d.files))
	if files == nil {
		files = []Document{}
	}
	slices.SortFunc(files, func(a, b Document) int { return strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)) })
	return files, nil
}

func (s *Store) NewDocument(folder, name string, data []byte) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return Document{}, err
	}
	defer d.Close()
	path, err := d.target(folder, name)
	if err != nil {
		return Document{}, err
	}
	tag := fileTag{ID: s.newID("d")}
	err = d.put(path, tag, data, "")
	if d.files[tag.ID].isMap() {
		s.mapsLoaded = false
	}
	return d.files[tag.ID], err
}

func (s *Store) ChangeDocument(id, action, folder, name string) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return Document{}, err
	}
	defer d.Close()
	f, ok := d.files[id]
	if !ok {
		return f, errors.New("file no longer exists")
	}
	switch action {
	case "star":
		t := d.index.Tags[f.Path]
		t.Starred = !t.Starred
		d.index.Tags[f.Path] = t
		f.Starred = t.Starred
		return f, d.persist()
	case "move", "rename":
		if action == "move" {
			name = filepath.Base(f.Path)
		} else {
			folder = f.Folder
		}
		to, err := d.target(folder, name)
		if err != nil {
			return f, err
		}
		if documentKind(to, f.Kind == "folder") != f.Kind || strings.HasPrefix(to, f.Path+"/") {
			return f, errors.New("keep the original file type and choose a valid folder")
		}
		if err = d.move(f, to); err != nil {
			return f, err
		}
		s.mapsLoaded = false
		return d.files[id], nil
	}
	return f, errors.New("unknown document action")
}

// The old collections stay intact. Checkpoint each imported ID so an
// interrupted upgrade can resume without repeating completed work.
func (d *documents) upgrade() error {
	s := d.store
	var sheets []Sheet
	var marks []Bookmark
	if err := readCollection(filepath.Join(s.dir, "sheets.json"), &sheets); err != nil {
		return err
	}
	if err := readCollection(filepath.Join(s.dir, "bookmarks.json"), &marks); err != nil {
		return err
	}
	for _, path := range []string{"folders.json", "sheet-folders.json", "maps/folders.json"} {
		var folders folderSet
		if err := readCollection(filepath.Join(s.dir, path), &folders); err != nil {
			return err
		}
		if err := d.importFolders(folders); err != nil {
			return err
		}
	}
	add := func(tag fileTag, folder, name, ext string, data []byte, at time.Time) error {
		if d.files[tag.ID].ID != "" {
			return nil
		}
		if d.files[folder].Kind != "folder" {
			folder = ""
		}
		path, err := d.unique(folder, name, ext, "")
		if err != nil {
			return err
		}
		if fileStem(name) != name {
			tag.Title = name
		}
		if err = d.put(path, tag, data, ""); err != nil {
			return err
		}
		if !at.IsZero() {
			_ = d.Chtimes(path, at, at)
		}
		return nil
	}
	for _, sh := range sheets {
		if err := add(fileTag{ID: sh.ID, Chat: sh.Chat}, sh.Folder, sh.Title, sheetExt, []byte(sh.Text), sh.Updated); err != nil {
			return err
		}
	}
	for _, b := range marks {
		if err := add(fileTag{ID: b.ID}, b.Folder, b.Title, markExt, bookmarkBytes(b), b.At); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(s.mapDir())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !mapIDOK(id) || id == "views" || id == "folders" || !e.Type().IsRegular() {
			continue
		}
		var m Map
		if err := readCollection(s.mapPath(id), &m); err != nil {
			return err
		}
		if m.ID != id {
			continue
		}
		data, err := mapBytes(m)
		if err != nil {
			return err
		}
		if err = add(fileTag{ID: id}, m.Folder, m.Name, mapExt, data, m.Updated); err != nil {
			return err
		}
	}
	d.index.Migrated = true
	if err := d.persist(); err != nil {
		return err
	}
	return d.scan()
}

// DocumentFile resolves an opaque ID in this profile. Callers never supply
// a filesystem path. Only Finder gets paths; file contents go through Root.
func (s *Store) DocumentFile(id string, read bool) (string, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return "", nil, err
	}
	defer d.Close()
	if id == "" && !read {
		return d.Name(), nil, nil
	}
	f, ok := d.files[id]
	if !ok {
		return "", nil, errors.New("file no longer exists")
	}
	var data []byte
	if read {
		data, err = d.read(f, 128<<20)
	}
	return filepath.Join(d.Name(), f.Path), data, err
}

func (d *documents) importFolders(folders folderSet) error {
	var add func(Folder, int) error
	add = func(f Folder, depth int) error {
		if d.files[f.ID].ID != "" {
			return nil
		}
		if depth > 64 {
			return errors.New("too many nested folders")
		}
		if parent := folders.find(f.Parent); parent != nil {
			if err := add(*parent, depth+1); err != nil {
				return err
			}
		} else {
			f.Parent = ""
		}
		p, err := d.unique(f.Parent, f.Name, "", "")
		if err != nil {
			return err
		}
		return d.mkdir(f.ID, p)
	}
	for _, f := range folders {
		if err := add(f, 1); err != nil {
			return err
		}
	}
	return nil
}

// VisitDocuments takes one profile snapshot per search. Release the store
// lock before any expensive PDF or office text extraction.
func (s *Store) VisitDocuments(visit func(Document, func() ([]byte, error)) bool) error {
	s.mu.Lock()
	d, err := s.documentsLocked()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	defer d.Close()
	files := slices.Collect(maps.Values(d.files))
	slices.SortFunc(files, func(a, b Document) int { return strings.Compare(a.Path, b.Path) })
	for _, f := range files {
		if f.Kind != "folder" && !visit(f, func() ([]byte, error) { return d.read(f, 64<<20) }) {
			break
		}
	}
	return nil
}
