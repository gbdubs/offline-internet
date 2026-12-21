package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/doctext"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/places"
	"github.com/gbdubs/offline-internet/internal/routing"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

func TestLocalTools(t *testing.T) {
	a := agentLibrary{profile: &personal{}}
	for _, tc := range []struct{ q, want string }{
		{"Explain photosynthesis", ""},
		{"The power went out. How long will food in my closed fridge be safe? Be brief.", ""},
		{"What should I do if my dog ate dark chocolate? Two sentences.", ""},
		{"Write a two-line poem about snow.", ""},
		{"How do I use maps offline in Ark?", ""},
		{"What are the signs of carbon monoxide poisoning? Use three bullets.", ""},
		{"If I use 3 batteries per day, how many do I need for 7 days?", ""},
		{"What is the difference between a CSV file and an Excel workbook?", ""},
		{"Which item has the highest quantity in the attached file?", ""},
		{"Read my attached spreadsheet and tell me the total", ""},
		{"How far from my house and nearby windows should I run a generator?", ""},
		{"Explain why early maps put east at the top.", ""},
		{"Write a short poem about a road trip.", ""},
		{"What does the scale 1:25000 on a map mean?", ""},
		{"Will taking away his workbook make him read more?", ""},
		{"I need a plan to feed my clients' pets. I'll do my usual route.", ""},
		{"What map datasets do I have installed?", "search_map"},
		{"List my saved maps and tell me how many pins are on each.", "list_files search_map"},
		{"Read chores.xlsx", "list_files"},
		{"Could you map Boulder and Niwot?", "search_map create_map"},
		{"Can you find public bathrooms near Boulder?", "search_map"},
		{"Plot a graph of y = x squared", ""},
		{"Round to the nearest hundred", ""},
		{"Show me how to make a map", ""},
		{"Make a spreadsheet without names", "create_spreadsheet"},
		{"What is in my saved map?", "list_files search_map"},
		{"Find places along the route without saving anything", "search_map"},
		{"How do I create a spreadsheet in Ark?", ""},
		{"(I'm reading “Create a map” in Ark)\nExplain photosynthesis", ""},
		{"create me a spreadsheet for a basic chore chart with 5 people", "create_spreadsheet"},
		{"find me all of the public bathrooms en route between Boulder and Tallahassee for a road trip", "search_map map_route"},
		{"Read my camping map", "list_files search_map"},
		{"Find the nearest gas stations", "search_map"},
		{"Make a map of Denver and Boulder", "search_map create_map"},
		{"Create a map from my spreadsheet", "list_files search_map create_map"},
		{"List installed map datasets", "search_map"},
		{"Plot a route from Denver to Boulder", "search_map map_route"},
		{"What is a spreadsheet?", ""},
		{"Save this as a Markdown file", "create_document"},
		{"Don't create a spreadsheet, just read my file", "list_files"},
	} {
		var got []string
		for _, tool := range a.LocalTools(tc.q) {
			got = append(got, tool.Name)
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s: %v", tc.q, got)
		}
	}
	if len((&agentLibrary{}).LocalTools("create a map")) != 0 {
		t.Fatal("missing profile")
	}
}

