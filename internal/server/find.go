package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"html"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/docsearch"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/lands"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/places"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
	"github.com/gbdubs/offline-internet/internal/userdata"
	"github.com/gbdubs/offline-internet/web"
)

func (s *Server) newFinder() *findex.Manager {
	m := findex.NewManager(s.Lib.Path("index"), findex.Hooks{
		Archives: s.indexArchives,
		Builtins: s.indexBuiltins,
		Busy:     func() bool { return s.Jobs.Active() || s.Land.Active() },
		SpareBytes: func() int64 {
			disk, err := sysinfo.DiskAt(s.Lib.Root)
			if err != nil {
				return 0
			}
			v, _ := s.downloadSpace(disk.Free)["available"].(int64)
			return v - 512<<20 // always leave room to breathe
		},
		Deep: func() bool { return !s.Lib.Settings().NoDeepIndex },
	})
	if syn, err := findex.ParseSynonyms(catalog.SynonymData()); err == nil {
		m.SetSynonyms(syn)
	}
	return m
}

func (s *Server) indexArchives() []findex.ArchiveInfo {
	var out []findex.ArchiveInfo
	for _, in := range s.Lib.List() {
		if in.Item != nil && in.Item.Kind == catalog.KindPlaces { // named points for maps
			for _, f := range in.Files {
				name := filepath.Base(f.Path)
				ext := filepath.Ext(name)
				if (ext == places.Ext || ext == lands.Ext) && !strings.HasPrefix(name, "._") {
					out = append(out, findex.ArchiveInfo{Path: s.Lib.Path(f.Path), Book: strings.TrimSuffix(name, ext), ItemID: in.ID,
						Item: in.Item.Title, Category: "places", Updated: in.Version})
				}
			}
			continue
		}
		if in.Item == nil || in.Item.Kind != catalog.KindZIM {
			continue
		}
		for _, f := range in.Files {
			name := filepath.Base(f.Path)
			if !strings.HasSuffix(name, ".zim") || strings.HasPrefix(name, "._") {
				continue
			}
			out = append(out, findex.ArchiveInfo{Path: s.Lib.Path(f.Path), Book: strings.TrimSuffix(name, ".zim"), ItemID: in.ID,
				Item: in.Item.Title, Category: in.Item.Category, Updated: in.Version, Multi: len(in.Files) > 1})
		}
	}
	return out
}

var arkPages = []struct{ title, link, words string }{
	{"Ask", "#/ask", "assistant chat ai question llm model conversation"},
	{"Learn", "#/learn", "guides courses study teach"},
	{"Library", "#/library", "collections browse books"},
	{"Parts & materials", "#/parts", "repair measurement sheet identify screws fittings compare dimensions"},
	{"Saved", "#/saved", "bookmarks history conversations favorites"},
	{"Maps", "#/maps", "map navigation directions places"},
	{"Get Content", "#/manage", "download add install more catalog"},
	{"Downloads", "#/downloads", "queue progress speed manager"},
	{"Copy to Drive", "#/copy", "clone usb backup share friend"},
	{"Phone", "#/phone", "tethering android iphone kiwix mobile"},
	{"Care & Updates", "#/care", "health repair corruption update version index"},
	{"Workshop", "#/workshop", "edit change modify source code editor vim pi coding build"},
	{"Help", "#/help", "handbook instructions how documentation support"},
	{"Settings", "#/settings", "preferences appearance toolbar address bar bookmark star voice dictation"},
	{"About", "#/about", "version license information"},
}

