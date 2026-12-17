package server

import (
	"slices"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestGuideSearchRecognizesAlternateEditions(t *testing.T) {
	cat, err := catalog.Load("", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := catalog.GuideResource{Items: []string{"wikipedia-top", "wikipedia-top1m"}, Q: "River"}
	ids := guideItems(cat, r)
	if !slices.Contains(ids, "wikipedia-top-maxi") || !slices.Contains(ids, "wikipedia-top1m-mini") || slices.Contains(ids, "wikipedia-mini") {
		t.Fatalf("unexpected archive choices %v", ids)
	}
	r.Items = []string{"wikivoyage-maxi", "wikivoyage-nopic"}
	if ids := guideItems(cat, r); !slices.Equal(ids, r.Items) {
		t.Errorf("a regional guide cannot replace worldwide coverage: %v", ids)
	}
}

func TestUsageShowsWhatRemovalCosts(t *testing.T) {
	inst := func(id, cat, kind string, size int64, covers ...string) *library.Installed {
		return &library.Installed{ID: id, Size: size, Item: &catalog.Item{ID: id, Title: "T " + id, Category: cat, Kind: kind, Covers: covers}}
	}
	installed := []*library.Installed{
		inst("wiki", "reference", catalog.KindZIM, 100, "wikimed"),
		inst("wikimed", "medical", catalog.KindZIM, 10),
		inst("where", "medical", catalog.KindZIM, 20),
		inst("llm", "ai", catalog.KindModel, 50),
	}
	idx := map[string]findex.ItemUsage{"wiki": {Bytes: 7, Docs: 3, Archives: 1, Deep: true}}
	guides := []catalog.Guide{{Title: "First aid", Stages: []catalog.Stage{{Read: []catalog.GuideResource{
		{Items: []string{"where", "missing"}},    // only one installed: removing it loses the reading
		{Items: []string{"wikimed", "wiki"}}}}}}} // two installed: either will do
	got := buildUsage(installed, nil, idx, guides)
	by := map[string]usageItem{}
	for _, u := range got {
		by[u.ID] = u
	}
	if got[0].ID != "wiki" || got[len(got)-1].ID != "wikimed" {
		t.Errorf("not largest first: %+v", got)
	}
	if w := by["wiki"]; w.IndexBytes != 7 || w.IndexDocs != 3 || !w.IndexDeep || !slices.Equal(w.Includes, []string{"T wikimed"}) {
		t.Errorf("wiki: %+v", w)
	}
	if m := by["wikimed"]; !slices.Equal(m.IncludedIn, []string{"T wiki"}) || len(m.OnlyFor) != 0 || !slices.Equal(m.Guides, []string{"First aid"}) {
		t.Errorf("wikimed: %+v", m)
	}
	if w := by["where"]; !slices.Equal(w.OnlyFor, []string{"First aid"}) {
		t.Errorf("where: %+v", w)
	}
	if !by["llm"].OnlyModel || by["llm"].Category != "ai" {
		t.Errorf("llm: %+v", by["llm"])
	}
}