func TestAgentDocuments(t *testing.T) {
	ctx := t.Context()
	a := agentLibrary{profile: &personal{saved: userdata.Open(t.TempDir())}}
	req := []byte(`{"name":"Chores","rows":[["Person","Monday"],["Amy","Dishes"],["Bea","Trash"],["Cal","Floors"],["Dan","Laundry"],["Eve","Dust"]]} `)
	hits, err := a.createSpreadsheet(ctx, req)
	if err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	link := hits[0].Link
	if _, err = a.createSpreadsheet(ctx, []byte(`{"name":"Chores.xlsx","rows":[["replace"]]}`)); err == nil {
		t.Fatal("overwrote existing file")
	}
	_, data, err := a.profile.saved.DocumentFile(strings.TrimPrefix(link, documentLink), true)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := doctext.ReadTables(".xlsx", data)
	if err != nil || len(tables) != 1 || len(tables[0].Cells) != 6 || tables[0].Cells[5][1] != "Dust" {
		t.Fatal(tables, err)
	}
	if title, body, err := a.Read(ctx, link); err != nil || title != "Chores.xlsx" || !strings.Contains(body, "Laundry") {
		t.Fatal(title, body, err)
	}
	for _, name := range []string{"../escape.md", "bad.calc.txt", "text.html", "x.ark.geojson", "x.chat.json"} {
		if _, err := a.createDocument(ctx, fmt.Appendf(nil, `{"name":%q,"text":"abc"}`, name)); err == nil {
			t.Fatal(name)
		}
	}
	if _, err := a.createDocument(ctx, []byte(`{"name":"Plans.md","text":"# Trip"}`)); err != nil {
		t.Fatal(err)
	}
	files, err := a.listFiles(context.WithValue(ctx, answeringChat{}, strings.TrimPrefix(link, documentLink)), []byte("{}"))
	if err != nil || len(files) != 1 || files[0].Title != "Plans.md" {
		t.Fatal(files, err)
	}
	other := agentLibrary{profile: &personal{saved: userdata.Open(t.TempDir())}}
	if _, _, err := other.Read(ctx, link); err == nil {
		t.Fatal("read across profiles")
	}
	for _, ext := range []string{".csv", ".tsv", ".xlsx"} {
		hits, err := a.createSpreadsheet(ctx, fmt.Appendf(nil, `{"name":"Data%s","rows":[["=1+1","-2"]]}`, ext))
		if err != nil {
			t.Fatal(err)
		}
		_, data, err := a.profile.saved.DocumentFile(strings.TrimPrefix(hits[0].Link, documentLink), true)
		if err != nil {
			t.Fatal(err)
		}
		tables, err := doctext.ReadTables(ext, data)
		if err != nil || !slices.Equal(tables[0].Cells[0], []string{"'=1+1", "-2"}) {
			t.Fatal(tables, err)
		}
	}
}

func TestAgentMapSearch(t *testing.T) {
	s := serverWithPlacePack(t)
	a := agentLibrary{s: s, profile: s.openPerson("default")}
	for _, tc := range []struct{ args, title, text string }{
		{`{}`, "Installed map datasets", "places"},
		{`{"query":"1200 Bannock"}`, "1200 Bannock Street", "39.74000"},
	} {
		hits, err := a.searchMap(t.Context(), []byte(tc.args))
		if err != nil || len(hits) != 1 || hits[0].Title != tc.title || !strings.Contains(hits[0].Snippet, tc.text) {
			t.Fatal(hits, err)
		}
		if title, text, err := a.Read(t.Context(), hits[0].Link); err != nil || title != tc.title || !strings.Contains(text, tc.text) {
			t.Fatal(title, text, err)
		}
	}
	if _, err := a.createMap(t.Context(), []byte(`{"name":"Wrong","locations":["1200 Bannock"]}`)); err == nil {
		t.Fatal("used an incomplete address as a destination")
	}
	hits, err := a.createMap(t.Context(), []byte(`{"name":"Errands","locations":["1200 Bannock Street"]}`))
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.Saved.Map(strings.TrimPrefix(hits[0].Link, documentLink))
	if err != nil || len(m.Features) != 1 || m.Features[0].Title != "1200 Bannock Street" || m.Features[0].Points[0] != [2]float64{39.74, -104.99} {
		t.Fatal(m, err)
	}
}