// indexBuiltins lists what can be found besides archive contents: guides,
// collections, standalone documents and Ark's own pages.
func (s *Server) indexBuiltins() []findex.Builtin {
	var out []findex.Builtin
	add := func(kind uint8, st findex.Stored, extra string, boost uint8) {
		out = append(out, findex.Builtin{Stored: st, Kind: kind, Extra: extra, Boost: boost})
	}
	if guides, err := catalog.LoadGuides(); err == nil {
		for _, g := range guides {
			var words []string
			link := "#/learn?g=" + url.QueryEscape(g.ID)
			for i, st := range g.Stages {
				words = append(words, st.Title, st.Goal)
				add(findex.KindGuide, findex.Stored{Title: st.Title, Link: link + "&s=" + strconv.Itoa(i), Snippet: st.Goal, Source: g.Title + " guide", Item: "guides", Cat: "guides"}, strings.Join(st.Learn, " "), 0)
			}
			add(findex.KindGuide, findex.Stored{Title: g.Title, Link: link, Snippet: g.Summary, Source: "Learning guides", Item: "guides", Cat: "guides"},
				g.Summary+" "+strings.Join(words, " "), 40)
		}
	}
	for _, in := range s.Lib.List() {
		if in.Item == nil || in.Item.Kind != catalog.KindZIM {
			continue
		}
		for _, f := range in.Files {
			book := strings.TrimSuffix(filepath.Base(f.Path), ".zim")
			add(findex.KindCollection, findex.Stored{Title: in.Item.Title, Link: "/kiwix/content/" + book + "/", Snippet: in.Item.Description,
				Source: in.Item.Title, Item: in.ID, Cat: in.Item.Category}, in.Item.Description+" "+strings.Join(in.Item.Tags, " "), 10)
			break
		}
	}
	for _, d := range docsearch.List(s.Lib) {
		add(findex.KindPDF, findex.Stored{Title: d.Title, Link: d.Link, Source: d.Item, Item: d.ItemID, Cat: d.Category}, d.Item, 20)
	}
	if pages, err := catalog.LoadHandbook(); err == nil {
		for _, p := range pages {
			add(findex.KindPage, findex.Stored{Title: p.Title, Link: p.Href(), Snippet: p.Summary, Source: "Ark help", Item: "ark", Cat: "ark"}, p.Keywords+" "+strings.Join(p.Text, " "), 20)
		}
	}
	out = append(out, partsBuiltins()...)
	for _, p := range arkPages {
		add(findex.KindPage, findex.Stored{Title: p.title, Link: p.link, Source: "Ark", Item: "ark", Cat: "ark"}, p.words, 0)
	}
	return out
}

// The search manager refreshes built-ins as archives change. Decode the
// immutable embedded reference only once, even during long indexing runs.
var partsBuiltins = sync.OnceValue(func() []findex.Builtin {
	var out []findex.Builtin
	add := func(title, link, snippet, extra string, boost uint8) {
		out = append(out, findex.Builtin{Kind: findex.KindPage, Extra: extra, Boost: boost, Part: true,
			Stored: findex.Stored{Title: title, Link: link, Snippet: snippet, Source: "Parts & materials", Item: "ark", Cat: "ark"}})
	}
	// Index the same records the browser displays, including alternate markings.
	var parts struct {
		Families []struct {
			ID, Name, Aliases, Features string
			Records                     []struct{ ID, Name, Aliases, Features, Properties, Uses string }
		}
		Jobs []struct {
			Title, Advice string
			Items         []string
		}
	}
	if data, err := web.Files.ReadFile("parts.json"); err == nil && json.Unmarshal(data, &parts) == nil {
		for _, f := range parts.Families {
			add(f.Name, "#/parts?family="+url.QueryEscape(f.ID),
				f.Features, f.Aliases, 10)
			for _, r := range f.Records {
				snippet := cmp.Or(r.Properties, r.Features, f.Features)
				add(r.Name, "#/parts?id="+url.QueryEscape(r.ID),
					snippet, f.Name+" "+f.Aliases+" "+r.Aliases+" "+r.Uses, 0)
			}
		}
		for _, j := range parts.Jobs {
			add(j.Title, "#/parts?id="+strings.Join(j.Items, ","),
				j.Advice, "", 0)
		}
	}
	return out
})

