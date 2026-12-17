// Package userdata keeps what belongs to the person using this Ark: reading
// history, places, bookmarks and Ask conversations. It is never included when
// an Ark is copied for someone else.
package userdata

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/internal/library"
)

type Visit struct {
	ID       string    `json:"id"`
	Link     string    `json:"link"`
	Title    string    `json:"title"`
	Book     string    `json:"book,omitempty"`
	At       time.Time `json:"at"`
	Fraction float64   `json:"fraction,omitempty"`
	Section  string    `json:"section,omitempty"`
}

type Place struct {
	Fraction float64   `json:"fraction"`
	Section  string    `json:"section,omitempty"`
	Page     int       `json:"page,omitempty"`
	At       time.Time `json:"at"`
}

type Bookmark struct {
	Revision string    `json:"revision,omitempty"`
	ID       string    `json:"id,omitempty"`
	Link     string    `json:"link"`
	Title    string    `json:"title"`
	Book     string    `json:"book,omitempty"`
	Section  string    `json:"section,omitempty"`
	Fraction float64   `json:"fraction,omitempty"`
	Page     int       `json:"page,omitempty"`
	Note     string    `json:"note,omitempty"`
	Folder   string    `json:"folder,omitempty"`
	At       time.Time `json:"at"`
}

// Folder groups documents. Folders can sit inside other folders.
type Folder struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Parent string `json:"parent,omitempty"`
}

type ConversationInfo struct {
	Revision string    `json:"-"`
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Updated  time.Time `json:"updated"`
	Messages int       `json:"messages"`
	Unread   bool      `json:"unread,omitempty"` // an answer arrived that hasn't been seen
	Folder   string    `json:"folder,omitempty"`
}

type Conversation struct {
	ConversationInfo
	Model      string            `json:"model,omitempty"`
	References map[string]string `json:"references,omitempty"` // cited file IDs to relative names on disk, current IDs on read
	Chat       []json.RawMessage `json:"chat"`
}

type Store struct {
	dir string

	mu        sync.Mutex
	seq       int64
	history   historyData
	chatCache map[string]cachedConversation

	mapsLoaded bool
	mapErr     error
	maps       []MapInfo
	mapFolders []Folder
	mapViews   MapViews
}

var versionRE = regexp.MustCompile(`^(/kiwix/content/[^/?#]+?)_\d{4}-\d{2}[a-z]?([/?#].*)?$`)

// StableLink removes an archive's release from a link, so history and bookmarks
// keep working after that archive is updated.
func StableLink(link string) string { return versionRE.ReplaceAllString(link, "$1$2") }

// BookStem is an archive name without its release.
func BookStem(name string) string {
	return strings.TrimPrefix(StableLink("/kiwix/content/"+name), "/kiwix/content/")
}

func validLink(link string) bool {
	return strings.HasPrefix(link, "/kiwix/content/") || strings.HasPrefix(link, "/files/")
}

// Screen bookmarks are portable Ark addresses. Only the interface knows the
// current routes and their allowed parameters. Keep history library-only.
var screenLink = regexp.MustCompile(`^ark://[a-z][a-z0-9-]*([/?][^[:space:]\\]*)?$`)

func validBookmark(link string) bool {
	return validLink(link) || screenLink.MatchString(link)
}

func readJSON(path string, v any) {
	for _, p := range []string{path, path + ".bak"} {
		if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, v) == nil {
			return
		}
	}
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if cur, err := os.ReadFile(path); err == nil && json.Valid(cur) {
		_ = library.WriteFileAtomic(path+".bak", cur)
	}
	return library.WriteFileAtomic(path, b)
}

// Open loads saved data; damaged files fall back to their backups.
func Open(dir string) *Store {
	s := &Store{dir: dir}
	path := filepath.Join(dir, "history.json")
	readJSON(path, &s.history)
	s.history.recount()
	// A backup from before byte limits may no longer fit.
	if info, err := os.Stat(path + ".bak"); err == nil && info.Size()+int64(s.history.size()) > int64(s.history.LimitMB)*1e6 {
		s.history.dirty, s.history.purgeBackup = true, true
	}

	return s
}

func (s *Store) newID(prefix string) string {
	s.seq++
	return fmt.Sprintf("%s%x-%x", prefix, time.Now().UnixNano(), s.seq)
}

func (s *Store) Bookmarks() []Bookmark {
	list, _, _ := s.BookmarkFiles()
	return list
}

func (s *Store) BookmarkFiles() ([]Bookmark, []Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return nil, nil, err
	}
	defer d.Close()
	list := []Bookmark{}
	for _, f := range d.files {
		if f.Kind != markExt {
			continue
		}
		data, err := d.read(f, 1<<20)
		var b Bookmark
		if err != nil || json.Unmarshal(data, &b) != nil || !validBookmark(b.Link) {
			continue
		}
		if b.Title == "" {
			b.Title = d.title(f)
		}
		if b.At.IsZero() {
			b.At = f.Modified
		}
		b.ID, b.Folder, b.Revision = f.ID, f.Folder, revision(f.Path, data)
		list = append(list, b)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].At.After(list[j].At) })
	return list, d.folders(), nil
}