func TestAgentRouteMap(t *testing.T) {
	ctx := t.Context()
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	a := agentLibrary{s: s, profile: s.openPerson("default")}
	req := []byte(`{"name":"Road trip","stops":["0,0","0,0.05"],"category":"public bathrooms"}`)
	if _, err := a.mapRoute(ctx, req); err == nil {
		t.Fatal("created route without roads")
	}
	var data bytes.Buffer
	z := gzip.NewWriter(&data)
	if _, err := z.Write([]byte(`{"Way":1,"Path":[[1,0,0],[2,0,250000],[3,0,500000]],"Tags":{"highway":"residential"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	tile := routing.Tile{ID: "roads_0_0", Zone: "UTC", Version: "2026-12-01", Bounds: [4]float64{0, 0, .1, .1}, Layer: "roads", SHA: fmt.Sprintf("%x", sha256.Sum256(data.Bytes())), Size: int64(data.Len())}
	if err := library.WriteFileAtomic(lib.Path("routing", "inbox", tile.ID+".gz"), data.Bytes()); err != nil {
		t.Fatal(err)
	}
	plan := routing.Plan{Pending: []routing.Tile{tile}}
	if err := plan.Install(ctx, lib.Path("routing"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mapRoute(ctx, req); err == nil || !strings.Contains(err.Error(), "Public restrooms") {
		t.Fatal(err)
	}
	if maps, _, _ := s.Saved.Maps(); len(maps) != 0 {
		t.Fatal("partial map saved")
	}
	const id = "places-restrooms"
	file := id + places.Ext
	if err := places.Write(lib.Path(file), "Public restrooms", []places.Point{{Name: "Park", Type: "Toilet", Lat: .01, Lon: .02}, {Name: "Outside", Type: "Toilet", Lat: .04, Lon: .03}}); err != nil {
		t.Fatal(err)
	}
	if err := lib.Put(&library.Installed{ID: id, Item: &catalog.Item{Kind: catalog.KindPlaces, Title: "Public restrooms"}, Files: []library.File{{Path: file}}}); err != nil {
		t.Fatal(err)
	}
	s.Find = findex.NewManager(filepath.Join(t.TempDir(), "index"), findex.Hooks{Archives: s.indexArchives, Deep: func() bool { return true }})
	s.Find.Start()
	defer s.Find.Close()
	for deadline := time.Now().Add(5 * time.Second); s.Find.Status().Deep < 1; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(s.Find.Status())
		}
	}
	hits, err := a.mapRoute(ctx, req)
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Notice, "OSM snapshot") {
		t.Fatal(hits, err)
	}
	m, err := s.Saved.Map(strings.TrimPrefix(hits[0].Link, documentLink))
	if err != nil || len(m.Features) != 2 || m.Features[0].Kind != "track" || !strings.Contains(m.Features[1].Title, "Park") {
		t.Fatal(m, err)
	}
	if _, body, err := a.Read(ctx, hits[0].Link); err != nil || !strings.Contains(body, "Pin count: 1.") || !strings.Contains(body, "Park") || !strings.Contains(body, "within 2 km") {
		t.Fatal(body, err)
	}
	pins, err := a.createMap(ctx, []byte(`{"name":"Pins","locations":["40.02,-105.27","39.74,-104.99"]}`))
	if err != nil || len(pins) != 1 {
		t.Fatal(pins, err)
	}
	got, err := a.listFiles(ctx, []byte(`{"maps_only":true}`))
	if err != nil || len(got) != 2 || !slices.ContainsFunc(got, func(h llm.Hit) bool { return h.Link == pins[0].Link }) {
		t.Fatal(got, err)
	}
	withMiles := s.chatLibrary(a.profile, []llm.UIMessage{{Imperial: &llm.ImperialUnits{Distance: true}}})
	imperialHits, err := withMiles.mapRoute(ctx, req)
	if err != nil || len(imperialHits) != 1 {
		t.Fatal(imperialHits, err)
	}
	imperial, err := s.Saved.Map(strings.TrimPrefix(imperialHits[0].Link, documentLink))
	if err != nil || len(imperial.Features) != 2 || imperial.Features[0].Meters != m.Features[0].Meters ||
		!strings.Contains(imperial.Note, "1.24 mi") || !strings.Contains(imperial.Features[1].Title, "mi · Park") || !strings.Contains(imperial.Features[1].Note, "ft from route") {
		t.Fatal(imperial, err)
	}
	saved := llm.Source{Created: true, Link: pins[0].Link}
	history := uiHistory([]chatMessage{{Role: "assistant", Text: "Done", Sources: []llm.Source{saved}}, {Role: "user", Text: "What's in it?"}})
	if !slices.Equal(history[0].Saved, []llm.Source{saved}) {
		t.Fatal(history)
	}
}