// findQuery merges the typed query with the filter controls.
func findQuery(r *http.Request) *findex.Query {
	v := r.URL.Query()
	q := findex.ParseQuery(v.Get("q"))
	list := func(k string) []string {
		var out []string
		for _, x := range strings.Split(v.Get(k), ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return out
	}
	q.In = append(q.In, list("in")...)
	q.Not = append(q.Not, list("not")...)
	for _, t := range list("type") {
		if n := findex.NormalizeType(t); n != "" {
			q.Types = append(q.Types, n)
		}
	}
	for _, t := range list("xtype") {
		if n := findex.NormalizeType(t); n != "" {
			q.NotTypes = append(q.NotTypes, n)
		}
	}
	if q.Sort == "" {
		q.Sort = findex.NormalizeSort(v.Get("sort"))
	}
	if q.Match == "" && v.Get("match") == "exact" {
		q.Match = "exact"
	}
	if q.Lang == "" {
		q.Lang = findex.NormalizeLang(v.Get("lang"))
	}
	if q.Scope == "" {
		if sc := v.Get("scope"); sc == "names" || sc == "text" {
			q.Scope = sc
		}
	}
	return q
}

func intParam(r *http.Request, k string, def, lo, hi int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(k))
	if err != nil {
		return def
	}
	return min(max(n, lo), hi)
}

func (s *Server) apiFind(w http.ResponseWriter, r *http.Request) (any, error) {
	q := findQuery(r)
	opt := findex.Options{Live: r.URL.Query().Get("live") == "1", Limit: intParam(r, "limit", 30, 1, 100), Offset: intParam(r, "offset", 0, 0, 5000)}
	resp := &findex.Response{Results: []findex.Result{}, Sources: []findex.Facet{}, Types: []findex.Facet{}}
	if q.Scope != "text" && len(q.Terms) > 0 {
		resp = s.Find.Search(r.Context(), q, opt)
	}
	return map[string]any{"query": q, "response": resp, "index": s.Find.Status()}, nil
}

