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

const (
	maxHistory       = 5000
	maxPlaces        = 3000
	maxConversations = 300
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
	ID       string    `json:"id"`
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

// Folder groups bookmarks. Folders can sit inside other folders.
type Folder struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Parent string `json:"parent,omitempty"`
}

type ConversationInfo struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Updated  time.Time `json:"updated"`
	Messages int       `json:"messages"`
	Unread   bool      `json:"unread,omitempty"` // an answer arrived that hasn't been seen
	Folder   string    `json:"folder,omitempty"`
}

type Conversation struct {
	ConversationInfo
	Model string            `json:"model,omitempty"`
	Chat  []json.RawMessage `json:"chat"`
}

type Store struct {
	dir string

	mu          sync.Mutex
	dirty       bool
	seq         int64
	history     []Visit
	places      map[string]Place
	bookmarks   []Bookmark
	folders     []Folder
	chatFolders []Folder // folders for conversations, apart from those for bookmarks

	mapsLoaded bool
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
	s := &Store{dir: dir, places: map[string]Place{}}
	var h struct {
		Visits []Visit          `json:"visits"`
		Places map[string]Place `json:"places"`
	}
	readJSON(filepath.Join(dir, "history.json"), &h)
	s.history = h.Visits
	if h.Places != nil {
		s.places = h.Places
	}
	readJSON(filepath.Join(dir, "bookmarks.json"), &s.bookmarks)
	readJSON(filepath.Join(dir, "folders.json"), &s.folders)
	readJSON(filepath.Join(dir, "conversations", "folders.json"), &s.chatFolders)
	return s
}

func (s *Store) newID(prefix string) string {
	s.seq++
	return fmt.Sprintf("%s%x-%x", prefix, time.Now().UnixNano(), s.seq)
}

// Flush writes reading history. It is batched so scrolling doesn't wear a drive.
func (s *Store) Flush() error {
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	s.dirty = false
	data := struct {
		Visits []Visit          `json:"visits"`
		Places map[string]Place `json:"places"`
	}{append([]Visit(nil), s.history...), map[string]Place{}}
	for k, v := range s.places {
		data.Places[k] = v
	}
	s.mu.Unlock()
	return writeJSON(filepath.Join(s.dir, "history.json"), data)
}

// Visit records opening a page; revisiting the latest page just refreshes it.
func (s *Store) Visit(link, title, book string) error {
	if !validLink(link) {
		return errors.New("not a library link")
	}
	link = StableLink(link)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.dirty = true
	if n := len(s.history); n > 0 && s.history[n-1].Link == link {
		s.history[n-1].At = now
		if title != "" {
			s.history[n-1].Title = title
		}
		return nil
	}
	s.history = append(s.history, Visit{ID: s.newID("v"), Link: link, Title: title, Book: book, At: now})
	if len(s.history) > maxHistory {
		s.history = s.history[len(s.history)-maxHistory:]
	}
	return nil
}

// SetPlace remembers how far through a page the reader got.
func (s *Store) SetPlace(link string, p Place) {
	if !validLink(link) {
		return
	}
	link = StableLink(link)
	p.Fraction = min(max(p.Fraction, 0), 1)
	p.At = time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.places[link] = p
	s.dirty = true
	if len(s.places) > maxPlaces {
		var oldest string
		for k, v := range s.places {
			if oldest == "" || v.At.Before(s.places[oldest].At) {
				oldest = k
			}
		}
		delete(s.places, oldest)
	}
}

func (s *Store) Place(link string) (Place, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.places[StableLink(link)]
	return p, ok
}

// History lists visits newest first, optionally filtered by words in the title.
func (s *Store) History(q string, limit int) []Visit {
	q = strings.ToLower(strings.TrimSpace(q))
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Visit{}
	for i := len(s.history) - 1; i >= 0 && len(out) < limit; i-- {
		v := s.history[i]
		if q != "" && !strings.Contains(strings.ToLower(v.Title+" "+v.Book), q) {
			continue
		}
		if p, ok := s.places[v.Link]; ok {
			v.Fraction, v.Section = p.Fraction, p.Section
		}
		out = append(out, v)
	}
	return out
}

func (s *Store) RemoveVisit(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, v := range s.history {
		if v.ID == id {
			s.history = append(s.history[:i], s.history[i+1:]...)
			s.dirty = true
			return
		}
	}
}

func (s *Store) ClearHistory() error {
	s.mu.Lock()
	s.history, s.places, s.dirty = nil, map[string]Place{}, true
	s.mu.Unlock()
	return s.Flush()
}

func (s *Store) Bookmarks() []Bookmark {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]Bookmark{}, s.bookmarks...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// SaveBookmark adds a bookmark, or replaces the one with the same ID.
func (s *Store) SaveBookmark(b Bookmark) (Bookmark, error) {
	if !validLink(b.Link) {
		return b, errors.New("not a library link")
	}
	b.Link = StableLink(b.Link)
	b.Fraction = min(max(b.Fraction, 0), 1)
	s.mu.Lock()
	b.At = time.Now()
	found := false
	for i := range s.bookmarks {
		if b.ID != "" && s.bookmarks[i].ID == b.ID {
			s.bookmarks[i], found = b, true
		}
	}
	if !found {
		b.ID = s.newID("b")
		s.bookmarks = append(s.bookmarks, b)
	}
	data := append([]Bookmark{}, s.bookmarks...)
	s.mu.Unlock()
	return b, writeJSON(filepath.Join(s.dir, "bookmarks.json"), data)
}

