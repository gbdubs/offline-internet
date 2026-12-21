package findex

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/articles"
	"github.com/gbdubs/offline-internet/internal/zim"
)

func tokens(s string) string {
	var out []string
	for _, t := range Tokenize(s) {
		if !t.Extra {
			out = append(out, t.Text)
		}
	}
	return strings.Join(out, " ")
}

func TestTokenize(t *testing.T) {
	for in, want := range map[string]string{
		"São Paulo":     "sao paulo",
		"Don't Panic":   "dont panic",
		"U.S.A. rivers": "usa river",
		"C++ classes":   "cpp class",
		"X-ray":         "x ray",
		"Batteries":     "battery",
		"Boxes & glass": "box glass",
	} {
		if got := tokens(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	found := false
	for _, x := range Tokenize("X-ray") {
		found = found || (x.Text == "xray" && x.Extra)
	}
	if !found {
		t.Error("hyphenated words should also index their joined form")
	}
}

func TestMaxEditsByWordShape(t *testing.T) {
	for w, want := range map[string]int{"cat": 0, "bear": 1, "bleeding": 2, "n95": 0, "1984": 0} {
		if got := MaxEdits(w); got != want {
			t.Errorf("%s: %d want %d", w, got, want)
		}
	}
}

func TestParseQuery(t *testing.T) {
	q := ParseQuery(`"first aid" -kit tourn* =mercury title:compass in:medical -in:"Project Gutenberg" type:pdf -type:place sort:a-z match:exact scope:names C:drive`)
	if len(q.In) != 1 || q.In[0] != "medical" || q.Not[0] != "Project Gutenberg" || q.Types[0] != "pdf" || q.NotTypes[0] != "place" {
		t.Errorf("filters: %+v", q)
	}
	if q.Sort != "az" || q.Match != "exact" || q.Scope != "names" {
		t.Errorf("settings: %+v", q)
	}
	var phrase, neg, prefix, exact, title bool
	for _, x := range q.Terms {
		phrase = phrase || x.Phrase && len(x.Words) == 2
		neg = neg || x.Neg && x.Words[0] == "kit"
		prefix = prefix || x.Prefix && x.Words[0] == "tourn"
		exact = exact || x.Exact && x.Words[0] == "mercury"
		title = title || x.Title && x.Words[0] == "compass"
	}
	if !phrase || !neg || !prefix || !exact || !title {
		t.Errorf("terms: %+v", q.Terms)
	}
	if !strings.Contains(q.Text, "drive") { // an unknown key is just text
		t.Errorf("text %q", q.Text)
	}
}

type fixtureDoc struct {
	title   string
	aliases []string
	extra   string
	kind    uint8
	imp     uint8
}

// fixture builds an in-memory shard, the same way archives are indexed.
func fixture(t *testing.T, docs []fixtureDoc) []*openShard {
	t.Helper()
	sink := newSink()
	out := make([]doc, len(docs))
	for i, d := range docs {
		toks := Tokenize(d.title)
		out[i] = doc{az: azKey(Fold(d.title)), tlen: uint8(titleStats(toks)), kind: d.kind, imp: d.imp, stored: &Stored{Title: d.title, Link: "#" + d.title}}
		sink.addName(toks, int32(i), maskTitle)
		for _, a := range d.aliases {
			at := Tokenize(a)
			sink.addName(at, int32(i), maskAlias)
			sink.add(nameTerm(tokensKey(at)), int32(i), maskAlias)
		}
		for _, x := range Tokenize(d.extra) {
			sink.add(x.Text, int32(i), maskExtra)
		}
	}
	var buf bytes.Buffer
	n, err := writeShard(&buf, out, sink.terms, sink.pairs)
	if err != nil {
		t.Fatal(err)
	}
	s, err := loadShard(bytes.NewReader(buf.Bytes()), n)
	if err != nil {
		t.Fatal(err)
	}
	a := &archiveIndex{info: ArchiveInfo{Book: "b", ItemID: "b", Item: "Test"}, man: &Manifest{}}
	o := &openShard{s: s, owner: a}
	a.shards = []*openShard{o}
	return a.shards
}

func find(shards []*openShard, q string, opt Options) *Response {
	return searchShards(context.Background(), ParseQuery(q), shards, opt, func(h *hit) (*Result, error) {
		st := h.s.s.stored[int(h.id)]
		return &Result{Title: st.Title, Link: st.Link, Kind: KindNames[h.s.s.kind[h.id]], Source: "Test"}, nil
	})
}

func library(t *testing.T) []*openShard {
	return fixture(t, []fixtureDoc{
		{title: "Tourniquet", imp: 120},
		{title: "Tourniquet test", imp: 90},
		{title: "Myocardial infarction", aliases: []string{"Heart attack"}, imp: 160},
		{title: "Heart Attack Grill", imp: 80},
		{title: "Albuquerque", imp: 140, kind: KindPlace},
		{title: "New York", imp: 200},
		{title: "Firearm", imp: 130},
		{title: "The Who", imp: 150},
		{title: "Bowline", imp: 90},
		{title: "Bowling", imp: 170},
		{title: "Water filter", extra: "gravity ceramic", imp: 110},
		{title: "N95 respirator", imp: 100},
		{title: "Hemorrhage", imp: 120},
		{title: "Field manual", kind: KindPDF, imp: 110},
		{title: "Solar panel wiring basics", imp: 100},
	})
}

func TestPartSizeKeepsOtherSearchResults(t *testing.T) {
	m := NewManager(t.TempDir(), Hooks{Builtins: func() []Builtin {
		return []Builtin{
			{Stored: Stored{Title: "Table 1/16", Link: "#/table"}, Kind: KindPage},
			{Stored: Stored{Title: "Table 116", Link: "#/parts?id=wrong"}, Kind: KindPage, Part: true},
			{Stored: Stored{Title: "Table insert", Link: "#/parts?id=right"}, Kind: KindPage, Part: true, Extra: "1/16"},
		}
	}})
	defer m.Close()
	m.refreshBuiltin()
	r := m.Search(t.Context(), ParseQuery("table 1/16"), Options{})
	if r.Total != 2 || len(r.Results) != 2 || r.Results[0].Link != "#/table" || r.Results[1].Link != "#/parts?id=right" {
		t.Fatalf("unexpected results: %+v", r)
	}
}

func TestPartTitlePreservesNumberOrder(t *testing.T) {
	m := NewManager(t.TempDir(), Hooks{Builtins: func() []Builtin {
		return []Builtin{
			{Stored: Stored{Title: "2.5 mm drill bit"}, Kind: KindPage, Part: true},
			{Stored: Stored{Title: "5.2 mm drill bit"}, Kind: KindPage, Part: true},
			{Stored: Stored{Title: "5.5 × 2.1 mm plug"}, Kind: KindPage, Part: true},
			{Stored: Stored{Title: "5.5 × 2.5 mm plug"}, Kind: KindPage, Part: true},
			{Stored: Stored{Title: "Flat washer"}, Kind: KindPage, Part: true},
			{Stored: Stored{Title: "Apartment washer repair"}, Kind: KindPage},
			{Stored: Stored{Title: "Apartment washer installation"}, Kind: KindPage},
		}
	}})
	defer m.Close()
	m.refreshBuiltin()
	syn, err := ParseSynonyms([]byte(`{"groups":[["apartment","flat"]]}`))
	if err != nil {
		t.Fatal(err)
	}
	m.SetSynonyms(syn)
	for _, title := range []string{"5.2 mm drill bit", "2.5 mm drill bit", "5.5 × 2.5 mm plug", "flat washer"} {
		r := m.Search(t.Context(), ParseQuery(title), Options{})
		if len(r.Results) == 0 || !strings.EqualFold(r.Results[0].Title, title) {
			t.Errorf("%s: got %+v", title, r.Results)
		}
	}
}

func TestSearchBehavior(t *testing.T) {
	sh := library(t)
	cases := []struct{ q, top, why string }{
		{"tourniquet", "Tourniquet", "exact"},
		{"tourniquit", "Tourniquet", "one typo"},
		{"albequerque", "Albuquerque", "misspelled place"},
		{"hemorage", "Hemorrhage", "two typos"},
		{"heart attack", "Myocardial infarction", "alternate name beats partial titles"},
		{"the who", "The Who", "a name made of common words"},
		{"bowline", "Bowline", "a real rare word isn't replaced by a common neighbor"},
		{"fire arm", "Firearm", "words typed apart"},
		{"newyork", "New York", "words typed together"},
		{"N95", "N95 respirator", "codes match exactly"},
		{"ceramic", "Water filter", "words outside the title"},
		{"how do i wire a solar panel wiring basics", "Solar panel wiring basics", "long sentence"},
	}
	for _, c := range cases {
		r := find(sh, c.q, Options{Limit: 5})
		if len(r.Results) == 0 || r.Results[0].Title != c.top {
			t.Errorf("%s (%s): got %+v", c.q, c.why, r.Results)
		}
	}
	if r := find(sh, "n96", Options{}); len(r.Results) != 0 {
		t.Errorf("codes must not fuzzy match: %+v", r.Results)
	}
	if r := find(sh, "=tourniquit", Options{}); len(r.Results) != 0 {
		t.Errorf("exact words must not be corrected: %+v", r.Results)
	}
	if r := find(sh, "tourniquit match:exact", Options{}); len(r.Results) != 0 {
		t.Errorf("match:exact: %+v", r.Results)
	}
}

func TestLivePrefixAndFilters(t *testing.T) {
	sh := library(t)
	if r := find(sh, "tourn", Options{Live: true, Limit: 3}); len(r.Results) != 2 {
		t.Errorf("typing: %+v", r.Results)
	}
	if r := find(sh, "tourn", Options{Limit: 3}); len(r.Results) != 2 {
		t.Errorf("an unknown word falls back to its beginning: %+v", r.Results)
	}
	if r := find(sh, "tourniquet -test", Options{}); len(r.Results) != 1 {
		t.Errorf("negative: %+v", r.Results)
	}
	if r := find(sh, "type:pdf field", Options{}); len(r.Results) != 1 || r.Results[0].Kind != "pdf" {
		t.Errorf("type: %+v", r.Results)
	}
	if r := find(sh, "-type:pdf field", Options{}); len(r.Results) != 0 {
		t.Errorf("not type: %+v", r.Results)
	}
	if r := find(sh, `"attack heart"`, Options{}); len(r.Results) != 0 {
		t.Errorf("phrase order: %+v", r.Results)
	}
	r := find(sh, "tourniquet sort:za", Options{})
	if r.Results[0].Title != "Tourniquet test" {
		t.Errorf("sort: %+v", r.Results)
	}
}

func TestDamagedShardIsRejected(t *testing.T) {
	var buf bytes.Buffer
	sink := newSink()
	sink.add("word", 0, maskTitle)
	n, err := writeShard(&buf, []doc{{az: 1}}, sink.terms, sink.pairs)
	if err != nil {
		t.Fatal(err)
	}
	good := buf.Bytes()
	if _, err := loadShard(bytes.NewReader(good[:n-5]), n-5); err == nil {
		t.Error("truncated index accepted")
	}
	s, err := loadShard(bytes.NewReader(good), n)
	if err != nil {
		t.Fatal(err)
	}
	bad := append([]byte(nil), good...)
	bad[s.toc.Sections["dict"].Off] ^= 0xff
	if _, err := loadShard(bytes.NewReader(bad), n); err == nil {
		t.Error("damaged word list accepted")
	}
}

func TestRareWordKeepsItsMeaning(t *testing.T) {
	docs := []fixtureDoc{{title: "Bowline", imp: 90}}
	for i := 0; i < 60; i++ {
		docs = append(docs, fixtureDoc{title: "Bowling club " + strconv.Itoa(i), imp: 100})
	}
	r := find(fixture(t, docs), "bowline", Options{Limit: 5})
	if r.DidYouMean != "bowling" || r.Results[0].Title != "Bowline" || len(r.Corrections) != 0 {
		t.Errorf("%+v", r)
	}
}

func TestSynonyms(t *testing.T) {
	s, err := ParseSynonyms([]byte(`{"groups":[["myocardial infarction","heart attack"],["flashlight","torch"]]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Rewrite("signs of a heart attack"); !strings.Contains(got, "myocardial infarction") {
		t.Errorf("%q", got)
	}
	if got := s.Rewrite("torches"); got != "flashlight" {
		t.Errorf("%q", got)
	}
	if got := s.Rewrite("nothing here"); got != "" {
		t.Errorf("%q", got)
	}
}

// writeZim makes a small archive with an uncompressed cluster.
func writeZim(t *testing.T, path string) {
	t.Helper()
	type ent struct {
		ns         byte
		url, title string
		mime       uint16
		redirect   int
		blob       int
	}
	pages := []string{"<html><h2 id=\"Use\">Field application</h2><p>The <b>windlass strap</b> stops bleeding.</p></html>", "<html><p>Rope.</p><a class=\"external text\" href=\"geo:42.36,-71.06\">here</a></html>", "x", "12"}
	ents := []ent{
		{ns: 'C', url: "Bowline", mime: 0, blob: 1},
		{ns: 'C', url: "Stop_strap", title: "Stop strap", mime: 0xffff, redirect: 2},
		{ns: 'C', url: "Tourniquet", mime: 0, blob: 0},
		{ns: 'C', url: "style.css", mime: 1, blob: 2},
		{ns: 'M', url: "Title", mime: 2, blob: 3},
	}
	var body bytes.Buffer
	le := binary.LittleEndian
	mimes := "text/html\x00text/css\x00text/plain\x00\x00"
	body.Write(make([]byte, 80))
	mimePos := body.Len()
	body.WriteString(mimes)
	var cluster bytes.Buffer
	off := uint32(4 * (len(pages) + 1))
	for _, p := range pages {
		binary.Write(&cluster, le, off)
		off += uint32(len(p))
	}
	binary.Write(&cluster, le, off)
	for _, p := range pages {
		cluster.WriteString(p)
	}
	dirents := make([]uint64, len(ents))
	for i, e := range ents {
		dirents[i] = uint64(body.Len())
		binary.Write(&body, le, e.mime)
		body.WriteByte(0)
		body.WriteByte(e.ns)
		binary.Write(&body, le, uint32(0))
		if e.mime == 0xffff {
			binary.Write(&body, le, uint32(e.redirect))
		} else {
			binary.Write(&body, le, uint32(0))
			binary.Write(&body, le, uint32(e.blob))
		}
		body.WriteString(e.url + "\x00" + e.title + "\x00")
	}
	urlPos := body.Len()
	for _, d := range dirents {
		binary.Write(&body, le, d)
	}
	clusterData := body.Len() + 8
	clusterPtr := body.Len()
	binary.Write(&body, le, uint64(clusterData))
	body.WriteByte(1)
	body.Write(cluster.Bytes())
	checksum := body.Len()
	body.Write(make([]byte, 16))
	b := body.Bytes()
	le.PutUint32(b, 0x044D495A)
	le.PutUint16(b[4:], 6)
	le.PutUint32(b[24:], uint32(len(ents)))
	le.PutUint32(b[28:], 1)
	le.PutUint64(b[32:], uint64(urlPos))
	le.PutUint64(b[40:], uint64(urlPos))
	le.PutUint64(b[48:], uint64(clusterPtr))
	le.PutUint64(b[56:], uint64(mimePos))
	le.PutUint64(b[72:], uint64(checksum))
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestConstructionSymptomsFindFAQs(t *testing.T) {
	checkArticleSearch(t, articles.Construction, "construction", "practical", map[string]string{
		"crooked frame":   "crooked-frame",
		"board splitting": "board-splitting",
		"wood outdoors":   "outdoors",
	})
}

func TestPetCareSearch(t *testing.T) {
	checkArticleSearch(t, articles.PetCare, "pet-care", "medical", map[string]string{
		"dog ate chocolate": "chocolate",
		"cat won't eat":     "appetite",
		"cat can't pee":     "urinary-blockage",
		"dog bloat":         "bloat",
		"what can dogs eat": "dog-food",
		"what can cats eat": "cat-food",
	})
}

func checkArticleSearch(t *testing.T, c articles.Collection, folder, category string, queries map[string]string) {
	t.Helper()
	dir := t.TempDir()
	archive := filepath.Join(dir, c.Name+".zim")
	arts, err := articles.Load(filepath.Join("../../catalog", folder))
	if err != nil {
		t.Fatal(err)
	}
	if err := articles.Build(arts, c, archive, time.Now()); err != nil {
		t.Fatal(err)
	}
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo {
			return []ArchiveInfo{{Path: archive, Book: c.Name, ItemID: "howto-" + folder, Item: c.Title, Category: category}}
		},
		Deep: func() bool { return false },
	})
	m.Start()
	defer m.Close()
	deadline := time.Now().Add(10 * time.Second)
	for m.Status().Ready < 1 {
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", m.Status())
		}
		time.Sleep(20 * time.Millisecond)
	}
	for q, slug := range queries {
		r := m.Search(context.Background(), ParseQuery(q), Options{Limit: 5})
		if len(r.Results) == 0 || r.Results[0].Link != "/kiwix/content/"+c.Name+"/"+slug {
			t.Errorf("%q: %+v", q, r.Results)
		}
	}
}

func TestManagerBuildsAndSearchesArchive(t *testing.T) {
	dir := t.TempDir()
	zimPath := filepath.Join(dir, "demo_en_all_2026-01.zim")
	writeZim(t, zimPath)
	busy := false
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo {
			return []ArchiveInfo{{Path: zimPath, Book: "demo_en_all_2026-01", ItemID: "demo", Item: "Demo", Category: "reference"}}
		},
		Builtins: func() []Builtin {
			return []Builtin{{Stored: Stored{Title: "First aid guide", Link: "#/learn?g=first-aid", Item: "guides", Source: "Guides", Cat: "guides"}, Kind: KindGuide}}
		},
		Busy: func() bool { return busy },
		Deep: func() bool { return true },
	})
	m.Start()
	defer m.Close()
	deadline := time.Now().Add(10 * time.Second)
	for m.Status().Deep < 1 {
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", m.Status())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if u := m.Usage(); len(u) != 1 || u["demo"].Archives != 1 || u["demo"].Docs == 0 || u["demo"].Bytes == 0 || !u["demo"].Deep {
		t.Errorf("usage: %+v", u)
	}
	get := func(q string) *Response { return m.Search(context.Background(), ParseQuery(q), Options{Limit: 5}) }
	r := get("tourniquet")
	if len(r.Results) != 1 || r.Results[0].Link != "/kiwix/content/demo_en_all_2026-01/Tourniquet" || r.Results[0].Source != "Demo" {
		t.Fatalf("title: %+v", r)
	}
	if r := get("stop strap"); len(r.Results) != 1 || r.Results[0].Title != "Tourniquet" {
		t.Errorf("redirect name: %+v", r.Results)
	}
	if r := get("application"); len(r.Results) != 1 || r.Results[0].Why != "section" {
		t.Errorf("heading: %+v", r.Results)
	}
	if r := get("windlass"); len(r.Results) != 1 {
		t.Errorf("lead name: %+v", r.Results)
	}
	if r := get("style"); len(r.Results) != 0 {
		t.Errorf("assets must not be indexed: %+v", r.Results)
	}
	if r := get("first aid in:guides"); len(r.Results) != 1 {
		t.Errorf("guide filter: %+v", r.Results)
	}
	if r := get("first aid -in:guides"); len(r.Results) != 0 {
		t.Errorf("guide exclusion: %+v", r.Results)
	}
	if r := get("tourniquet in:reference"); len(r.Results) != 1 {
		t.Errorf("category filter: %+v", r.Results)
	}
	if r := get("tourniquet -in:demo"); len(r.Results) != 0 {
		t.Errorf("source exclusion: %+v", r.Results)
	}
	// A damaged index is discarded and rebuilt.
	shard := filepath.Join(dir, "index", "demo_en_all_2026-01", "s00.idx")
	if err := os.WriteFile(shard, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	delete(m.indexes, "demo_en_all_2026-01")
	m.mu.Unlock()
	m.Kick()
	deadline = time.Now().Add(10 * time.Second)
	for len(get("tourniquet").Results) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("index was not rebuilt")
		}
		time.Sleep(50 * time.Millisecond)
		m.clearCache()
	}
}

func pbVarint(b *bytes.Buffer, v uint64) {
	var t [binary.MaxVarintLen64]byte
	b.Write(t[:binary.PutUvarint(t[:], v)])
}

func pbBytes(b *bytes.Buffer, field int, d []byte) {
	pbVarint(b, uint64(field)<<3|2)
	pbVarint(b, uint64(len(d)))
	b.Write(d)
}

type tileFeature struct {
	name, class string
	px, py      int
}

// vectorLayer encodes a Mapbox vector tile layer.
func vectorLayer(name string, feats []tileFeature) []byte {
	var l bytes.Buffer
	pbBytes(&l, 1, []byte(name))
	vals := []string{}
	val := func(s string) uint64 {
		for i, v := range vals {
			if v == s {
				return uint64(i)
			}
		}
		vals = append(vals, s)
		return uint64(len(vals) - 1)
	}
	for _, f := range feats {
		var tags, geom, ft bytes.Buffer
		pbVarint(&tags, 0)
		pbVarint(&tags, val(f.name))
		pbVarint(&tags, 1)
		pbVarint(&tags, val(f.class))
		pbVarint(&geom, 1<<3|1)
		pbVarint(&geom, uint64(f.px)<<1)
		pbVarint(&geom, uint64(f.py)<<1)
		pbBytes(&ft, 2, tags.Bytes())
		pbBytes(&ft, 4, geom.Bytes())
		pbBytes(&l, 2, ft.Bytes())
	}
	pbBytes(&l, 3, []byte("name"))
	pbBytes(&l, 3, []byte("class"))
	for _, v := range vals {
		var x bytes.Buffer
		pbBytes(&x, 1, []byte(v))
		pbBytes(&l, 4, x.Bytes())
	}
	return l.Bytes()
}

func vectorTile(roads, places []tileFeature) string {
	var t bytes.Buffer
	pbBytes(&t, 3, vectorLayer("transportation_name", roads))
	pbBytes(&t, 3, vectorLayer("place", places))
	return t.String()
}

// writeTileZim writes an uncompressed map archive holding tiles by URL.
func writeTileZim(t *testing.T, path string, urls []string, tiles []string) {
	t.Helper()
	le := binary.LittleEndian
	var body, cluster bytes.Buffer
	body.Write(make([]byte, 80))
	mimePos := body.Len()
	body.WriteString("application/x-protobuf\x00\x00")
	off := uint32(4 * (len(tiles) + 1))
	for _, p := range tiles {
		binary.Write(&cluster, le, off)
		off += uint32(len(p))
	}
	binary.Write(&cluster, le, off)
	for _, p := range tiles {
		cluster.WriteString(p)
	}
	dirents := make([]uint64, len(urls))
	for i, u := range urls {
		dirents[i] = uint64(body.Len())
		binary.Write(&body, le, uint16(0))
		body.WriteByte(0)
		body.WriteByte('C')
		binary.Write(&body, le, uint32(0))
		binary.Write(&body, le, uint32(0))
		binary.Write(&body, le, uint32(i))
		body.WriteString(u + "\x00\x00")
	}
	urlPos := body.Len()
	for _, d := range dirents {
		binary.Write(&body, le, d)
	}
	clusterPtr := body.Len()
	binary.Write(&body, le, uint64(clusterPtr+8))
	body.WriteByte(1)
	body.Write(cluster.Bytes())
	checksum := body.Len()
	body.Write(make([]byte, 16))
	b := body.Bytes()
	le.PutUint32(b, 0x044D495A)
	le.PutUint16(b[4:], 6)
	le.PutUint32(b[24:], uint32(len(urls)))
	le.PutUint32(b[28:], 1)
	le.PutUint64(b[32:], uint64(urlPos))
	le.PutUint64(b[40:], uint64(urlPos))
	le.PutUint64(b[48:], uint64(clusterPtr))
	le.PutUint64(b[56:], uint64(mimePos))
	le.PutUint64(b[72:], uint64(checksum))
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

const unitsPerTile = worldUnits >> 14 // full-detail test fixtures

func TestStreetsAreFoundByNameAndTown(t *testing.T) {
	dir := t.TempDir()
	zimPath := filepath.Join(dir, "maps_en_test_2026-01.zim")
	writeTileZim(t, zimPath, []string{"tiles/14/3000/6000.pbf", "tiles/14/9000/6000.pbf"}, []string{
		vectorTile([]tileFeature{{"Main Street", "minor", 100, 100}, {"Elm Road", "tertiary", 200, 200}, {"I 25", "motorway", 50, 50}}, []tileFeature{{"Denver", "city", 300, 300}}),
		vectorTile([]tileFeature{{"Main Street", "minor", 100, 100}, {"Hurricaine Road", "minor", 200, 300}}, []tileFeature{{"Boulder", "town", 300, 300}}),
	})
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo {
			return []ArchiveInfo{{Path: zimPath, Book: "maps_en_test_2026-01", ItemID: "maps", Item: "Map", Category: "maps"}}
		},
		Builtins: func() []Builtin {
			return []Builtin{{Stored: Stored{Title: "Hurricane preparation", Link: "#/x", Item: "guides", Cat: "guides"}, Kind: KindGuide}}
		},
		Deep: func() bool { return true },
	})
	m.Start()
	defer m.Close()
	for deadline := time.Now().Add(10 * time.Second); m.Status().Deep < 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", m.Status())
		}
	}
	get := func(q string) *Response { return m.Search(context.Background(), ParseQuery(q), Options{Limit: 5}) }
	r := get("main st boulder")
	if len(r.Results) != 1 || r.Results[0].Title != "Main Street" || r.Results[0].Kind != "street" {
		t.Fatalf("%+v", r)
	}
	if x := r.Results[0]; !strings.HasPrefix(x.Snippet, "Near Boulder") || !strings.Contains(x.Link, "/index.html#lat=") {
		t.Errorf("wrong occurrence chosen: %+v", x)
	}
	if x := get("main street").Results[0]; !strings.HasPrefix(x.Snippet, "Near Denver") || len(x.Also) != 1 || x.Also[0].Source != "Boulder" {
		t.Errorf("biggest place first, others linked: %+v", x)
	}
	if r := get("elm rd boulder"); !r.Partial {
		t.Errorf("that street isn't near that town, so this is only a partial match: %+v", r)
	}
	if r := get("main elm boulder"); len(r.Results) != 0 && r.Results[0].Title == "Elm Road" && !r.Partial {
		t.Errorf("%+v", r)
	}
	if r := get("denver"); len(r.Results) != 1 || r.Results[0].Kind != "place" || r.Results[0].Zoom != 12 {
		t.Errorf("a town is found by name, and streets near it aren't: %+v", r.Results)
	}
	if r := get("elm rd type:street"); len(r.Results) != 1 {
		t.Errorf("abbreviation and type filter: %+v", r.Results)
	}
	if r := get("elm rd -type:street"); len(r.Results) != 0 {
		t.Errorf("type exclusion: %+v", r.Results)
	}
	if r := get("main street -in:maps"); len(r.Results) != 0 {
		t.Errorf("source exclusion: %+v", r.Results)
	}
	if r := get("I-25"); len(r.Results) != 1 || r.Results[0].Title != "I 25" {
		t.Errorf("road code: %+v", r.Results)
	}
	r = get("hurricaine")
	if len(r.Corrections) != 1 || r.Corrections[0].To != "hurricane" {
		t.Errorf("a street's misspelling must not hide a typo: %+v", r)
	}
	x, y := uint32(9000*unitsPerTile), uint32(6000*unitsPerTile)
	la, lo := streetLatLon(x, y)
	near := m.Search(context.Background(), ParseQuery("main street"), Options{Limit: 5, Near: &[2]float64{la, lo}})
	if got := near.Results[0]; got.Near != "Boulder" || got.Also[0].Source != "Denver" {
		t.Errorf("the closest occurrence should lead a map search: %+v", got)
	}
	pins := MapPins(near, &[2]float64{la, lo}, 12, 10)
	if len(pins) != 2 || pins[0].Near != "Boulder" || pins[1].Near != "Denver" {
		t.Errorf("pins: %+v", pins)
	}
	if lat, lon, z, ok := zim.MapSpot([]byte(`<a href="../index.html#lat=18.21097&amp;lon=-78.13603&amp;zoom=8">`)); !ok || lat != 18.21097 || lon != -78.13603 || z != 8 {
		t.Errorf("place position: %v %v %v %v", lat, lon, z, ok)
	}
	if lat, lon := streetLatLon(1<<17, 1<<17); lat > 0.01 || lat < -0.01 || lon > 0.01 || lon < -0.01 {
		t.Errorf("origin: %v %v", lat, lon)
	}
}

func TestLanguageDetection(t *testing.T) {
	for u, want := range map[string]string{"www.ready.gov/ko/plan": "ko", "medlineplus.gov/spanish/ency/x": "es", "www.ready.gov/plan": "en", "medlineplus.gov/languages/gout.html": "mul", "Water/filter": "en"} {
		if got := langCode(pathLang(u)); got != want {
			t.Errorf("%s: %s want %s", u, got, want)
		}
	}
	if l, base := subpageLang("Rainwater_harvesting/es", "Rainwater harvesting/es"); langCode(l) != "es" || base != "Rainwater harvesting" {
		t.Errorf("subpage %v %q", l, base)
	}
	if l, _ := subpageLang("Air_cooler/mr", "Air cooler/mr"); langCode(l) != "mr" {
		t.Errorf("marathi subpage: %v", l)
	}
	for _, u := range []string{"Yes/No", "AC/DC", "TCP/IP", "Page/en", "Guide/Quiz", "Plan/faq"} {
		if l, _ := subpageLang(u, u); l != langEnglish {
			t.Errorf("%s is not a translation", u)
		}
	}
	es := "<html lang=en><p>La cosecha de agua de lluvia es una de las formas para recoger el agua que cae en los techos y se guarda en un tanque para el uso de la casa y del jardin por la familia con una bomba.</p>"
	en := "<html lang=en><p>Rainwater harvesting is the collection of the water that falls on a roof and it is stored in a tank for use in the house and for the garden with a pump that was built by the family.</p>"
	if got := langCode(pageLang([]byte(es))); got != "es" {
		t.Errorf("spanish text: %s", got)
	}
	if got := langCode(pageLang([]byte(en))); got != "en" {
		t.Errorf("english text: %s", got)
	}
	if got := langCode(scriptLang("Сбор дождевой воды")); got != "ru" {
		t.Errorf("script: %s", got)
	}
	if ResolveLink("a/b", "../c%20d#x") != "a/c d" || ResolveLink("", "./Foo") != "Foo" || ResolveLink("", "https://x/y") != "" {
		t.Error("link resolution")
	}
}

func TestBacklinksAndLanguageFilter(t *testing.T) {
	sh := fixture(t, []fixtureDoc{{title: "Water"}, {title: "Rain"}, {title: "Agua"}})
	sh[0].s.lang[2] = langIndex["es"]
	q := ParseQuery("agua")
	r := find(sh, "agua", Options{})
	if len(r.Results) != 0 || len(r.Langs) != 1 || r.Langs[0].ID != "es" {
		t.Errorf("hidden by default, and counted: %+v", r)
	}
	if r := searchShards(context.Background(), ParseQuery("agua lang:all"), sh, Options{}, func(h *hit) (*Result, error) { return &Result{Title: "x"}, nil }); len(r.Results) != 1 {
		t.Errorf("lang:all %+v %v", r, q.Lang)
	}
	l := newLinkTable(3, 2)
	l.add(0, 2)
	l.add(0, 1)
	l.add(1, 2)
	var buf bytes.Buffer
	n, err := writeShard(&buf, make([]doc, 3), []string{"w"}, []uint64{0<<32 | 0<<maskBits | maskTitle}, l)
	if err != nil {
		t.Fatal(err)
	}
	s, err := loadShard(bytes.NewReader(buf.Bytes()), n)
	if err != nil {
		t.Fatal(err)
	}
	total, ids, err := s.backlinks(0)
	if err != nil || total != 2 || len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Errorf("%d %v %v", total, ids, err)
	}
	if total, _, _ := s.backlinks(2); total != 0 {
		t.Error("no links")
	}
}

func TestBaseMapWaterKinds(t *testing.T) {
	for tag, want := range map[string]string{
		"spring": "Spring", "water_point": "Water point", "drinking_water": "Mapped drinking water",
	} {
		for _, name := range []string{"", "Trailhead Tap"} {
			if got := featureTypes[poiType("poi", "", tag, name)].label; got != want {
				t.Errorf("%s %q: got %q, want %q", tag, name, got, want)
			}
		}
	}
}

func TestBaseMapWaterHonorsRestrictions(t *testing.T) {
	keys := [][]byte{[]byte("access"), []byte("drinking_water"), []byte("foot"), []byte("foot:conditional")}
	values := []string{"public", "yes", "no", "customers", "no @ (winter)"}
	for _, c := range []struct {
		tags []byte
		want bool
	}{
		{nil, true}, {[]byte{0, 0, 1, 1}, true}, {[]byte{0, 0, 1, 2}, false},
		{[]byte{0, 0, 2, 3}, false}, {[]byte{0, 0, 3, 4}, false},
	} {
		if got := tileWaterAllowed(c.tags, keys, func(i int) string { return values[i] }, len(values)); got != c.want {
			t.Errorf("tags %v: got %v, want %v", c.tags, got, c.want)
		}
	}
}

func TestEnglishPassages(t *testing.T) {
	for _, c := range []struct {
		text, path string
		want       bool
	}{
		{"Store at least one gallon of water per person per day for drinking and sanitation.", "www.ready.gov/water", true},
		{"Store at least one gallon of water per person per day.", "www.ready.gov/ko/water", false},
		{"각 사람당 하루에 최소 1갤런의 물을 보관하십시오. 식수와 위생을 위해 필요합니다.", "www.ready.gov/water", false},
		{"Храните не менее одного галлона воды на человека в день для питья и санитарии.", "A/Water", false},
		{"Almacene al menos un galón de agua por persona por día para beber y para la higiene de la casa y de los niños.", "A/Agua", false},
		{"Boil water for one minute (at 6,500 ft, three minutes) and let it cool.", "A/Water/es", false},
	} {
		if got := LikelyEnglish(c.text, c.path); got != c.want {
			t.Errorf("%q %q: got %v", c.text[:20], c.path, got)
		}
	}
}

func TestRoutePriority(t *testing.T) {
	// The service road is direct, but the extra distance on the primary is faster.
	m := routeManager(t, map[string]string{"tiles/14/8000/8000.pbf": roadTile([]tileLine{
		{class: "service", name: "Short", pts: [][2]int{{100, 1000}, {500, 1000}, {3500, 1000}, {4000, 1000}}},
		{class: "primary", name: "Fast", pts: [][2]int{{500, 1000}, {2000, 2200}, {3500, 1000}}},
	}, nil)})
	at := func(x int32) [2]float64 {
		return routeLatLon(routePt{8000*routeExtent + x, 8000*routeExtent + 1000})
	}
	stops := [][2]float64{at(200), at(3900)}
	route := func(priority string, closed ...RouteClosure) *RouteResult {
		r, err := m.RouteWithPriority(t.Context(), "m", "drive", stops, closed, priority)
		if err != nil || len(r.Gaps) != 0 {
			t.Fatalf("%s: %v %+v", priority, err, r)
		}
		return r
	}
	fast, short := route("fast"), route("short")
	if fast.Meters <= short.Meters || fast.Minutes >= short.Minutes || route("").Meters != fast.Meters {
		t.Fatalf("fast %+v, short %+v", fast, short)
	}
	p := at(2000)
	if r := route("short", RouteClosure{Lat: p[0], Lon: p[1], Meters: 20}); r.Meters != fast.Meters {
		t.Fatalf("short route ignored closure: %+v", r)
	}
}

func TestMapViewportSearch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "maps_en_view_2026-01.zim")
	// A small local street below both the live and submitted name cutoffs.
	var far []tileFeature
	for i := 0; i < 165; i++ {
		far = append(far, tileFeature{"Orchard " + strconv.Itoa(i) + " Road", "primary", 100, 100})
	}
	urls := []string{"tiles/14/3413/6203.pbf", "tiles/14/4960/6049.pbf"}
	tiles := []string{
		vectorTile([]tileFeature{{"Orchard Finch Road", "minor", 100, 100}, {"Elm Street", "minor", 100, 100}, {"City Park Road", "primary", 100, 100}}, []tileFeature{{"Foxton", "village", 300, 300}}),
		vectorTile(append(far, tileFeature{"Elm Street", "primary", 100, 100}), []tileFeature{{"Bigtown", "city", 300, 300}}),
	}
	// The road at the center is named after a park just outside the view.
	var park bytes.Buffer
	pbBytes(&park, 3, vectorLayer("park", []tileFeature{{"City Park", "park", 100, 100}}))
	urls = append(urls, "tiles/14/3416/6203.pbf")
	tiles = append(tiles, park.String())
	for i := 0; i < 40; i++ {
		urls = append(urls, "tiles/14/"+strconv.Itoa(5100+i*32)+"/6049.pbf")
		tiles = append(tiles, vectorTile([]tileFeature{{"Elm Street", "minor", 100, 100}}, []tileFeature{{"Town " + strconv.Itoa(i), "town", 300, 300}}))
	}
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo {
			return []ArchiveInfo{{Path: path, Book: "maps_en_view_2026-01", Category: "maps", ItemID: "maps"}}
		},
		Deep: func() bool { return true },
	})
	writeTileZim(t, path, urls, tiles)
	m.Start()
	defer m.Close()
	for deadline := time.Now().Add(10 * time.Second); m.Status().Deep < 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", m.Status())
		}
	}
	lat, lon := streetLatLon(3413*unitsPerTile, 6203*unitsPerTile)
	opt := MapOptions{Book: "maps_en_view_2026-01", Near: &[2]float64{lat, lon}, Zoom: 13, Limit: 60}
	for _, live := range []bool{true, false} {
		opt.Live = live
		for q, want := range map[string]string{"city park": "feature", "city park road": "street", "city park rd": "street"} {
			got := m.SearchMap(t.Context(), q, opt).Pins
			if len(got) == 0 || got[0].Kind != want {
				t.Errorf("%s live=%v: want %s, got %+v", q, live, want, got)
			}
		}
		for q, want := range map[string]string{"orchard": "Foxton", "elm street": "Foxton", "elm street bigtown": "Bigtown"} {
			got := m.SearchMap(t.Context(), q, opt).Pins
			if len(got) == 0 || !strings.HasPrefix(got[0].Near, want) {
				t.Errorf("%s live=%v: want %s, got %+v", q, live, want, got[:min(len(got), 1)])
			}
		}
	}
	if got := m.SearchMap(t.Context(), "elm street", opt); len(got.Pins) != 42 || got.InitialCount(opt) != 1 {
		t.Errorf("want one local match and all 42 available, got %d of %d", got.InitialCount(opt), len(got.Pins))
	}
	opt.Zoom = 2
	if got := (&mapSearch{opt: opt}).proximity(lat, lon, 1); got != 0 {
		t.Errorf("world view added %v points", got)
	}
}

func TestMapInitialCount(t *testing.T) {
	for _, tc := range []struct {
		scores []float64
		want   int
	}{
		{nil, 0},
		{[]float64{165, 137, 135}, 1},
		{[]float64{202, 200, 198, 172, 172}, 3},
		{[]float64{160, 149, 138, 127, 116}, 3},
		{make([]float64, 45), 30}, // tied or unscored results
	} {
		var r MapResponse
		for _, score := range tc.scores {
			r.Pins = append(r.Pins, MapPin{score: score})
		}
		if got := r.InitialCount(MapOptions{}); got != tc.want {
			t.Errorf("scores %v: got %d, want %d", tc.scores, got, tc.want)
		}
	}
	opt := MapOptions{Near: &[2]float64{40, -105}, Zoom: 14}
	r := MapResponse{Pins: []MapPin{{Lat: 40, Lon: -105, score: 156}, {Lat: 42, Lon: -79, score: 155}}}
	if r.InitialCount(opt) != 1 || r.InitialCount(MapOptions{}) != 2 {
		t.Error("distant namesake should be on the next page only in the local view")
	}
}

func TestMapFilterDistant(t *testing.T) {
	denver := [2]float64{39.7392, -104.9903}
	view := MapOptions{Near: &denver, Zoom: 14, Bounds: &[4]float64{39.726, -105.019, 39.752, -104.961}}
	for _, tc := range []struct {
		name        string
		zoom, score float64
		relaxed     string
		want        int
	}{
		{"local park", 14, 183, "", 2},
		{"regional view", 7, 183, "", 3},
		{"world view", 2, 183, "", 3},
		{"weak local match", 14, 130, "", 3},
		{"relaxed query", 14, 183, "words", 3},
	} {
		view.Zoom = tc.zoom
		r := MapResponse{Total: 3, Relaxed: tc.relaxed, Pins: []MapPin{
			{Title: "City Park", Lat: 39.7454, Lon: -104.9503, score: tc.score},
			{Title: "Park City", Lat: 40.646, Lon: -111.498, score: 125},
			{Title: "City Park Road", Lat: 39.744, Lon: -104.956, score: 120},
		}}
		r.FilterDistant(view)
		if len(r.Pins) != tc.want || r.Total != tc.want || r.Pins[len(r.Pins)-1].Title != "City Park Road" {
			t.Errorf("%s: %+v", tc.name, r)
		}
	}
	// Strong matches well away from the screen must still work.
	r := MapResponse{Pins: []MapPin{{Title: "Market Street", Lat: 37.78, Lon: -122.41, score: 255}, {Title: "Market Street", Lat: 37.71, Lon: -122.44, score: 230}}}
	r.FilterDistant(view)
	if len(r.Pins) != 2 {
		t.Error("lost matches in a different city")
	}
}

func TestMapNameQualifiers(t *testing.T) {
	p := &placeIndex{}
	if !p.qualifiedLandmark("United States Capitol", "capitol", 38.89, -77.01) ||
		p.qualifiedLandmark("Capitol Supermarket", "Capitol", 38.89, -77.01) ||
		p.qualifiedLandmark("Colorado State Capitol", "State Capitol", 38.89, -77.01) {
		t.Error("only a matching geographical qualifier may be omitted")
	}
	terms := []*mapTerm{{word: "whole"}, {word: Stem("foods")}}
	if !storeName("Whole Foods Market", terms, "Grocery") || storeName("Whole Foods Drive", terms, "Grocery") ||
		storeName("Whole Foods Market", terms, "Pharmacy") {
		t.Error("store suffix must name the store's category")
	}
}

func TestMapPackExactName(t *testing.T) {
	opt := MapOptions{Near: &[2]float64{40, -105}, Zoom: 14}
	var r MapResponse
	r.MergePackPins("Juniper Coffee", opt, []MapPin{
		{Title: "Juniper Coffee Road", Lat: 40, Lon: -105},
		{Title: "Juniper Coffee", Lat: 40.2, Lon: -105},
	})
	if len(r.Pins) != 2 || r.Pins[0].Title != "Juniper Coffee" {
		t.Errorf("nearby prefix displaced exact pack match: %+v", r.Pins)
	}
}

func TestViewportShapeAndPackRanking(t *testing.T) {
	opt := MapOptions{Near: &[2]float64{60, 179.9}, Bounds: &[4]float64{59.97, 179.6, 60.03, 180.2}, Zoom: 11, Limit: 2}
	ms := mapSearch{opt: opt}
	// The far end of this wide screen crosses the date line. A closer
	// point beyond the narrow north edge should receive less weight.
	if ms.proximity(60, -179.85, 1) <= ms.proximity(60.1, 179.9, 1) {
		t.Error("expected the on-screen match to get the larger bonus")
	}
	opt.Near = &[2]float64{39.74, -104.99}
	opt.Bounds = nil
	local := MapPin{Title: "Bannock Street", Kind: "street", Lat: 39.74, Lon: -104.99, score: 190}
	far := MapPin{Title: "1200 Bannock Street", Type: "address", Lat: 42, Lon: -71}
	r := MapResponse{Pins: []MapPin{local}}
	r.MergePackPins("Bannock", opt, []MapPin{far, {Title: "Bannock Street", Lat: 39.7401, Lon: -104.99}})
	if len(r.Pins) != 2 || r.Pins[0].Kind != "street" || r.Pins[1].Title != far.Title {
		t.Errorf("duplicate or distant address first: %+v", r.Pins)
	}
	r = MapResponse{Pins: []MapPin{local}}
	r.MergePackPins("1200 Bannock", opt, []MapPin{far})
	if r.Pins[0].Title != far.Title {
		t.Errorf("explicit house number lost: %+v", r.Pins)
	}
}