// apiFindMap finds streets and places for the map screen.
func (s *Server) apiFindMap(w http.ResponseWriter, r *http.Request) (any, error) {
	v := r.URL.Query()
	raw := strings.TrimSpace(v.Get("q"))
	book := v.Get("book")
	opt := findex.MapOptions{Book: book, Live: v.Get("live") == "1", Limit: 30, Zoom: 4}
	if z, err := strconv.ParseFloat(v.Get("zoom"), 64); err == nil {
		opt.Zoom = z
	}
	lat, e1 := strconv.ParseFloat(v.Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(v.Get("lon"), 64)
	if e1 == nil && e2 == nil {
		opt.Near = &[2]float64{lat, lon}
	}
	resp := s.Find.SearchMap(r.Context(), raw, opt)
	if !opt.Live && len(raw) >= 2 {
		s.packPins(r.Context(), raw, opt, resp)
	}
	if resp.DrinkingWater == "install" && s.Lib.Get(places.DrinkingWaterSet) != nil {
		resp.DrinkingWater = "indexing"
	}
	out := map[string]any{"pins": resp.Pins, "outside": resp.Outside, "total": resp.Total, "corrections": resp.Corrections, "understood": resp.Understood,
		"relaxed": resp.Relaxed, "streets": book == "" || s.Find.HasStreets(book), "millis": resp.Millis}
	if resp.DrinkingWater != "" {
		out["drinkingWater"] = resp.DrinkingWater
	}
	if len(resp.Pins) == 0 && raw != "" && !opt.Live && resp.DrinkingWater == "" {
		out["elsewhere"] = s.mapElsewhere(r.Context(), raw, book)
	}
	return out, nil
}

// apiMapRoute finds a way along roads and trails: points=lat,lon;lat,lon
func (s *Server) apiMapRoute(w http.ResponseWriter, r *http.Request) (any, error) {
	v := r.URL.Query()
	return s.offlineRoute(r, v)
}

// mapClosures are the roads and areas marked closed on the maps the map
// view shows. Hiding one, or the map it is on, is how to route as if it were
// open again.
func mapClosures(saved *userdata.Store) []findex.RouteClosure {
	var out []findex.RouteClosure
	for _, f := range saved.Closures() {
		out = append(out, findex.RouteClosure{Lat: f.Points[0][0], Lon: f.Points[0][1], Meters: f.Meters})
	}
	return out
}

// apiPlacesView lists places from installed places sets inside a map view.
func (s *Server) apiPlacesView(w http.ResponseWriter, r *http.Request) (any, error) {
	b, zoom, err := mapView(r)
	if err != nil {
		return nil, err
	}
	return map[string]any{"places": s.Find.PlacesIn(b[0], b[1], b[2], b[3], zoom, 700), "drinkingWater": s.Find.DrinkingWaterAvailable()}, nil
}

// mapView reads a map's view from bbox=south,west,north,east and zoom.
func mapView(r *http.Request) (b [4]float64, zoom float64, err error) {
	v := r.URL.Query()
	parts := strings.Split(v.Get("bbox"), ",")
	if len(parts) != 4 {
		return b, 0, errors.New("bbox must be south,west,north,east")
	}
	for i, p := range parts {
		f, err := strconv.ParseFloat(p, 64)
		if err != nil || math.IsNaN(f) {
			return b, 0, errors.New("bbox must be numbers")
		}
		b[i] = f
	}
	zoom, _ = strconv.ParseFloat(v.Get("zoom"), 64)
	return b, zoom, nil
}

// apiMapArticles lists articles about places in a map's view, such as the
// Wikipedia pages of towns and landmarks.
func (s *Server) apiMapArticles(w http.ResponseWriter, r *http.Request) (any, error) {
	b, zoom, err := mapView(r)
	if err != nil {
		return nil, err
	}
	return map[string]any{"articles": s.Find.ArticlesIn(b[0], b[1], b[2], b[3], zoom, 160), "available": s.Find.HasMapArticles()}, nil
}

// apiMapAbout finds the article about something clicked on a map: a town or
// landmark near where it is, or with chain=1, a chain of stores.
func (s *Server) apiMapAbout(w http.ResponseWriter, r *http.Request) (any, error) {
	v := r.URL.Query()
	lat, _ := strconv.ParseFloat(v.Get("lat"), 64)
	lon, _ := strconv.ParseFloat(v.Get("lon"), 64)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if a := s.Find.AboutPlace(ctx, v.Get("name"), v.Get("book"), lat, lon, v.Get("chain") == "1"); a != nil {
		return map[string]any{"article": a}, nil
	}
	return map[string]any{}, nil
}

// apiMapSnap finds the nearest road or trail to a position.
func (s *Server) apiMapSnap(w http.ResponseWriter, r *http.Request) (any, error) {
	v := r.URL.Query()
	lat, e1 := strconv.ParseFloat(v.Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(v.Get("lon"), 64)
	if e1 != nil || e2 != nil || lat < -85 || lat > 85 || lon < -180 || lon > 180 {
		return nil, errors.New("that map position isn't valid")
	}
	return s.Find.SnapToRoad(v.Get("book"), v.Get("mode"), lat, lon)
}

// mapElsewhere looks in the other indexes when a map search finds nothing.
func (s *Server) mapElsewhere(ctx context.Context, raw, book string) map[string]any {
	maps := []map[string]any{}
	for _, b := range s.Kiwix.Books() {
		if b.Name == book || !strings.HasPrefix(b.Name, "maps_") {
			continue
		}
		if r := s.Find.SearchMap(ctx, raw, findex.MapOptions{Book: b.Name, Limit: 3}); len(r.Pins) > 0 {
			maps = append(maps, map[string]any{"book": b.Name, "title": b.Title, "count": r.Total, "first": r.Pins[0].Title})
		}
	}
	q := findex.ParseQuery(raw)
	q.NotTypes = append(q.NotTypes, "street", "place")
	r := s.Find.Search(ctx, q, findex.Options{Limit: 5})
	top := []map[string]any{}
	for _, x := range r.Results {
		top = append(top, map[string]any{"title": x.Title, "link": x.Link, "source": x.Source, "kind": x.Kind})
	}
	return map[string]any{"maps": maps, "library": top, "libraryTotal": r.Total}
}

// apiFindText runs the slower full-text search with the same filters.
func (s *Server) apiFindText(w http.ResponseWriter, r *http.Request) (any, error) {
	q := findQuery(r)
	if t := strings.TrimSpace(r.URL.Query().Get("text")); t != "" {
		q.Text = t // the words after typo correction
	}
	out := map[string]any{"results": []findex.Result{}, "total": 0}
	if q.Text == "" || q.Scope == "names" {
		return out, nil
	}
	start := time.Now()
	limit, offset := intParam(r, "limit", 30, 1, 100), intParam(r, "offset", 0, 0, 5000)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	personalHits := requestProfile(r).search(ctx, q, false)
	// Page the two independent indexes together. Filtering a Kiwix page
	// can hide hits, so advance by the requested count, not the rows shown.
	end := min(offset+limit, len(personalHits))
	page := personalHits[min(offset, end):end:end]
	out["nextOffset"] = offset + limit
	out["more"] = offset+limit < len(personalHits)
	if !wantsArticles(q) {
		out["results"], out["total"] = page, len(personalHits)
		return out, nil
	}
	in, not := s.Find.MatchSources(q.In), s.Find.MatchSources(q.Not)
	allowed := func(book, item string) bool {
		k := book + "|" + item
		return (in == nil || in[k]) && !not[k]
	}
	label := map[string]kiwix.Book{}
	var names []string
	for _, b := range s.Kiwix.Books() {
		label[b.Name] = b
		if allowed(b.Name, b.ItemID) {
			names = append(names, b.Name)
		}
	}
	results := []findex.Result{}
	total, hidden := 0, 0
	var searchErr error
	if len(names) > 0 {
		hits, n, err := s.Kiwix.SearchFrom(ctx, q.Text, names, limit, offset)
		searchErr, total = err, n
		for _, h := range hits {
			b := label[h.BookName]
			source := h.Book
			item := s.Lib.Get(b.ItemID)
			if item != nil && item.Item != nil && len(item.Files) == 1 {
				source = item.Item.Title
			}
			if excludedByWords(q, h.Title, h.Snippet) {
				continue
			}
			lang := s.Find.TextLang(h.BookName, h.Link, h.Title, h.Snippet)
			if !langWanted(q.Lang, lang) {
				hidden++
				continue
			}
			results = append(results, findex.Result{Lang: strings.TrimPrefix(lang, "en"), Title: s.Find.CleanTitle(h.BookName, h.Title), Link: h.Link, Kind: "article", Item: b.ItemID, Source: source,
				Category: h.Category, Book: h.BookName, Snippet: h.Snippet, Why: "text", Size: h.WordCount * 6})
		}
	}
	// Spotlight can look inside documents when the drive allows it.
	if offset == 0 {
		for _, d := range docsearch.Search(ctx, s.Lib, q.Text, 12) {
			if (len(q.In) == 0 || findex.MatchStored(q.In, d.ItemID, d.Category, d.Item)) && !findex.MatchStored(q.Not, d.ItemID, d.Category, d.Item) {
				results = append(results, findex.Result{Title: d.Title, Link: d.Link, Kind: "pdf", Item: d.ItemID, Source: d.Item, Category: d.Category, Why: "text", Size: int(d.Size)})
			}
		}
	}
	results = append(page, results...)
	out["more"] = offset+limit < max(total, len(personalHits))
	out["results"], out["total"], out["millis"], out["otherLanguages"] = results, total+len(personalHits), int(time.Since(start).Milliseconds()), hidden
	if searchErr != nil {
		out["error"] = searchErr.Error()
	}
	return out, nil
}

func langWanted(want, lang string) bool {
	return want == "all" || lang == want || (want == "" && lang == "en")
}

// apiRelated gathers what connects to an article.
func (s *Server) apiRelated(w http.ResponseWriter, r *http.Request) (any, error) {
	v := r.URL.Query()
	link, lang := v.Get("link"), findex.NormalizeLang(v.Get("lang"))
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	fetch := link
	if i := strings.IndexAny(fetch, "#"); i >= 0 {
		fetch = fetch[:i]
	}
	var page []byte
	if strings.HasPrefix(fetch, kiwix.Root+"/") {
		page, _, _ = s.Kiwix.Fetch(ctx, fetch)
	}
	out := s.Find.Related(link, page, lang)
	title := out.Title
	if title == "" {
		title = v.Get("title")
	}
	same := []findex.Result{}
	if q := findex.ParseQuery(title); len(q.Terms) > 0 {
		q.Lang = lang
		q.NotTypes = []string{"street", "page"}
		for _, x := range s.Find.Search(ctx, q, findex.Options{Limit: 16}).Results {
			if x.Link != fetch && !(x.Book == out.Book && out.Book != "" && findex.Fold(x.Title) == findex.Fold(title)) {
				same = append(same, x)
			}
		}
	}
	return map[string]any{"links": out, "sameTopic": same, "title": title}, nil
}

// apiRelatedMentions finds pages whose text contains the article's title.
func (s *Server) apiRelatedMentions(w http.ResponseWriter, r *http.Request) (any, error) {
	v := r.URL.Query()
	title, link, lang := strings.TrimSpace(v.Get("title")), v.Get("link"), findex.NormalizeLang(v.Get("lang"))
	results := []findex.Result{}
	if title == "" {
		return map[string]any{"results": results, "total": 0}, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	hits, total, _ := s.Kiwix.Search(ctx, `"`+strings.ReplaceAll(title, `"`, " ")+`"`, nil, 40)
	for _, h := range hits {
		l := s.Find.TextLang(h.BookName, h.Link, h.Title, h.Snippet)
		if h.Link == link || !langWanted(lang, l) || findex.Fold(h.Title) == findex.Fold(title) {
			continue
		}
		results = append(results, findex.Result{Title: s.Find.CleanTitle(h.BookName, h.Title), Link: h.Link, Kind: "article", Source: h.Book, Book: h.BookName, Snippet: h.Snippet})
		if len(results) == 20 {
			break
		}
	}
	return map[string]any{"results": results, "total": total}, nil
}

// apiBrowse lists one source in title order.
func (s *Server) apiBrowse(w http.ResponseWriter, r *http.Request) (any, error) {
	v := r.URL.Query()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	return s.Find.Browse(ctx, v.Get("book"), v.Get("at"), intParam(r, "pos", 0, 0, 1<<31-1), intParam(r, "limit", 60, 10, 200), findex.NormalizeLang(v.Get("lang"))), nil
}

func wantsArticles(q *findex.Query) bool {
	for _, t := range q.NotTypes {
		if t == "article" {
			return false
		}
	}
	if len(q.Types) == 0 {
		return true
	}
	for _, t := range q.Types {
		if t == "article" || t == "pdf" {
			return true
		}
	}
	return false
}

func excludedByWords(q *findex.Query, title, snippet string) bool {
	var hay map[string]bool
	for _, t := range q.Terms {
		if !t.Neg {
			continue
		}
		if hay == nil {
			hay = map[string]bool{}
			for _, x := range findex.Tokenize(title + " " + snippet) {
				hay[x.Text] = true
			}
		}
		for _, w := range t.Words {
			if hay[w] {
				return true
			}
		}
	}
	return false
}

var (
	paraRE    = regexp.MustCompile(`(?is)<p[ >].*?</p>`)
	headingRE = regexp.MustCompile(`(?is)<h([23])\b([^>]*)>(.*?)</h[23]>`)
	idRE      = regexp.MustCompile(`(?i)\bid="([^"]+)"`)
	anyTagRE  = regexp.MustCompile(`(?s)<[^>]*>`)
	refMarkRE = regexp.MustCompile(`\[(\d+|[a-z]|note \d+|citation needed)\]`)
	// leadImageRE finds an article's first sizable picture, usually its infobox's.
	leadImageRE = regexp.MustCompile(`(?is)<img[^>]+src="([^"]+\.(?:jpe?g|png|webp)[^"]*)"[^>]*\bwidth="(?:[89][0-9]|[1-9][0-9]{2,})"`)
	coordRE     = regexp.MustCompile(`#lat=(-?[0-9.]+)&(?:amp;)?lon=(-?[0-9.]+)`)
)

func cleanHTML(b string) string {
	t := html.UnescapeString(anyTagRE.ReplaceAllString(b, " "))
	t = refMarkRE.ReplaceAllString(t, "")
	return strings.Join(strings.Fields(t), " ")
}

// apiFindPeek gives a short preview of a result, and the section matching the
// query when there is one, reading only the pages actually on screen.
func (s *Server) apiFindPeek(w http.ResponseWriter, r *http.Request) (any, error) {
	link := r.URL.Query().Get("link")
	if !strings.HasPrefix(link, kiwix.Root+"/content/") || strings.HasSuffix(strings.ToLower(link), ".pdf") {
		return map[string]string{}, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	b, ctype, err := s.Kiwix.Fetch(ctx, link)
	if err != nil || !strings.HasPrefix(ctype, "text/html") {
		return map[string]string{}, nil
	}
	page := string(b)
	out := map[string]string{}
	lead := r.URL.Query().Get("lead") == "1" // the opening of an article, for a map's card
	if lead {
		if m := leadImageRE.FindStringSubmatch(page); m != nil {
			out["image"] = resolveLink(link, html.UnescapeString(m[1]))
		}
	}
	if m := coordRE.FindStringSubmatch(page); m != nil && !lead {
		lat, _ := strconv.ParseFloat(m[1], 64)
		lon, _ := strconv.ParseFloat(m[2], 64)
		out["snippet"] = formatCoords(lat, lon)
		return out, nil
	}
	want := map[string]bool{}
	for _, t := range findex.Tokenize(r.URL.Query().Get("q")) {
		if !findex.IsStop(t.Text) && !strings.ContainsAny(t.Text, ":") {
			want[t.Text] = true
		}
	}
	if len(want) > 0 {
		best := 0
		for _, h := range headingRE.FindAllStringSubmatch(page, 200) {
			text := cleanHTML(h[3])
			n := 0
			for _, t := range findex.Tokenize(text) {
				if want[t.Text] {
					n++
				}
			}
			if n > best {
				if id := idRE.FindStringSubmatch(h[2]); id != nil {
					best, out["section"], out["anchor"] = n, text, id[1]
				}
			}
		}
	}
	room := 260
	if lead {
		room = 520
	}
	for _, p := range paraRE.FindAllString(page, 12) {
		if t := cleanHTML(p); len(t) >= 70 {
			if len(t) > room {
				t = strings.TrimRight(t[:strings.LastIndexByte(t[:room], ' ')], " ,;:") + "…"
			}
			out["snippet"] = t
			break
		}
	}
	return out, nil
}

func formatCoords(lat, lon float64) string {
	ns, ew := "N", "E"
	if lat < 0 {
		ns, lat = "S", -lat
	}
	if lon < 0 {
		ew, lon = "W", -lon
	}
	return strconv.FormatFloat(lat, 'f', 4, 64) + "° " + ns + ", " + strconv.FormatFloat(lon, 'f', 4, 64) + "° " + ew
}

func (s *Server) apiFindStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{"index": s.Find.Status(), "deep": !s.Lib.Settings().NoDeepIndex}, nil
}

func (s *Server) apiFindRebuild(w http.ResponseWriter, r *http.Request) (any, error) {
	s.Find.Rebuild()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiFindSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Deep bool `json:"deep"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.Lib.UpdateSettings(func(c *library.Settings) { c.NoDeepIndex = !req.Deep }); err != nil {
		return nil, err
	}
	s.Find.Kick()
	return map[string]bool{"ok": true}, nil
}

// resolveLink makes a link found in a page absolute, relative to the page's own.
func resolveLink(page, ref string) string {
	base, err := url.Parse(page)
	if err != nil {
		return ""
	}
	u, err := base.Parse(ref)
	if err != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") || u.Host != "" {
		return "" // only the archive's own pictures
	}
	return u.String()
}

// apiLinksResolve says which web addresses Ark can show itself: pages in
// installed archives, and places on its maps. Addresses left out of the answer
// go to the internet.
func (s *Server) apiLinksResolve(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		URLs []string `json:"urls"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.URLs) > 2000 {
		req.URLs = req.URLs[:2000]
	}
	return map[string]any{"links": s.Find.ResolveLinks(req.URLs)}, nil
}
