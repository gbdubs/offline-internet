package findex

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/gbdubs/offline-internet/internal/zim"
)

// Links to the web that Ark can answer itself. Each installed archive says,
// from its name and its own description, which web addresses it holds copies
// of: a Wikipedia archive holds en.wikipedia.org/wiki/…, a Stack Exchange
// archive its site's questions, Project Gutenberg its books by number, and an
// archived website its own pages. A link found in any article is then read in
// Ark when some archive has the page, and marked as leaving Ark when none does.

// LinkTarget is where a web address can be read in Ark.
type LinkTarget struct {
	Link   string   `json:"link,omitempty"`   // a page in Ark
	Source string   `json:"source,omitempty"` // the collection it comes from
	Title  string   `json:"title,omitempty"`
	Map    *MapSpot `json:"map,omitempty"` // or a place on Ark's maps
}

// MapSpot is a position a map link points at.
type MapSpot struct {
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Zoom float64 `json:"zoom,omitempty"`
}

// capture is what one archive can answer.
type capture struct {
	a     *archiveIndex
	size  int64
	kind  int // which kind of site, below
	hosts map[string]bool

	once      sync.Once
	gutenberg map[string]string // ebook number to entry
}

const (
	capWiki = iota
	capStackExchange
	capGutenberg
	capSite
)

// wikiProjects are the Wikimedia projects, by the archive name's first part.
var wikiProjects = map[string]string{"wikipedia": "wikipedia.org", "wiktionary": "wiktionary.org", "wikivoyage": "wikivoyage.org",
	"wikisource": "wikisource.org", "wikibooks": "wikibooks.org", "wikiquote": "wikiquote.org", "wikinews": "wikinews.org",
	"wikiversity": "wikiversity.org", "mdwiki": "mdwiki.org"}

var stackSites = map[string]bool{"stackoverflow.com": true, "superuser.com": true, "serverfault.com": true, "askubuntu.com": true, "mathoverflow.net": true, "stackapps.com": true}

// captureFor works out what an archive can answer.
func captureFor(a *archiveIndex) *capture {
	if a.zim == nil {
		return nil
	}
	c := &capture{a: a, size: a.zim.Size, hosts: map[string]bool{}}
	name := a.info.Book
	first, rest, _ := strings.Cut(name, "_")
	lang, _, _ := strings.Cut(rest, "_")
	if lang == "en-simple" { // the Simple English wikis are at simple.<project>.org
		lang = "simple"
	}
	switch {
	case wikiProjects[first] != "":
		c.kind = capWiki
		domain := wikiProjects[first]
		if first == "mdwiki" {
			c.hosts[domain] = true
			c.hosts["www."+domain] = true
		} else if lang != "" {
			c.hosts[lang+"."+domain] = true
			c.hosts[lang+".m."+domain] = true
		}
	case first == "gutenberg" || strings.HasPrefix(name, "ark_en_gutenberg-"):
		c.kind = capGutenberg
		c.hosts["gutenberg.org"], c.hosts["www.gutenberg.org"] = true, true
	case strings.Contains(first, ".") && (stackSites[first] || strings.HasSuffix(first, ".stackexchange.com")):
		c.kind = capStackExchange
		c.hosts[first] = true
	case strings.Contains(first, "."): // an archived website, named for its domain
		c.kind = capSite
		c.hosts[strings.TrimPrefix(first, "www.")] = true
	}
	// An archive that names the site it copies covers that site's pages too.
	if src, err := url.Parse(strings.TrimSpace(a.zim.Metadata("Source"))); err == nil && src.Host != "" && len(c.hosts) == 0 {
		c.kind = capSite
		c.hosts[strings.TrimPrefix(strings.ToLower(src.Host), "www.")] = true
	}
	if len(c.hosts) == 0 {
		return nil
	}
	return c
}

// covers says whether a host is one this archive copies.
func (c *capture) covers(host string) bool {
	if c.hosts[host] {
		return true
	}
	if c.kind == capSite {
		return c.hosts[strings.TrimPrefix(host, "www.")]
	}
	return false
}

var (
	stackQuestion = regexp.MustCompile(`^/(?:questions|q)/(\d+)(?:/([^/?#]+))?`)
	gutenbergBook = regexp.MustCompile(`^/(?:ebooks|files|cache/epub)/(\d+)`)
	gutenbergFile = regexp.MustCompile(`\.(\d+)\.html$`)
)