func bookmarkBytes(b Bookmark) []byte {
	b.ID, b.Folder, b.Revision = "", "", ""
	data, _ := json.MarshalIndent(b, "", "  ")
	return data
}

func (s *Store) SaveBookmark(b Bookmark) (Bookmark, error) {
	if !validBookmark(b.Link) {
		return b, errors.New("invalid Ark bookmark")
	}
	b.Link = StableLink(b.Link)
	b.Fraction = min(max(b.Fraction, 0), 1)
	b.At = time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return b, err
	}
	defer d.Close()
	old := d.files[b.ID]
	tag := d.index.Tags[old.Path]
	var path string
	if b.ID == "" {
		b.ID = s.newID("b")
		tag.ID = b.ID
		path, err = d.unique(b.Folder, b.Title, markExt, "")
	} else {
		if old.Kind != markExt {
			return b, errors.New("bookmark no longer exists")
		}
		path, err = d.target(b.Folder, filepath.Base(old.Path))
	}
	if err != nil {
		return b, err
	}
	data := bookmarkBytes(b)
	if len(data) > 1<<20 {
		return b, errors.New("bookmark too large")
	}
	if err = d.put(path, tag, data, b.Revision); err != nil {
		return b, err
	}
	b.Revision = revision(path, data)
	return b, nil
}

func (s *Store) RemoveBookmark(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return err
	}
	defer d.Close()
	return d.remove(id, markExt)
}

// folderSet is a list of folders that can sit inside each other.
type folderSet []Folder

func (fs folderSet) sorted() []Folder {
	out := append([]Folder{}, fs...)
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func (fs folderSet) find(id string) *Folder {
	for i := range fs {
		if fs[i].ID == id {
			return &fs[i]
		}
	}
	return nil
}

// within reports whether id is folder or one of its descendants.
func (fs folderSet) within(id, folder string) bool {
	for hops := 0; id != "" && hops <= len(fs); hops++ {
		if id == folder {
			return true
		}
		f := fs.find(id)
		if f == nil {
			return false
		}
		id = f.Parent
	}
	return false
}

// save creates a folder, or renames or moves the one with this ID.
func (fs *folderSet) save(f Folder, newID func() string) (Folder, error) {
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" {
		return f, errors.New("give the folder a name")
	}
	if f.Parent != "" && fs.find(f.Parent) == nil {
		return f, errors.New("that folder no longer exists")
	}
	if cur := fs.find(f.ID); f.ID != "" && cur != nil {
		if fs.within(f.Parent, f.ID) {
			return f, errors.New("a folder can't go inside itself")
		}
		*cur = f
	} else {
		f.ID = newID()
		*fs = append(*fs, f)
	}
	return f, nil
}

// remove deletes a folder; the folders in it move up one level. It returns
// where the folder was, for moving what else it held.
func (fs *folderSet) remove(id string) (parent string, ok bool) {
	f := fs.find(id)
	if f == nil {
		return "", false
	}
	parent = f.Parent
	kept := (*fs)[:0]
	for _, x := range *fs {
		if x.ID == id {
			continue
		}
		if x.Parent == id {
			x.Parent = parent
		}
		kept = append(kept, x)
	}
	*fs = kept
	return parent, true
}

// Calculations, maps and bookmarks share the same real folders.
func (s *Store) Folders() []Folder {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return nil
	}
	defer d.Close()
	return d.folders()
}

func (s *Store) SaveFolder(f Folder) (Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return f, err
	}
	defer d.Close()
	s.mapsLoaded = false
	return d.saveFolder(f)
}

func (s *Store) RemoveFolder(id string) error { return s.RemoveMapFolder(id) }

func (s *Store) MoveBookmarks(ids []string, folder string) error {
	return s.moveFiles(ids, folder, markExt)
}

func (s *Store) moveFiles(ids []string, folder, kind string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return err
	}
	defer d.Close()
	if _, err := d.folder(folder); err != nil {
		return err
	}
	if kind == mapExt {
		s.mapsLoaded = false
	}
	for _, id := range ids {
		f := d.files[id]
		if f.Kind != kind && !(kind == mapExt && f.isMap()) {
			return errors.New("file no longer exists")
		}
		p, err := d.target(folder, filepath.Base(f.Path))
		if err != nil {
			return err
		}
		if err = d.move(f, p); err != nil {
			return err
		}
	}
	return nil
}

var conversationID = regexp.MustCompile(`^[a-z0-9-]{6,48}$`)

func (s *Store) conversationDir() string { return filepath.Join(s.dir, "conversations") }

// CopyIfMissing brings saved data along when an Ark lands, unless the
// destination already has its own.
func CopyIfMissing(from, to string) error {
	if _, err := os.Stat(to); err == nil {
		return nil
	}
	return filepath.Walk(from, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || strings.HasPrefix(fi.Name(), "._") {
			return nil
		}
		rel, _ := filepath.Rel(from, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return library.WriteFileAtomic(filepath.Join(to, rel), b)
	})
}
