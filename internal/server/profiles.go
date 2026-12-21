package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

type profileWindow struct {
	Color       string `json:"color,omitempty"`
	Shade       string `json:"shade,omitempty"`
	Pattern     string `json:"pattern,omitempty"`
	HideOutline *bool  `json:"hideOutline,omitempty"` // nil uses the profile's default.
}

// A browser window chooses its profile on every request. No cookie or
// server-wide current user can redirect a delayed write from another window.
type profile struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Color     string         `json:"color,omitempty"`
	Window    *profileWindow `json:"window,omitempty"`
	NoHistory bool           `json:"noHistory,omitempty"`
}

type personal struct {
	text  documentCache
	id    string
	saved *userdata.Store
	chats *chatRunner
}

type household struct {
	mu   sync.Mutex
	list []profile
	open map[string]*personal
}

type profileKey struct{}

func person(r *http.Request) *personal { return r.Context().Value(profileKey{}).(*personal) }

func (s *Server) initProfiles() error {
	h := &s.house
	h.open = make(map[string]*personal)
	b, err := os.ReadFile(s.Lib.Path("user", "profiles.json"))
	if os.IsNotExist(err) {
		h.list = []profile{{ID: "default", Name: "Default", NoHistory: s.Lib.Settings().NoHistory}}
	} else if err != nil {
		return err
	} else if json.Unmarshal(b, &h.list) != nil || len(h.list) == 0 || h.list[0].ID != "default" {
		return errors.New("cannot read Ark profiles")
	}
	valid := regexp.MustCompile(`^p[0-9a-f]+$`)
	for i, p := range h.list {
		if i > 0 && !valid.MatchString(p.ID) {
			return errors.New("invalid Ark profile")
		}
	}
	s.openPerson("default")
	return nil
}

// Caller holds house.mu or is initializing the server.
func (s *Server) openPerson(id string) *personal {
	h := &s.house
	if p := h.open[id]; p != nil {
		return p
	}
	for _, row := range h.list {
		if row.ID != id {
			continue
		}
		saved := s.Saved
		if id != "default" {
			saved = userdata.Open(s.Lib.Path("user", "profiles", id))
		}
		p := &personal{id: id, saved: saved}
		chats := newChatRunner(saved, func(ctx context.Context, model llm.ModelChoice, history []llm.UIMessage, emit func(llm.Event)) error {
			return s.LLM.Chat(ctx, &agentLibrary{s: s, profile: p}, model, history, emit)
		}, func(link string) func() { return s.trackFor(id, "assistant", "The assistant is answering", link) })
		p.chats = chats
		h.open[id] = p
		return h.open[id]
	}
	return nil
}

func (s *Server) flushProfiles() {
	s.giftMu.RLock()
	defer s.giftMu.RUnlock()
	if s.handedOff {
		return
	}
	s.house.mu.Lock()
	var stores []*userdata.Store
	for _, p := range s.house.open {
		stores = append(stores, p.saved)
	}
	s.house.mu.Unlock()
	for _, store := range stores {
		_ = store.Flush()
	}
}

func (s *Server) historyOff(r *http.Request) bool {
	s.house.mu.Lock()
	defer s.house.mu.Unlock()
	for _, p := range s.house.list {
		if p.ID == person(r).id {
			return p.NoHistory
		}
	}
	return true
}

func (s *Server) updateProfiles(change func(*[]profile) error) error {
	h := &s.house
	h.mu.Lock()
	defer h.mu.Unlock()
	list := append([]profile(nil), h.list...)
	if err := change(&list); err != nil {
		return err
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err = library.WriteFileAtomic(s.Lib.Path("user", "profiles.json"), b); err == nil {
		h.list = list
	}
	return err
}

func (s *Server) apiProfiles(w http.ResponseWriter, r *http.Request) (any, error) {
	s.house.mu.Lock()
	defer s.house.mu.Unlock()
	return s.house.list, nil
}

var profileColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s *Server) apiProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Name   string
		Color  *string
		Window *profileWindow
		Rename bool
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 120 {
		return nil, errors.New("choose a short profile name")
	}
	var color string
	if req.Color != nil {
		color = strings.ToLower(*req.Color)
		if color != "" && !profileColor.MatchString(color) {
			return nil, errors.New("choose a profile color in #RRGGBB format")
		}
	}
	// Omitting window preserves an existing style. An empty object resets it.
	style := req.Window
	if style != nil && *style == (profileWindow{}) {
		style = nil
	}
	// The outline can also be hidden with the default window colors.
	if style != nil && (style.Color != "" || style.Shade != "" || style.Pattern != "") {
		style.Color = strings.ToLower(style.Color)
		if !profileColor.MatchString(style.Color) {
			return nil, errors.New("choose a window color in #RRGGBB format")
		}
		switch style.Shade {
		case "soft", "medium", "bold":
		default:
			return nil, errors.New("choose a window shade")
		}
		switch style.Pattern {
		case "solid", "stripes", "dots", "checks", "waves":
		default:
			return nil, errors.New("choose a window pattern")
		}
	}
	id := person(r).id
	err := s.updateProfiles(func(list *[]profile) error {
		for i, p := range *list {
			if strings.EqualFold(name, p.Name) && (!req.Rename || p.ID != id) {
				return errors.New("that name is already in use")
			}
			if req.Rename && p.ID == id {
				(*list)[i].Name = name
				if req.Color != nil {
					(*list)[i].Color = color
				}
				if req.Window != nil {
					(*list)[i].Window = style
				}
			}
		}
		if !req.Rename {
			var key [12]byte
			rand.Read(key[:])
			id = "p" + hex.EncodeToString(key[:])
			*list = append(*list, profile{ID: id, Name: name, Color: color, Window: style})
		}
		return nil
	})
	return map[string]string{"id": id}, err
}
