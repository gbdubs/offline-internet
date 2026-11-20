package server

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

// flushSaved writes reading history periodically instead of on every scroll.
func (s *Server) flushSaved() {
	for range time.Tick(5 * time.Second) {
		_ = s.Saved.Flush()
	}
}

// currentLink maps a saved link onto whatever release of its archive is
// installed now. ok is false if the content isn't in this library.
func (s *Server) currentLink(link string, stems map[string]string) (string, bool) {
	if strings.HasPrefix(link, "/files/") {
		rel := strings.TrimPrefix(link, "/files/")
		if i := strings.IndexAny(rel, "?#"); i >= 0 {
			rel = rel[:i]
		}
		_, err := os.Stat(s.Lib.Path("content", rel))
		return link, err == nil
	}
	rest := strings.TrimPrefix(link, "/kiwix/content/")
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	name, ok := stems[rest[:end]]
	if !ok {
		return link, false
	}
	return "/kiwix/content/" + name + rest[end:], true
}

func (s *Server) bookStems() map[string]string {
	out := map[string]string{}
	for _, b := range s.Kiwix.Books() {
		out[userdata.BookStem(b.Name)] = b.Name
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
		Available bool `json:"available"`
	}
	items := []row{}
	for _, v := range s.Saved.History(r.URL.Query().Get("q"), limit) {
		link, ok := s.currentLink(v.Link, stems)
		v.Link = link
		items = append(items, row{v, ok})
	}
	return map[string]any{"items": items, "keep": !s.Lib.Settings().NoHistory}, nil
}

func (s *Server) apiVisit(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Link, Title, Book string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if s.Lib.Settings().NoHistory {
		return map[string]bool{"ok": true}, nil
	}
	if req.Book == "" {
		req.Book = s.bookTitle(req.Link)
	}
	return map[string]bool{"ok": true}, s.Saved.Visit(req.Link, req.Title, req.Book)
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
	if !s.Lib.Settings().NoHistory {
		s.Saved.SetPlace(req.Link, userdata.Place{Fraction: req.Fraction, Section: req.Section, Page: req.Page})
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiGetPlace(w http.ResponseWriter, r *http.Request) (any, error) {
	p, ok := s.Saved.Place(r.URL.Query().Get("link"))
	return map[string]any{"found": ok, "place": p}, nil
}

func (s *Server) apiVisitRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	s.Saved.RemoveVisit(req.ID)
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiHistoryClear(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]bool{"ok": true}, s.Saved.ClearHistory()
}

func (s *Server) apiHistorySettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Keep bool }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.Lib.UpdateSettings(func(st *library.Settings) { st.NoHistory = !req.Keep })
}

func (s *Server) apiBookmarks(w http.ResponseWriter, r *http.Request) (any, error) {
	stems := s.bookStems()
	type row struct {
		userdata.Bookmark
		Available bool `json:"available"`
	}
	items := []row{}
	for _, b := range s.Saved.Bookmarks() {
		link, ok := s.currentLink(b.Link, stems)
		b.Link = link
		items = append(items, row{b, ok})
	}
	return map[string]any{"items": items, "folders": s.Saved.Folders()}, nil
}

func (s *Server) apiFolderSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var f userdata.Folder
	if err := decode(r, &f); err != nil {
		return nil, err
	}
	return s.Saved.SaveFolder(f)
}

func (s *Server) apiFolderRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.Saved.RemoveFolder(req.ID)
}

func (s *Server) apiBookmarkMove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs    []string `json:"ids"`
		Folder string   `json:"folder"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.Saved.MoveBookmarks(req.IDs, req.Folder)
}

func (s *Server) apiBookmarkSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var b userdata.Bookmark
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if b.Book == "" {
		b.Book = s.bookTitle(b.Link)
	}
	return s.Saved.SaveBookmark(b)
}

func (s *Server) apiBookmarkRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ ID string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.Saved.RemoveBookmark(req.ID)
}

func (s *Server) apiConversations(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{"items": s.Saved.Conversations()}, nil
}

func (s *Server) apiConversation(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.Saved.Conversation(r.PathValue("id"))
}

func (s *Server) apiConversationSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var c userdata.Conversation
	if err := decode(r, &c); err != nil {
		return nil, err
	}
	c.ID = r.PathValue("id")
	return map[string]bool{"ok": true}, s.Saved.SaveConversation(c)
}

func (s *Server) apiConversationDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]bool{"ok": true}, s.Saved.DeleteConversation(r.PathValue("id"))
}
