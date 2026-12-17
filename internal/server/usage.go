package server

import (
	"net/http"
	"sort"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/library"
)

// usageItem is one installed item: the space it takes, what it adds to the
// search index, and what would be lost by removing it.
type usageItem struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Category    string   `json:"category"`
	Kind        string   `json:"kind"`
	Required    bool     `json:"required,omitempty"`
	Size        int64    `json:"size"`
	IndexBytes  int64    `json:"indexBytes"`
	IndexDocs   int      `json:"indexDocs"`
	IndexDeep   bool     `json:"indexDeep,omitempty"`
	IncludedIn  []string `json:"includedIn,omitempty"` // installed items that already contain this one
	Includes    []string `json:"includes,omitempty"`   // installed items this one already contains
	Guides      []string `json:"guides,omitempty"`     // guides that read from it
	OnlyFor     []string `json:"onlyFor,omitempty"`    // guides with a reading nothing else installed provides
	OnlyModel   bool     `json:"onlyModel,omitempty"`  // the assistant's last model
	InstalledAt string   `json:"installedAt,omitempty"`
}

// buildUsage joins what is installed with the index and the guides.
func buildUsage(installed []*library.Installed, cat *catalog.Catalog, idx map[string]findex.ItemUsage, guides []catalog.Guide) []usageItem {
	have := map[string]*library.Installed{}
	models := 0
	for _, in := range installed {
		have[in.ID] = in
		if it := usageCatalogItem(in, cat); it != nil && it.Kind == catalog.KindModel && !it.IsHelperModel() {
			models++
		}
	}
	title := func(id string) string {
		if it := usageCatalogItem(have[id], cat); it != nil && it.Title != "" {
			return it.Title
		}
		return id
	}
	guidesOf, onlyOf := map[string][]string{}, map[string][]string{}
	for _, g := range guides {
		used, only := map[string]bool{}, map[string]bool{}
		for _, st := range g.Stages {
			for _, r := range st.Read {
				var present []string
				for _, id := range guideItems(cat, r) {
					if have[id] != nil {
						present = append(present, id)
						used[id] = true
					}
				}
				if len(present) == 1 {
					only[present[0]] = true
				}
			}
		}
		for id := range used {
			guidesOf[id] = append(guidesOf[id], g.Title)
		}
		for id := range only {
			onlyOf[id] = append(onlyOf[id], g.Title)
		}
	}
	out := make([]usageItem, 0, len(installed))
	for _, in := range installed {
		u := usageItem{ID: in.ID, Title: in.ID, Size: in.Size, Category: "extra", Guides: guidesOf[in.ID], OnlyFor: onlyOf[in.ID]}
		if !in.InstalledAt.IsZero() {
			u.InstalledAt = in.InstalledAt.Format("2006-01-02")
		}
		if it := usageCatalogItem(in, cat); it != nil {
			u.Title, u.Kind, u.Required = it.Title, it.Kind, it.Required
			if it.Category != "" {
				u.Category = it.Category
			}
			for _, c := range it.Covers {
				if have[c] != nil {
					u.Includes = append(u.Includes, title(c))
				}
			}
			u.OnlyModel = it.Kind == catalog.KindModel && !it.IsHelperModel() && models == 1
		}
		for _, o := range installed {
			if it := usageCatalogItem(o, cat); o.ID != in.ID && it != nil {
				for _, c := range it.Covers {
					if c == in.ID {
						u.IncludedIn = append(u.IncludedIn, title(o.ID))
					}
				}
			}
		}
		if x, ok := idx[in.ID]; ok {
			u.IndexBytes, u.IndexDocs, u.IndexDeep = x.Bytes, x.Docs, x.Deep
		}
		sort.Strings(u.Guides)
		sort.Strings(u.OnlyFor)
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size+out[i].IndexBytes > out[j].Size+out[j].IndexBytes })
	return out
}

// usageCatalogItem prefers the current catalog entry, falling back to the one
// recorded at install time (for items since dropped from the catalog).
func usageCatalogItem(in *library.Installed, cat *catalog.Catalog) *catalog.Item {
	if in == nil {
		return nil
	}
	if cat != nil {
		if it := cat.Item(in.ID); it != nil {
			return it
		}
	}
	return in.Item
}

func (s *Server) apiUsage(w http.ResponseWriter, r *http.Request) (any, error) {
	guides, err := catalog.LoadGuides()
	if err != nil {
		return nil, err
	}
	cat := s.catalog()
	st := s.Find.Status()
	items := buildUsage(s.Lib.List(), cat, s.Find.Usage(), guides)
	return map[string]any{
		"items":      items,
		"categories": cat.Categories,
		"index":      map[string]any{"bytes": st.Bytes, "docs": st.Docs, "ready": st.Ready, "archives": st.Archives, "building": st.Building},
	}, nil
}
