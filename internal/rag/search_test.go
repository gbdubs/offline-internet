package rag

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// wordReranker scores a document by how many of the question's words it has.
type wordReranker struct{ seen int }

func (w *wordReranker) Rerank(_ context.Context, q string, docs []string) ([]float64, error) {
	w.seen = len(docs)
	out := make([]float64, len(docs))
	for i, d := range docs {
		for _, word := range words(q) {
			if strings.Contains(strings.ToLower(d), word) {
				out[i]++
			}
		}
	}
	return out, nil
}

func TestRetrieverFindsThePassageNotTheArticle(t *testing.T) {
	filler := strings.Repeat("Water is wet and found in rivers, lakes and seas all over the world. ", 14)
	pages := map[string]string{
		"/a/water": "# Water\n\n" + filler + "\n\n## History\n\n" + filler + "\n\n## Disinfection\n\n" +
			"Add eight drops of unscented household bleach to each gallon of clear water, stir, and wait thirty minutes before drinking.\n\n## Culture\n\n" + filler,
		"/a/bleach": "# Bleach\n\nBleach is a chemical used for whitening laundry and for cleaning surfaces around the home.",
		"/a/far":    "# Camping\n\n" + filler + "\n\n## Safe water\n\nBoil water for one minute, or use bleach: eight drops in a gallon of water, then wait.",
	}
	rr := &wordReranker{}
	r := &Retriever{
		Rerank: rr,
		Passages: func(_ context.Context, link string) (string, []Passage, error) {
			if t, ok := pages[link]; ok {
				return "", Split(t, DefaultSplit), nil
			}
			return "", nil, errors.New("missing")
		},
		Near: func(context.Context, string, int) []Located {
			return []Located{{Article: Article{Link: "/a/far", Title: "Camping"}, Position: 1}, {Article: Article{Link: "/a/gone", Title: "Gone"}}}
		},
	}
	hits, err := r.Search(context.Background(), "how many drops of bleach in a gallon of water",
		[]Article{{Link: "/a/water", Title: "Water"}, {Link: "/a/bleach", Title: "Bleach"}, {Link: "/a/missing", Title: "Missing"}}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 3 {
		t.Fatalf("got %d hits, want 3", len(hits))
	}
	// The two answering passages come first, ahead of the rest of the long article.
	var water, far bool
	for _, h := range hits[:2] {
		water = water || h.Link == "/a/water" && h.Section == "Disinfection" && strings.Contains(h.Text, "eight drops")
		far = far || h.Link == "/a/far" && h.Section == "Safe water" // found only by meaning
	}
	if !water || !far {
		t.Errorf("top hits = %+v, want the Disinfection passage of Water and the Safe water passage of Camping", hits[:2])
	}
	if rr.seen == 0 || rr.seen > rerankAtMost {
		t.Errorf("reranker read %d passages", rr.seen)
	}
}

func TestSharedWordsBoundsThePool(t *testing.T) {
	var pool []candidate
	for i := 0; i < 500; i++ {
		text := "nothing of interest here"
		if i == 321 {
			text = "tourniquet above the wound"
		}
		pool = append(pool, candidate{Hit: Hit{Text: text, Position: i}})
	}
	got := sharedWords("Where do I put a tourniquet?", pool, 40)
	if len(got) != 40 || got[0].Position != 321 {
		t.Errorf("kept %d, first is passage %d; want 40 with 321 first", len(got), got[0].Position)
	}
}

func TestKeywords(t *testing.T) {
	got := Keywords("How many drops of bleach do I put in a gallon of water? The water is cloudy.")
	if got != "many drops bleach put gallon water cloudy" {
		t.Errorf("Keywords = %q", got)
	}
	if got := Keywords("what is it"); got != "what is it" {
		t.Errorf("a question of only common words should be kept whole, got %q", got)
	}
}

func TestLocatedFollowsAPassageThatMoved(t *testing.T) {
	old := Split("# A\n\nFirst paragraph, long enough to be kept as a passage of its own in the split.\n\n## Dose\n\nGive 5 ml every six hours, and no more than four doses in a day, for a child of this weight.", DefaultSplit)
	l := Located{Position: 1, Hash: PassageHash(old[1].Section, old[1].Text)}
	// The article gains a section before the passage: it is found at its new place.
	now := Split("# A\n\nFirst paragraph, long enough to be kept as a passage of its own in the split.\n\n## History\n\nA new section that was added to the article after it was indexed, pushing the rest down.\n\n## Dose\n\nGive 5 ml every six hours, and no more than four doses in a day, for a child of this weight.", DefaultSplit)
	if n := l.locate(now); n != 2 {
		t.Errorf("located at %d, want 2", n)
	}
	// The passage is rewritten: it is not passed off as what was indexed.
	gone := Split("# A\n\nFirst paragraph, long enough to be kept as a passage of its own in the split.\n\n## Dose\n\nGive 2.5 ml every eight hours, and no more than three doses in a day, for a child of this weight.", DefaultSplit)
	if n := l.locate(gone); n != -1 {
		t.Errorf("a rewritten passage was located at %d", n)
	}
	if n := (Located{Position: 1}).locate(now); n != 1 {
		t.Errorf("without a hash, located at %d, want its position", n)
	}
}

func TestStem(t *testing.T) {
	for in, want := range map[string]string{"wikipedia_en_top1m_nopic_2026-04": "wikipedia_en_top1m_nopic", "gutenberg_en_lcc-s_2026-11a": "gutenberg_en_lcc-s", "documents": "documents"} {
		if got := stem(in); got != want {
			t.Errorf("stem(%q) = %q, want %q", in, got, want)
		}
	}
}

// A hit opens its document's page, or else its article at its section.
func TestHitHref(t *testing.T) {
	for _, c := range []struct {
		h    Hit
		want string
	}{
		{Hit{Article: Article{Link: "/kiwix/content/w/Go"}}, "/kiwix/content/w/Go"},
		{Hit{Article: Article{Link: "/kiwix/content/w/Go"}, Anchor: "Concurrency:_goroutines_and_channels"}, "/kiwix/content/w/Go#Concurrency:_goroutines_and_channels"},
		{Hit{Article: Article{Link: "/kiwix/content/w/Go"}, Anchor: "100%_safe"}, "/kiwix/content/w/Go#100%25_safe"},
		{Hit{Article: Article{Link: "/files/a.pdf"}, Page: 3, Anchor: "x"}, "/files/a.pdf#page=3"},
	} {
		if got := c.h.Href(); got != c.want {
			t.Errorf("Href() = %q, want %q", got, c.want)
		}
	}
}
