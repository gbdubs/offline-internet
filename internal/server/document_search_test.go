package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestPersonalTextAndAsk(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	var person profile
	json.Unmarshal(documentRequest(t, h, "", "profiles", []byte(`{"name":"Test"}`), 200), &person)
	p := s.openPerson(person.ID)
	if _, err := p.saved.Documents(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.saved.DocumentsDir(), "Drilling.md")
	if err := os.WriteFile(path, []byte("A windlass at the well next to the café"), 0600); err != nil {
		t.Fatal(err)
	}
	search := func(user string, remote bool, query string) string {
		req := httptest.NewRequest("GET", "/api/find/text?scope=text&q=windlass"+query, nil)
		req.RemoteAddr, req.Host = "127.0.0.1:1234", "localhost"
		if remote {
			req.RemoteAddr, req.Host = "10.0.0.2:3210", "10.0.0.1"
		}
		req.Header.Set("X-Ark-Profile", user)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if !strings.Contains(search(person.ID, false, ""), "at the well") || strings.Contains(search("", false, ""), "Drilling.md") || strings.Contains(search(person.ID, true, ""), "Drilling.md") {
		t.Fatal("incorrect profile for text search")
	}
	if strings.Contains(search(person.ID, false, "&not=documents"), "Drilling.md") {
		t.Fatal("ignored source exclusion")
	}
	ctx := context.Background()
	a := &agentLibrary{s: s, profile: p}
	hits, err := a.Search(ctx, "where is the windlass?", "documents", 8)
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Passage, "well") {
		t.Fatal(hits, err)
	}
	link := hits[0].Link
	if name, body, err := a.Read(ctx, link); err != nil || name != "Drilling.md" || !strings.Contains(body, "well") {
		t.Fatal(name, body, err)
	}
	for _, other := range []*agentLibrary{{s: s}, {s: s, profile: s.house.open["default"]}} {
		if _, _, err := other.Read(ctx, link); err == nil {
			t.Fatal("read across profiles")
		}
	}
	if err := os.WriteFile(path, []byte("different instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(search(person.ID, false, ""), "Drilling.md") {
		t.Fatal("stale result")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Read(ctx, link); err == nil {
		t.Fatal("deleted file still available")
	}
	chat, err := p.saved.NewDocument("", "Discussion.chat.json", []byte(`{"chat":[{"role":"user","images":["privatephoto"],"text":"how","files":[{"name":"well.txt","text":"windlass"}]},{"role":"assistant","thinking":"privatethought","text":"reply"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	hits, err = a.Search(ctx, "windlass", "documents", 8)
	if err != nil || len(hits) != 1 || strings.Contains(hits[0].Passage, "private") {
		t.Fatal(hits, err)
	}
	hits, err = a.Search(context.WithValue(ctx, answeringChat{}, chat.ID), "windlass", "documents", 8)
	if err != nil || len(hits) != 0 {
		t.Fatal(hits, err)
	}
	if _, err := p.saved.NewDocument("", "Extra.txt", []byte("windlass")); err != nil {
		t.Fatal(err)
	}
	first, second := search(person.ID, false, "&limit=1"), search(person.ID, false, "&limit=1&offset=1")
	if !strings.Contains(first, "Discussion.chat.json") || strings.Contains(first, "Extra.txt") || !strings.Contains(second, "Extra.txt") {
		t.Fatal(first, second)
	}
}

func TestDocumentMatching(t *testing.T) {
	for _, tc := range []struct {
		q     string
		match bool
	}{
		{"cafe", true}, {`"pump room"`, true}, {`"pump house"`, false}, {"cafe -pump", false}, {"title:cafe", false},
		{"=cafe", true}, {"=caf", false}, {"caf*", true}, {"afe*", false}, {"match:exact roo", false},
		{"title:wel*", true}, {"pump -=room", false}, {`"pump roo"`, false},
	} {
		score, _ := documentMatch(findex.ParseQuery(tc.q), "well.md", "Pump room at café", false)
		if (score > 0) != tc.match {
			t.Fatal(tc.q, score)
		}
	}
	_, snippet := documentMatch(findex.ParseQuery("cafe"), "well.md", strings.Repeat("Été ", 1200)+"café", false)
	if !strings.Contains(snippet, "café") {
		t.Fatal(snippet)
	}
}