// candidates lists the entries a web address might be stored as.
func (c *capture) candidates(u *url.URL) []string {
	switch c.kind {
	case capWiki:
		title := ""
		if t, ok := strings.CutPrefix(u.EscapedPath(), "/wiki/"); ok {
			title, _ = url.PathUnescape(t)
		} else if u.Path == "/w/index.php" {
			title = u.Query().Get("title")
		}
		title = strings.ReplaceAll(strings.TrimSpace(title), " ", "_")
		if title == "" || strings.Contains(title, ":") && !strings.HasPrefix(strings.ToLower(title), "category:") {
			return nil // Special:, File:, Talk: pages aren't in archives
		}
		out := []string{title}
		if r, n := utf8.DecodeRuneInString(title); unicode.IsLower(r) {
			out = append(out, string(unicode.ToUpper(r))+title[n:])
		}
		return out
	case capStackExchange:
		m := stackQuestion.FindStringSubmatch(u.Path)
		if m == nil {
			return nil
		}
		out := []string{}
		if m[2] != "" {
			out = append(out, "questions/"+m[1]+"/"+m[2])
		}
		if e := firstWithPrefix(c.a.zim, "questions/"+m[1]+"/"); e != "" {
			out = append(out, e)
		}
		return append(out, "questions/"+m[1])
	case capGutenberg:
		m := gutenbergBook.FindStringSubmatch(u.Path)
		if m == nil {
			return nil
		}
		if strings.HasPrefix(c.a.info.Book, "ark_en_gutenberg-") {
			return []string{m[1] + "/pg" + m[1] + "-images.html"}
		}
		c.once.Do(c.indexGutenberg)
		if e := c.gutenberg[m[1]]; e != "" {
			return []string{e}
		}
		return nil
	}
	// An archived website keeps each page under its address.
	p := strings.TrimPrefix(u.EscapedPath(), "/")
	p, _ = url.PathUnescape(p)
	host := strings.ToLower(u.Host)
	var out []string
	for _, h := range []string{host, "www." + strings.TrimPrefix(host, "www."), strings.TrimPrefix(host, "www.")} {
		base := h + "/" + p
		if u.RawQuery != "" {
			out = append(out, base+"?"+u.RawQuery)
		}
		out = append(out, base, strings.TrimSuffix(base, "/"), strings.TrimSuffix(base, "/")+"/index.html")
	}
	if p != "" {
		out = append(out, p, strings.TrimSuffix(p, "/"))
	} else {
		out = append(out, "index.html", "index")
	}
	return out
}

// indexGutenberg maps ebook numbers to entries once: book pages end in
// ".1342.html". The book itself is preferred over its cover page.
func (c *capture) indexGutenberg() {
	c.gutenberg = map[string]string{}
	c.a.zim.Scan(func(e *zim.Entry) bool {
		if e.Namespace != 'C' && e.Namespace != 'A' {
			return true
		}
		if m := gutenbergFile.FindStringSubmatch(e.URL); m != nil {
			cur, seen := c.gutenberg[m[1]]
			if !seen || strings.Contains(cur, "_cover") && !strings.Contains(e.URL, "_cover") {
				c.gutenberg[m[1]] = e.URL
			}
		}
		return true
	})
}

func firstWithPrefix(a *zim.Archive, prefix string) string {
	found := ""
	for _, ns := range []byte{'C', 'A'} {
		a.ScanPrefix(ns, prefix, func(e *zim.Entry) bool {
			found = e.URL
			return false
		})
		if found != "" {
			break
		}
	}
	return found
}

// linkCache remembers answers until the installed archives change.
type linkCache struct {
	mu       sync.Mutex
	gen      int
	captures []*capture
	answers  map[string]*LinkTarget
}

func (m *Manager) linkCaptures() []*capture {
	m.mu.RLock()
	gen := m.indexGen
	m.mu.RUnlock()
	lc := &m.links
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if lc.captures != nil && lc.gen == gen {
		return lc.captures
	}
	m.mu.RLock()
	var caps []*capture
	for _, a := range m.indexes {
		if c := captureFor(a); c != nil {
			caps = append(caps, c)
		}
	}
	m.mu.RUnlock()
	// The largest archive is the most complete: full Wikipedia before a subset.
	slices.SortFunc(caps, func(a, b *capture) int { return cmp.Compare(b.size, a.size) })
	lc.captures, lc.gen, lc.answers = caps, gen, map[string]*LinkTarget{}
	return caps
}

