package server

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

// flushSaved writes reading history periodically instead of on every scroll.
func (s *Server) flushSaved() {
	for range time.Tick(5 * time.Second) {
		s.flushProfiles()
	}
}

// currentLink returns the installed release's link and icon, and whether
// the content is in this library.
func (s *Server) currentLink(link string, stems map[string]kiwix.Book) (string, string, bool) {
	if strings.HasPrefix(link, "ark://") {
		return link, "", true
	}
	if strings.HasPrefix(link, "/files/") {
		rel := strings.TrimPrefix(link, "/files/")
		if i := strings.IndexAny(rel, "?#"); i >= 0 {
			rel = rel[:i]
		}
		// Links from the reader or a pasted address can be URL-escaped.
		rel, err := url.PathUnescape(rel)
		if err != nil || !filepath.IsLocal(rel) {
			return link, "", false
		}
		_, err = os.Stat(s.Lib.Path("content", rel))
		return link, "", err == nil
	}
	rest := strings.TrimPrefix(link, "/kiwix/content/")
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	book, ok := stems[rest[:end]]
	if !ok {
		return link, "", false
	}
	return "/kiwix/content/" + book.Name + rest[end:], book.Icon, true
}

func (s *Server) bookStems() map[string]kiwix.Book {
	out := map[string]kiwix.Book{}
	for _, b := range s.Kiwix.Books() {
		out[userdata.BookStem(b.Name)] = b
	}
	return out
}

// bookTitle names the collection a library link belongs to.
func (s *Server) bookTitle(link string) string {
	rest := strings.TrimPrefix(userdata.StableLink(link), "/kiwix/content/")
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	for _, b := range s.Kiwix.Books() {
		if userdata.BookStem(b.Name) == rest {
			return b.Title
		}
	}
	return ""
}

func (s *Server) apiHistory(w http.ResponseWriter, r *http.Request) (any, error) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 300
	}
	stems := s.bookStems()
	type row struct {
		userdata.Visit
		Icon      string `json:"icon,omitempty"`
		Available bool   `json:"available"`
	}
	items := []row{}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	store := person(r).saved
	visits := store.HistoryPage(r.URL.Query().Get("q"), offset, limit+1)
	for _, v := range visits[:min(len(visits), limit)] {
		link, icon, ok := s.currentLink(v.Link, stems)
		v.Link = link
		items = append(items, row{v, icon, ok})
	}
	used, mb := store.HistorySize()
	return map[string]any{"items": items, "more": len(visits) > limit, "keep": !s.historyOff(r), "usedBytes": used, "limitMB": mb}, nil
}

func (s *Server) apiVisit(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Link, Title, Book string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if s.historyOff(r) {
		return map[string]bool{"ok": true}, nil
	}
	if req.Book == "" {
		req.Book = s.bookTitle(req.Link)
	}
	return map[string]bool{"ok": true}, person(r).saved.Visit(req.Link, req.Title, req.Book)
}

func (s *Server) apiVisitedLinks(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Links []string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Links) > 1000 {
		return nil, errors.New("too many links")
	}
	return person(r).saved.VisitedLinks(req.Links), nil
}

func (s *Server) apiSetPlace(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Link     string
		Fraction float64
		Section  string
		Page     int
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if !s.historyOff(r) {
		person(r).saved.SetPlace(req.Link, userdata.Place{Fraction: req.Fraction, Section: req.Section, Page: req.Page})
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiGetPlace(w http.ResponseWriter, r *http.Request) (any, error) {
	p, ok := person(r).saved.Place(r.URL.Query().Get("link"))
	return map[string]any{"found": ok, "place": p}, nil
}

func (s *Server) apiVisitRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID  string
		IDs []string
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.ID != "" {
		req.IDs = append(req.IDs, req.ID)
	}
	if len(req.IDs) == 0 {
		return nil, errors.New("select visits to remove")
	}
	return map[string]bool{"ok": true}, person(r).saved.RemoveVisits(req.IDs)
}

func (s *Server) apiHistoryClear(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		All     bool
		Minutes int
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.All && req.Minutes == 0 {
		return map[string]bool{"ok": true}, person(r).saved.ClearHistory()
	}
	if req.All || req.Minutes < 1 || req.Minutes > 100*365*24*60 {
		return nil, errors.New("choose all history or a time range up to 100 years")
	}
	since := time.Now().Add(-time.Duration(req.Minutes) * time.Minute)
	return map[string]bool{"ok": true}, person(r).saved.ClearHistorySince(since)
}

func (s *Server) apiHistorySettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Keep    *bool
		LimitMB *int
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.LimitMB != nil {
		if err := person(r).saved.SetHistoryLimit(*req.LimitMB); err != nil {
			return nil, err
		}
	}
	if req.Keep == nil {
		return map[string]bool{"ok": true}, nil
	}
	return map[string]bool{"ok": true}, s.updateProfiles(func(list *[]profile) error {
		for i, p := range *list {
			if p.ID == person(r).id {
				(*list)[i].NoHistory = !*req.Keep
			}
		}
		return nil
	})
}

func (s *Server) apiBookmarks(w http.ResponseWriter, r *http.Request) (any, error) {
	stems := s.bookStems()
	type row struct {
		userdata.Bookmark
		Icon      string `json:"icon,omitempty"`
		Available bool   `json:"available"`
	}
	items := []row{}
	marks, folders, err := person(r).saved.BookmarkFiles()
	if err != nil {
		return nil, err
	}
	for _, b := range marks {
		link, icon, ok := s.currentLink(b.Link, stems)
		b.Link = link
		items = append(items, row{b, icon, ok})
	}
	return map[string]any{"items": items, "folders": folders}, nil
}

func (s *Server) apiFolderSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var f userdata.Folder
	if err := decode(r, &f); err != nil {
		return nil, err
	}
	return person(r).saved.SaveFolder(f)
}

func (s *Server) apiFolderRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).saved.RemoveFolder(req.ID)
}

func (s *Server) apiBookmarkMove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs    []string `json:"ids"`
		Folder string   `json:"folder"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).saved.MoveBookmarks(req.IDs, req.Folder)
}

func (s *Server) apiBookmarkSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var b userdata.Bookmark
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if b.Book == "" && !strings.HasPrefix(b.Link, "ark://") {
		b.Book = s.bookTitle(b.Link)
	}
	return person(r).saved.SaveBookmark(b)
}

func (s *Server) apiBookmarkRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).saved.RemoveBookmark(req.ID)
}

func (s *Server) apiConversations(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{"items": person(r).chats.List(), "folders": person(r).saved.ChatFolders()}, nil
}

func (s *Server) apiConversation(w http.ResponseWriter, r *http.Request) (any, error) {
	return person(r).chats.View(r.PathValue("id"))
}

func (s *Server) apiConversationDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	person(r).chats.Forget(r.PathValue("id"))
	return map[string]bool{"ok": true}, person(r).saved.DeleteConversation(r.PathValue("id"))
}
