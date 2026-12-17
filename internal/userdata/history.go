package userdata

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/library"
)

const (
	defaultHistoryMB = 10
	maxHistoryMB     = 1000
)

type historyData struct {
	Visits  []Visit          `json:"visits"`
	Places  map[string]Place `json:"places"`
	LimitMB int              `json:"limitMB"`

	placeOrder         []string // oldest first, like Visits
	bytes              int
	dirty, purgeBackup bool
}

// Count encoded bytes, including escaped strings, without serializing the
// whole history on every scroll. Each entry includes a trailing comma.
func jsonSize(v any) int {
	b, _ := json.Marshal(v)
	return len(b)
}

func placeSize(link string, p Place) int { return jsonSize(link) + 1 + jsonSize(p) + 1 }

func (h *historyData) recount() {
	if h.LimitMB <= 0 || h.LimitMB > maxHistoryMB {
		h.LimitMB = defaultHistoryMB
	}
	if h.Visits == nil {
		h.Visits = []Visit{}
	}
	if h.Places == nil {
		h.Places = map[string]Place{}
	}
	h.bytes = jsonSize(historyData{Visits: []Visit{}, Places: map[string]Place{}, LimitMB: h.LimitMB})
	for _, v := range h.Visits {
		h.bytes += jsonSize(v) + 1
	}
	h.placeOrder = nil
	for link, p := range h.Places {
		h.bytes += placeSize(link, p)
		h.placeOrder = append(h.placeOrder, link)
	}
	sort.Slice(h.placeOrder, func(i, j int) bool {
		return h.Places[h.placeOrder[i]].At.Before(h.Places[h.placeOrder[j]].At)
	})
	h.trim()
}

func (h *historyData) size() int {
	n := h.bytes
	if len(h.Visits) > 0 {
		n--
	}
	if len(h.Places) > 0 {
		n--
	}
	return n
}

func (h *historyData) trim() {
	for h.size() > h.LimitMB*1e6 {
		h.dirty, h.purgeBackup = true, true
		if len(h.placeOrder) > 0 {
			link := h.placeOrder[0]
			p := h.Places[link]
			if len(h.Visits) == 0 || p.At.Before(h.Visits[0].At) {
				h.bytes -= placeSize(link, p)
				delete(h.Places, link)
				h.placeOrder[0] = ""
				h.placeOrder = h.placeOrder[1:]
				continue
			}
		}
		h.bytes -= jsonSize(h.Visits[0]) + 1
		h.Visits[0] = Visit{}
		h.Visits = h.Visits[1:]
	}
}

func (s *Store) HistorySize() (used, limitMB int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.history.size(), s.history.LimitMB
}

func (s *Store) SetHistoryLimit(mb int) error {
	if mb < 1 || mb > maxHistoryMB {
		return errors.New("choose a history limit from 1 to 1000 MB")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history.LimitMB = mb
	s.history.recount()
	return s.saveHistory()
}

// Flush batches reading progress so scrolling doesn't wear a drive.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.history.dirty {
		return nil
	}
	return s.flushHistory()
}

// Deletions and limit changes must also invalidate the previous snapshot.
func (s *Store) saveHistory() error {
	s.history.dirty, s.history.purgeBackup = true, true
	return s.flushHistory()
}

