package server

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/docsearch"
	"github.com/gbdubs/offline-internet/internal/planner"
)

type resourceView struct {
	Title     string `json:"title"`
	Why       string `json:"why"`
	Available bool   `json:"available"`
	Link      string `json:"link,omitempty"`
	Item      string `json:"item,omitempty"`
	ItemTitle string `json:"itemTitle,omitempty"`
	Size      int64  `json:"size,omitempty"`
}

func readLink(link, title string) string {
	return "#/read?u=" + url.QueryEscape(link) + "&t=" + url.QueryEscape(title)
}

// Guide searches also work in other editions of the same Kiwix archive.
// Match the archive name, since a group can include different regions or subjects.
func guideItems(cat *catalog.Catalog, r catalog.GuideResource) []string {
	if cat == nil || r.Q == "" {
		return r.Items
	}
	ids := slices.Clip(r.Items)
	for _, id := range r.Items {
		it := cat.Item(id)
		if it == nil || it.Edition == "" || len(it.Sources) != 1 || it.Sources[0].Kiwix == "" {
			continue
		}
		for _, other := range cat.Items {
			if other.Group == it.Group && len(other.Sources) == 1 && other.Sources[0].Kiwix == it.Sources[0].Kiwix && !slices.Contains(ids, other.ID) {
				ids = append(ids, other.ID)
			}
		}
	}
	return ids
}

func (s *Server) resolveResource(r catalog.GuideResource) resourceView {
	v := resourceView{Title: r.Title, Why: r.Why}
	if r.Link != "" {
		v.Available, v.Link = true, r.Link
		return v
	}
	cat := s.catalog()
	var missing *catalog.Item
	for n, id := range guideItems(cat, r) {
		if s.Lib.Get(id) == nil {
			// Keep download suggestions limited to the guide's original choices.
			if it := cat.Item(id); n < len(r.Items) && it != nil && (missing == nil || it.Size < missing.Size) {
				missing = it
			}
			continue
		}
		v.Available, v.Item = true, id
		switch {
		case r.Doc != "":
			for _, d := range docsearch.List(s.Lib) {
				if d.ItemID == id && d.Title == r.Doc {
					v.Link = readLink(d.Link, d.Title)
				}
			}
		case r.Q != "":
			v.Link = "#/search?q=" + url.QueryEscape(r.Q) + "&item=" + url.QueryEscape(id)
		default:
			for _, b := range s.Kiwix.Books() {
				if b.ItemID == id && (r.Book == "" || strings.HasPrefix(b.Name, r.Book+"_")) {
					v.Link = readLink(b.Link+"/", b.Title)
					break
				}
			}
		}
		if v.Link != "" {
			return v
		}
		v.Available = false
	}
	if missing != nil {
		v.Item, v.ItemTitle, v.Size = missing.ID, missing.Title, missing.Size
	}
	return v
}

func (s *Server) apiHelp(w http.ResponseWriter, r *http.Request) (any, error) {
	pages, err := catalog.LoadHandbook()
	if err != nil {
		return nil, err
	}
	return map[string]any{"pages": pages}, nil
}

func (s *Server) apiGuides(w http.ResponseWriter, r *http.Request) (any, error) {
	guides, err := catalog.LoadGuides()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(guides))
	for _, g := range guides {
		stages := make([]map[string]any, 0, len(g.Stages))
		have, total := 0, 0
		for _, st := range g.Stages {
			res := make([]resourceView, 0, len(st.Read))
			for _, rr := range st.Read {
				v := s.resolveResource(rr)
				total++
				if v.Available {
					have++
				}
				res = append(res, v)
			}
			stages = append(stages, map[string]any{"title": st.Title, "goal": st.Goal, "learn": st.Learn, "read": res, "do": st.Do, "ready": st.Ready})
		}
		out = append(out, map[string]any{"id": g.ID, "icon": g.Icon, "title": g.Title, "summary": g.Summary, "time": g.Time,
			"planner": g.Planner, "scratchpad": g.Scratchpad, "safety": g.Safety, "stages": stages, "have": have, "total": total})
	}
	return map[string]any{"guides": out, "parts": s.partsPath() != ""}, nil
}

func (s *Server) apiPlannerOptions(w http.ResponseWriter, r *http.Request) (any, error) {
	return planner.Load()
}

func (s *Server) apiPlanner(w http.ResponseWriter, r *http.Request) (any, error) {
	var in planner.Input
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	d, err := planner.Load()
	if err != nil {
		return nil, err
	}
	return planner.Make(d, in)
}

// apiLearn assembles a starting reading list for any subject from whatever is
// installed, ordered from overview to depth. It needs no AI model.
func (s *Server) apiLearn(w http.ResponseWriter, r *http.Request) (any, error) {
	topic := strings.TrimSpace(r.URL.Query().Get("topic"))
	if topic == "" {
		return map[string]any{"sections": []any{}}, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	steps := []struct{ cat, title, why string }{
		{"reference", "Get the big picture", "Start with an overview and note the vocabulary."},
		{"learning", "Study it properly", "Textbooks and courses explain things in order."},
		{"books", "Read a book", "Books go deeper than any article."},
		{"practical", "See how it's done", "Practical guides from people doing the work."},
		{"medical", "Health references", "Medical information on this subject."},
		{"survival", "Emergency guidance", "What matters when things go wrong."},
		{"computing", "Technical references", "Documentation and worked examples."},
		{"qa", "Learn from real questions", "See what confuses people, and how experts answer."},
	}
	sections := []map[string]any{}
	for _, st := range steps {
		items := []map[string]string{}
		if names := s.booksInCategory(st.cat); len(names) > 0 {
			res, _, _ := s.Kiwix.Search(ctx, topic, names, 4)
			for _, x := range res {
				items = append(items, map[string]string{"title": x.Title, "source": x.Book, "snippet": x.Snippet, "link": readLink(x.Link, x.Title)})
			}
		}
		for _, d := range docsearch.Search(ctx, s.Lib, topic, 6) {
			if d.Category == st.cat {
				items = append(items, map[string]string{"title": d.Title, "source": d.Item, "link": readLink(d.Link, d.Title)})
			}
		}
		if len(items) > 0 {
			sections = append(sections, map[string]any{"title": st.title, "why": st.why, "items": items})
		}
	}
	return map[string]any{"topic": topic, "sections": sections}, nil
}