func (s *Store) RemoveBookmark(id string) error {
	s.mu.Lock()
	kept := []Bookmark{}
	for _, b := range s.bookmarks {
		if b.ID != id {
			kept = append(kept, b)
		}
	}
	s.bookmarks = kept
	s.mu.Unlock()
	return writeJSON(filepath.Join(s.dir, "bookmarks.json"), kept)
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

// Folders lists bookmark folders by name.
func (s *Store) Folders() []Folder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return folderSet(s.folders).sorted()
}

func (s *Store) saveOrganizationLocked() error {
	folders, marks := append([]Folder{}, s.folders...), append([]Bookmark{}, s.bookmarks...)
	if err := writeJSON(filepath.Join(s.dir, "folders.json"), folders); err != nil {
		return err
	}
	return writeJSON(filepath.Join(s.dir, "bookmarks.json"), marks)
}

// SaveFolder creates a bookmark folder, or renames or moves the one with this ID.
func (s *Store) SaveFolder(f Folder) (Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := (*folderSet)(&s.folders).save(f, func() string { return s.newID("f") })
	if err != nil {
		return f, err
	}
	return f, s.saveOrganizationLocked()
}

// RemoveFolder deletes a folder. What it held moves up one level.
func (s *Store) RemoveFolder(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	parent, ok := (*folderSet)(&s.folders).remove(id)
	if !ok {
		return nil
	}
	for i := range s.bookmarks {
		if s.bookmarks[i].Folder == id {
			s.bookmarks[i].Folder = parent
		}
	}
	return s.saveOrganizationLocked()
}

// MoveBookmarks files bookmarks in a folder; "" means no folder.
func (s *Store) MoveBookmarks(ids []string, folder string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if folder != "" && folderSet(s.folders).find(folder) == nil {
		return errors.New("that folder no longer exists")
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for i := range s.bookmarks {
		if want[s.bookmarks[i].ID] {
			s.bookmarks[i].Folder = folder
		}
	}
	return s.saveOrganizationLocked()
}

var conversationID = regexp.MustCompile(`^[a-z0-9-]{6,48}$`)

func (s *Store) conversationDir() string { return filepath.Join(s.dir, "conversations") }

func (s *Store) Conversations() []ConversationInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []ConversationInfo{}
	readJSON(filepath.Join(s.conversationDir(), "index.json"), &out)
	return out
}

func (s *Store) writeIndex(list []ConversationInfo) error {
	sort.SliceStable(list, func(i, j int) bool { return list[i].Updated.After(list[j].Updated) })
	for len(list) > maxConversations {
		os.Remove(filepath.Join(s.conversationDir(), list[len(list)-1].ID+".json"))
		list = list[:len(list)-1]
	}
	return writeJSON(filepath.Join(s.conversationDir(), "index.json"), list)
}

func (s *Store) SaveConversation(c Conversation) error {
	if !conversationID.MatchString(c.ID) {
		return errors.New("bad conversation id")
	}
	if c.Updated.IsZero() { // a caller that only marks it read keeps its place in the list
		c.Updated = time.Now()
	}
	c.Messages = len(c.Chat)
	if err := writeJSON(filepath.Join(s.conversationDir(), c.ID+".json"), c); err != nil {
		return err
	}
	list := s.Conversations()
	s.mu.Lock()
	defer s.mu.Unlock()
	next := []ConversationInfo{c.ConversationInfo}
	for _, x := range list {
		if x.ID != c.ID {
			next = append(next, x)
		}
	}
	return s.writeIndex(next)
}

func (s *Store) Conversation(id string) (*Conversation, error) {
	if !conversationID.MatchString(id) {
		return nil, errors.New("bad conversation id")
	}
	var c Conversation
	readJSON(filepath.Join(s.conversationDir(), id+".json"), &c)
	if c.ID != id {
		return nil, errors.New("that conversation wasn't found")
	}
	return &c, nil
}

func (s *Store) DeleteConversation(id string) error {
	if !conversationID.MatchString(id) {
		return errors.New("bad conversation id")
	}
	list := s.Conversations()
	s.mu.Lock()
	defer s.mu.Unlock()
	os.Remove(filepath.Join(s.conversationDir(), id+".json"))
	os.Remove(filepath.Join(s.conversationDir(), id+".json.bak"))
	next := []ConversationInfo{}
	for _, x := range list {
		if x.ID != id {
			next = append(next, x)
		}
	}
	return s.writeIndex(next)
}

// ChatFolders lists the folders conversations are kept in, by name.
func (s *Store) ChatFolders() []Folder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return folderSet(s.chatFolders).sorted()
}

// HasChatFolder reports whether a conversation folder exists.
func (s *Store) HasChatFolder(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return folderSet(s.chatFolders).find(id) != nil
}

// SaveChatFolder creates a conversation folder, or renames or moves one.
func (s *Store) SaveChatFolder(f Folder) (Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := (*folderSet)(&s.chatFolders).save(f, func() string { return s.newID("cf") })
	if err != nil {
		return f, err
	}
	return f, writeJSON(filepath.Join(s.conversationDir(), "folders.json"), s.chatFolders)
}

// RemoveChatFolder deletes a conversation folder and returns the folder it
// was in. The folders inside it move up; the caller moves its conversations.
func (s *Store) RemoveChatFolder(id string) (parent string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	parent, ok := (*folderSet)(&s.chatFolders).remove(id)
	if !ok {
		return "", nil
	}
	return parent, writeJSON(filepath.Join(s.conversationDir(), "folders.json"), s.chatFolders)
}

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