// ResolveLinks finds which web addresses Ark can show itself, and where. An
// address missing from the answer is one Ark can't.
func (m *Manager) ResolveLinks(addrs []string) map[string]*LinkTarget {
	caps := m.linkCaptures()
	out := map[string]*LinkTarget{}
	lc := &m.links
	for _, raw := range addrs {
		lc.mu.Lock()
		t, known := lc.answers[raw]
		lc.mu.Unlock()
		if !known {
			t = resolveLink(raw, caps)
			lc.mu.Lock()
			if len(lc.answers) > 50000 {
				lc.answers = map[string]*LinkTarget{}
			}
			lc.answers[raw] = t
			lc.mu.Unlock()
		}
		if t != nil {
			out[raw] = t
		}
	}
	return out
}

func resolveLink(raw string, caps []*capture) *LinkTarget {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if spot := mapLinkSpot(host, u); spot != nil {
		return &LinkTarget{Map: spot}
	}
	frag := ""
	if u.Fragment != "" {
		frag = "#" + url.PathEscape(u.Fragment)
	}
	for _, c := range caps {
		if !c.covers(host) {
			continue
		}
		for _, cand := range c.candidates(u) {
			e, err := findEntry(c.a.zim, cand)
			if err != nil || e == nil || (e.Mime != "" && !strings.HasPrefix(e.Mime, "text/html") && !strings.HasPrefix(e.Mime, "application/pdf")) {
				continue
			}
			return &LinkTarget{Link: "/kiwix/content/" + c.a.info.Book + "/" + escapeZimURL(e.URL) + frag, Source: c.a.label(),
				Title: stripSuffix(e.Name(), c.a.man.Suffixes)}
		}
	}
	return nil
}

// mapLinkSpot reads a position from links to online maps, which Ark's own
// maps can show instead.
func mapLinkSpot(host string, u *url.URL) *MapSpot {
	num := func(s string) (float64, bool) {
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return f, err == nil
	}
	spot := func(lat, lon, zoom float64) *MapSpot {
		if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			return nil
		}
		return &MapSpot{lat, lon, zoom}
	}
	q := u.Query()
	switch {
	case strings.HasSuffix(host, "openstreetmap.org"):
		if m := regexp.MustCompile(`map=(\d+(?:\.\d+)?)/(-?[\d.]+)/(-?[\d.]+)`).FindStringSubmatch(u.Fragment); m != nil {
			z, _ := num(m[1])
			lat, ok1 := num(m[2])
			lon, ok2 := num(m[3])
			if ok1 && ok2 {
				return spot(lat, lon, z)
			}
		}
		if lat, ok1 := num(q.Get("mlat")); ok1 {
			if lon, ok2 := num(q.Get("mlon")); ok2 {
				z, _ := num(q.Get("zoom"))
				return spot(lat, lon, z)
			}
		}
	case strings.Contains(host, "google.") && strings.Contains(u.Path, "/maps"):
		if m := regexp.MustCompile(`@(-?[\d.]+),(-?[\d.]+)(?:,(\d+(?:\.\d+)?)z)?`).FindStringSubmatch(u.Path); m != nil {
			lat, _ := num(m[1])
			lon, _ := num(m[2])
			z, _ := num(m[3])
			return spot(lat, lon, z)
		}
	case strings.HasPrefix(host, "geohack.") || (host == "tools.wmflabs.org" && strings.Contains(u.Path, "geohack")):
		// Wikipedia's coordinates: params=39_44_21_N_104_59_3_W or 39.7392_N_104.9903_W.
		if lat, lon, ok := geohackParams(q.Get("params")); ok {
			return spot(lat, lon, 14)
		}
	}
	return nil
}

func geohackParams(p string) (lat, lon float64, ok bool) {
	parts := strings.Split(p, "_")
	read := func(i int, pos, neg string) (float64, int, bool) {
		var vals []float64
		for ; i < len(parts); i++ {
			s := strings.ToUpper(parts[i])
			if s == pos || s == neg {
				v := 0.0
				for k, x := range vals {
					v += x / float64([]int{1, 60, 3600}[min(k, 2)])
				}
				if s == neg {
					v = -v
				}
				return v, i + 1, len(vals) > 0
			}
			f, err := strconv.ParseFloat(parts[i], 64)
			if err != nil {
				return 0, i, false
			}
			vals = append(vals, f)
		}
		return 0, i, false
	}
	lat, i, ok1 := read(0, "N", "S")
	lon, _, ok2 := read(i, "E", "W")
	return lat, lon, ok1 && ok2
}