func (s *Store) flushHistory() error {
	h := &s.history
	path := filepath.Join(s.dir, "history.json")
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	// Keep a recovery copy only when both files fit the budget.
	info, statErr := os.Stat(path)
	if h.purgeBackup || statErr != nil || info.Size()+int64(len(b)) > int64(h.LimitMB)*1e6 {
		if err := os.Remove(path + ".bak"); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else if old, err := os.ReadFile(path); err == nil && json.Valid(old) {
		_ = library.WriteFileAtomic(path+".bak", old)
	}
	if err := library.WriteFileAtomic(path, b); err != nil {
		return err
	}
	h.dirty, h.purgeBackup = false, false
	return nil
}

// Visit records opening a page. Revisiting the latest page just refreshes it.
func (s *Store) Visit(link, title, book string) error {
	if !validLink(link) {
		return errors.New("not a library link")
	}
	link = StableLink(link)
	s.mu.Lock()
	defer s.mu.Unlock()
	h := &s.history
	n := len(h.Visits)
	if n > 0 && h.Visits[n-1].Link == link {
		v := &h.Visits[n-1]
		h.bytes -= jsonSize(v) + 1
		v.At = time.Now()
		if title != "" {
			v.Title = title
		}
	} else {
		h.Visits = append(h.Visits, Visit{ID: s.newID("v"), Link: link, Title: title, Book: book, At: time.Now()})
	}
	h.bytes += jsonSize(h.Visits[len(h.Visits)-1]) + 1
	h.dirty = true
	h.trim()
	return nil
}

func (s *Store) SetPlace(link string, p Place) {
	if !validLink(link) {
		return
	}
	link = StableLink(link)
	p.Fraction = min(max(p.Fraction, 0), 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	h := &s.history
	p.At = time.Now()
	if old, ok := h.Places[link]; ok {
		h.bytes -= placeSize(link, old)
		// Scrolling usually updates the last position.
		if h.placeOrder[len(h.placeOrder)-1] != link {
			i := slices.Index(h.placeOrder, link)
			h.placeOrder = append(slices.Delete(h.placeOrder, i, i+1), link)
		}
	} else {
		h.placeOrder = append(h.placeOrder, link)
	}
	h.Places[link] = p
	h.bytes += placeSize(link, p)
	h.dirty = true
	h.trim()
}

func (s *Store) Place(link string) (Place, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.history.Places[StableLink(link)]
	return p, ok
}

func (s *Store) History(q string, limit int) []Visit {
	return s.HistoryPage(q, 0, limit)
}

// VisitedLinks returns the requested library links with a saved visit. An
// archive release or a section within a page does not change its history.
func (s *Store) VisitedLinks(links []string) []string {
	pending := make(map[string][]string, len(links))
	for _, link := range links {
		page, _, _ := strings.Cut(link, "#")
		if validLink(page) {
			key := StableLink(page)
			pending[key] = append(pending[key], link)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	visited := []string{}
	for i := len(s.history.Visits) - 1; i >= 0 && len(pending) != 0; i-- {
		page, _, _ := strings.Cut(s.history.Visits[i].Link, "#")
		if matches, ok := pending[page]; ok {
			visited = append(visited, matches...)
			delete(pending, page)
		}
	}
	return visited
}

// HistoryPage lists visits newest first, optionally filtered by title or book.
func (s *Store) HistoryPage(q string, offset, limit int) []Visit {
	q = strings.ToLower(strings.TrimSpace(q))
	s.mu.Lock()
	defer s.mu.Unlock()
	h := &s.history
	out := []Visit{}
	for i := len(h.Visits) - 1; i >= 0 && len(out) < limit; i-- {
		v := h.Visits[i]
		if q != "" && !strings.Contains(strings.ToLower(v.Title+" "+v.Book), q) {
			continue
		}
		if offset > 0 {
			offset--
			continue
		}
		if p, ok := h.Places[v.Link]; ok {
			v.Fraction, v.Section = p.Fraction, p.Section
		}
		out = append(out, v)
	}
	return out
}

// RemoveVisits forgets the reading position only if the last visit to that
// page is removed. Multiple visits to the same link share one position.
func (s *Store) RemoveVisits(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := &s.history
	remove, links := map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		remove[id] = true
	}
	h.Visits = slices.DeleteFunc(h.Visits, func(v Visit) bool {
		if !remove[v.ID] {
			return false
		}
		links[v.Link] = true
		return true
	})
	for _, v := range h.Visits {
		delete(links, v.Link)
	}
	for link := range links {
		delete(h.Places, link)
	}
	h.recount()
	return s.saveHistory()
}

func (s *Store) ClearHistory() error { return s.ClearHistorySince(time.Time{}) }

func (s *Store) ClearHistorySince(since time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := &s.history
	h.Visits = slices.DeleteFunc(h.Visits, func(v Visit) bool { return !v.At.Before(since) })
	for link, p := range h.Places {
		if !p.At.Before(since) {
			delete(h.Places, link)
		}
	}
	h.recount()
	return s.saveHistory()
}
