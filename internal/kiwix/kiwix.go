// Package kiwix runs kiwix-serve over the installed ZIM archives and wraps
// its search and content APIs.
package kiwix

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
)

const Root = "/kiwix"

type Server struct {
	Lib *library.Library

	// syncMu lets one start or restart run at a time. Starting can take a
	// minute with many archives on a slow drive, so it is separate from mu,
	// which guards the state below and is only ever held briefly: status and
	// the list of books must answer while the server starts.
	syncMu  sync.Mutex
	mu      sync.Mutex
	gen     int // counts Stop calls, so a start that finishes after one gives way
	cmd     *exec.Cmd
	port    int
	running []string // zim paths currently served
	bad     map[string]string
	books   []Book
	lastErr string

	crashes int
	crashAt time.Time
}

type Book struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Lang     string `json:"lang"`
	Tags     string `json:"tags"`
	Articles int64  `json:"articles"`
	Link     string `json:"link"` // /kiwix/content/<name>
	Icon     string `json:"icon"`
	File     string `json:"file"` // archive file name
	ItemID   string `json:"itemId,omitempty"`
	Category string `json:"category,omitempty"`
}

func New(lib *library.Library) *Server { return &Server{Lib: lib, bad: map[string]string{}} }

func (s *Server) binary() string {
	return filepath.Join(s.Lib.RuntimeDir(), "kiwix-serve")
}

// Status describes the server for the UI.
func (s *Server) Status() (running bool, books int, lastErr string, bad map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := map[string]string{}
	for k, v := range s.bad {
		b[filepath.Base(k)] = v
	}
	return s.cmd != nil, len(s.books), s.lastErr, b
}

func (s *Server) zimPaths() []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range s.Lib.FilesOfKind(catalog.KindZIM) {
		if _, err := os.Stat(p); err == nil && !seen[p] && !strings.HasPrefix(filepath.Base(p), "._") {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// Sync (re)starts kiwix-serve if the set of installed archives changed.
func (s *Server) Sync() error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.mu.Lock()
	want := []string{}
	for _, p := range s.zimPaths() {
		if _, bad := s.bad[p]; !bad {
			want = append(want, p)
		}
	}
	if s.cmd != nil && equal(want, s.running) {
		s.mu.Unlock()
		return nil
	}
	s.stopLocked()
	gen := s.gen
	if len(want) == 0 {
		s.books = nil
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if _, err := os.Stat(s.binary()); err != nil {
		s.setErr("The Kiwix server is not installed yet.")
		return errors.New("The Kiwix server is not installed yet.")
	}
	for attempts := len(want) + 1; attempts > 0 && len(want) > 0; attempts-- {
		err, badFile := s.start(want, gen)
		if err == nil {
			s.setErr("")
			return nil
		}
		if errors.Is(err, errStopped) {
			return err
		}
		if badFile == "" && len(want) > 1 {
			badFile = s.isolateBad(want, gen)
		}
		if badFile == "" {
			s.setErr(err.Error())
			return err
		}
		// One damaged or incomplete archive stops kiwix-serve from starting at
		// all, so serve everything else.
		s.mu.Lock()
		for _, p := range want {
			if filepath.Base(p) == badFile {
				s.bad[p] = "This archive could not be opened. It may be incomplete or damaged; try re-downloading it."
			}
		}
		filtered := want[:0]
		for _, p := range want {
			if _, bad := s.bad[p]; !bad {
				filtered = append(filtered, p)
			}
		}
		s.mu.Unlock()
		want = filtered
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.New(s.lastErr)
}

var errStopped = errors.New("the library server was stopped")

func (s *Server) setErr(msg string) {
	s.mu.Lock()
	s.lastErr = msg
	s.mu.Unlock()
}

// isolateBad finds an archive that stops the server from running, by
// repeatedly halving the set, so one damaged file can't take down all search.
func (s *Server) isolateBad(want []string, gen int) string {
	items := want
	for len(items) > 1 {
		left := items[:len(items)/2]
		if err, named := s.start(left, gen); err == nil {
			s.stopTrial()
			items = items[len(items)/2:]
		} else if named != "" {
			return named
		} else if errors.Is(err, errStopped) {
			return ""
		} else {
			items = left
		}
	}
	if err, _ := s.start(items, gen); err == nil {
		s.stopTrial()
		return ""
	}
	return filepath.Base(items[0])
}

var badZimRE = regexp.MustCompile(`Unable to add the ZIM file '([^']+)'`)

// start runs kiwix-serve on these archives and waits for it to answer. The
// caller holds syncMu; mu is taken only to publish the running server.
func (s *Server) start(zims []string, gen int) (error, string) {
	port, err := freePort()
	if err != nil {
		return err, ""
	}
	args := []string{"--address", "127.0.0.1", "--port", fmt.Sprint(port), "--urlRootLocation", Root, "--threads", "8"}
	args = append(args, zims...)
	cmd := exec.Command(s.binary(), args...)
	logPath := s.Lib.Path("logs", "kiwix.log")
	logf := s.Lib.LogFile("kiwix.log")
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		logf.Close()
		return err, ""
	}
	s.Lib.TrackChild("kiwix-serve", cmd.Process.Pid)
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait(); logf.Close() }()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			b, _ := os.ReadFile(logPath)
			if m := badZimRE.FindSubmatch(b); m != nil {
				return fmt.Errorf("kiwix-serve rejected %s", m[1]), filepath.Base(string(m[1]))
			}
			return fmt.Errorf("kiwix-serve exited: %s", strings.TrimSpace(string(b))), ""
		case <-time.After(150 * time.Millisecond):
		}
		s.mu.Lock()
		stopped := s.gen != gen
		s.mu.Unlock()
		if stopped {
			cmd.Process.Kill()
			return errStopped, ""
		}
		resp, err := localClient.Get(base + Root + "/catalog/v2/root.xml")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				s.mu.Lock()
				if s.gen != gen { // stopped while it started
					s.mu.Unlock()
					cmd.Process.Kill()
					return errStopped, ""
				}
				s.cmd, s.port, s.running = cmd, port, append([]string(nil), zims...)
				s.books = nil
				s.mu.Unlock()
				go s.watch(cmd, exited)
				go s.refreshBooks()
				return nil, ""
			}
		}
	}
	cmd.Process.Kill()
	return errors.New("kiwix-serve did not start in time"), ""
}

func (s *Server) watch(cmd *exec.Cmd, exited chan error) {
	<-exited
	s.mu.Lock()
	if s.cmd == cmd {
		s.cmd = nil
		s.running = nil
		if time.Since(s.crashAt) > 5*time.Minute {
			s.crashes = 0
		}
		s.crashes++
		s.crashAt = time.Now()
		s.lastErr = "The search server stopped unexpectedly; Ark will restart it."
	}
	s.mu.Unlock()
}

func (s *Server) stopLocked() {
	if s.cmd != nil && s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	s.cmd, s.running = nil, nil
}

// stopTrial stops a server started only to test a set of archives.
func (s *Server) stopTrial() {
	s.mu.Lock()
	s.stopLocked()
	s.mu.Unlock()
}

// Stop stops the server, including one that is still starting.
func (s *Server) Stop() {
	s.mu.Lock()
	s.gen++
	s.stopLocked()
	s.mu.Unlock()
}

// ClearBad forgets rejected archives after content changes.
func (s *Server) ClearBad() {
	s.mu.Lock()
	s.bad = map[string]string{}
	s.mu.Unlock()
}

// errStarting is returned to callers that don't wait for the server to start.
var errStarting = errors.New("the library is still opening")

// base is the running server's address. Pages and searches wait for it to
// start; lists pass blocking=false and get errStarting while it does.
func (s *Server) base(blocking ...bool) (string, error) {
	s.mu.Lock()
	running := s.cmd != nil
	port := s.port
	wait := time.Duration(min(s.crashes, 12)) * 5 * time.Second
	cooling := !running && s.crashes > 0 && time.Since(s.crashAt) < wait
	s.mu.Unlock()
	if cooling { // don't spin if an archive keeps crashing the server
		return "", errors.New("the search server is restarting")
	}
	if !running {
		if len(blocking) > 0 && !blocking[0] {
			go s.Sync() // starts it, or finds a start already under way
			return "", errStarting
		}
		if err := s.Sync(); err != nil {
			return "", err
		}
		s.mu.Lock()
		running, port = s.cmd != nil, s.port
		s.mu.Unlock()
		if !running {
			return "", errors.New("no archives installed")
		}
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port), nil
}

// A redirect from archived content must never turn a local lookup into
// an internet request, whether followed by the reader or by the indexer.
var localClient = http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}}

func localRedirect(base *url.URL, loc string) (string, error) {
	if strings.Contains(loc, `\`) {
		return "", errors.New("invalid archive redirect")
	}
	u, err := base.Parse(loc)
	if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil || strings.HasPrefix(u.Path, "//") {
		return "", errors.New("archive redirect leaves Ark")
	}
	u.Scheme, u.Host = "", ""
	return u.String(), nil
}

// Proxy serves /kiwix/* by forwarding to kiwix-serve.
func (s *Server) Proxy() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base, err := s.base()
		if err != nil {
			http.Error(w, "Library not available: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		u, _ := url.Parse(base)
		p := httputil.NewSingleHostReverseProxy(u)
		p.ModifyResponse = func(resp *http.Response) error {
			resp.Header.Del("Refresh")
			if loc := resp.Header.Get("Location"); loc != "" {
				target, err := localRedirect(resp.Request.URL, loc)
				if err != nil {
					return err
				}
				resp.Header.Set("Location", target)
			}
			return nil
		}
		p.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "Library server error: "+err.Error(), http.StatusBadGateway)
		}
		p.ServeHTTP(w, r)
	})
}

// Books lists the archives kiwix-serve is serving.
func (s *Server) Books() []Book {
	s.mu.Lock()
	b := s.books
	s.mu.Unlock()
	if b == nil {
		s.refreshBooks()
		s.mu.Lock()
		b = s.books
		s.mu.Unlock()
	}
	return b
}

type opdsLocal struct {
	Entries []struct {
		Title    string `xml:"title"`
		Summary  string `xml:"summary"`
		Language string `xml:"language"`
		Name     string `xml:"name"`
		Tags     string `xml:"tags"`
		Articles int64  `xml:"articleCount"`
		Links    []struct {
			Rel  string `xml:"rel,attr"`
			Type string `xml:"type,attr"`
			Href string `xml:"href,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

func (s *Server) refreshBooks() {
	base, err := s.base(false)
	if err != nil {
		return
	}
	resp, err := localClient.Get(base + Root + "/catalog/v2/entries?count=-1")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var f opdsLocal
	if err := xml.NewDecoder(resp.Body).Decode(&f); err != nil {
		return
	}
	// Map archive file stems back to installed items.
	owner := map[string]*library.Installed{}
	for _, in := range s.Lib.List() {
		for _, file := range in.Files {
			owner[strings.TrimSuffix(filepath.Base(file.Path), ".zim")] = in
		}
	}
	var books []Book
	for _, e := range f.Entries {
		b := Book{Title: e.Title, Summary: e.Summary, Lang: e.Language, Tags: e.Tags, Articles: e.Articles}
		for _, l := range e.Links {
			switch {
			case l.Type == "text/html":
				b.Link = l.Href
			case strings.HasSuffix(l.Rel, "thumbnail"):
				b.Icon = l.Href
			}
		}
		b.Name = strings.TrimPrefix(b.Link, Root+"/content/")
		b.File = b.Name + ".zim"
		if in := owner[b.Name]; in != nil {
			b.ItemID = in.ID
			if in.Item != nil {
				b.Category = in.Item.Category
			}
		}
		books = append(books, b)
	}
	s.mu.Lock()
	s.books = books
	s.mu.Unlock()
}

type Result struct {
	Title     string `json:"title"`
	Link      string `json:"link"`
	Snippet   string `json:"snippet"`
	Book      string `json:"book"`
	BookName  string `json:"bookName"`
	Category  string `json:"category,omitempty"`
	WordCount int    `json:"words,omitempty"`
}

type rss struct {
	Channel struct {
		Total string `xml:"totalResults"` // formatted, e.g. "1,671"
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
			Book        struct {
				Title string `xml:"title"`
			} `xml:"book"`
			WordCount string `xml:"wordCount"` // formatted, e.g. "8,089"
		} `xml:"item"`
	} `xml:"channel"`
}

// Search runs a full-text query. If bookNames is empty, all books are searched.
// Books are grouped by language because kiwix-serve only searches
// same-language books together.
func (s *Server) Search(ctx context.Context, q string, bookNames []string, limit int) ([]Result, int, error) {
	return s.SearchFrom(ctx, q, bookNames, limit, 0)
}

// SearchFrom is Search starting at a later result.
func (s *Server) SearchFrom(ctx context.Context, q string, bookNames []string, limit, start int) ([]Result, int, error) {
	base, err := s.base()
	if err != nil {
		return nil, 0, err
	}
	books := s.Books()
	for i := 0; len(books) == 0 && i < 20; i++ { // the catalog may still be loading
		time.Sleep(250 * time.Millisecond)
		s.refreshBooks()
		books = s.Books()
	}
	byName := map[string]Book{}
	for _, b := range books {
		byName[b.Name] = b
	}
	groups := map[string][]string{}
	if len(bookNames) == 0 {
		for _, b := range books {
			groups[b.Lang] = append(groups[b.Lang], b.Name)
		}
	} else {
		for _, n := range bookNames {
			if b, ok := byName[n]; ok {
				groups[b.Lang] = append(groups[b.Lang], n)
			}
		}
	}
	if len(groups) == 0 {
		return nil, 0, nil
	}
	langs := make([]string, 0, len(groups))
	for l := range groups {
		langs = append(langs, l)
	}
	sort.Slice(langs, func(i, j int) bool { // English first, then biggest groups
		if (langs[i] == "eng") != (langs[j] == "eng") {
			return langs[i] == "eng"
		}
		return len(groups[langs[i]]) > len(groups[langs[j]])
	})
	var all []Result
	total := 0
	for _, lang := range langs {
		v := url.Values{}
		v.Set("pattern", q)
		v.Set("format", "xml")
		v.Set("pageLength", fmt.Sprint(limit))
		if start > 0 {
			v.Set("start", fmt.Sprint(start))
		}
		for _, n := range groups[lang] {
			v.Add("books.name", n)
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", base+Root+"/search?"+v.Encode(), nil)
		resp, err := localClient.Do(req)
		if err != nil {
			return nil, 0, err
		}
		var feed rss
		err = xml.NewDecoder(resp.Body).Decode(&feed)
		resp.Body.Close()
		if err != nil {
			continue // e.g. none of these books has a full-text index
		}
		total += atoiFormatted(feed.Channel.Total)
		for _, it := range feed.Channel.Items {
			r := Result{Title: it.Title, Link: it.Link, Snippet: cleanSnippet(it.Description), Book: it.Book.Title, WordCount: atoiFormatted(it.WordCount)}
			rest := strings.TrimPrefix(it.Link, Root+"/content/")
			if i := strings.Index(rest, "/"); i > 0 {
				r.BookName = rest[:i]
				r.Category = byName[r.BookName].Category
			}
			all = append(all, r)
		}
		if len(all) >= limit {
			break
		}
	}
	if len(all) > limit {
		all = all[:limit]
	}
	return all, total, nil
}

// atoiFormatted parses numbers kiwix-serve formats for display ("1,671", "1 671").
func atoiFormatted(s string) int {
	n, _ := strconv.Atoi(strings.NewReplacer(",", "", ".", "", " ", "", "\u00a0", "", "\u202f", "").Replace(strings.TrimSpace(s)))
	return n
}

var tagRE = regexp.MustCompile(`<[^>]+>`)

func cleanSnippet(s string) string {
	s = tagRE.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	return s
}

// Suggest returns title matches in one book.
func (s *Server) Suggest(ctx context.Context, book, term string, n int) ([]map[string]string, error) {
	base, err := s.base()
	if err != nil {
		return nil, err
	}
	v := url.Values{"content": {book}, "term": {term}, "count": {fmt.Sprint(n)}}
	req, _ := http.NewRequestWithContext(ctx, "GET", base+Root+"/suggest?"+v.Encode(), nil)
	resp, err := localClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out []map[string]string
	err = decodeJSON(resp.Body, &out)
	return out, err
}

// Fetch returns the raw bytes and content type of a library path (/kiwix/content/...).
func (s *Server) Fetch(ctx context.Context, p string) ([]byte, string, error) {
	body, kind, err := s.OpenContent(ctx, p)
	if err != nil {
		return nil, "", err
	}
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, 16<<20))
	return b, kind, err
}

// OpenContent streams a library document, including PDFs too large to
// read into memory with Fetch. The caller must close the returned body.
func (s *Server) OpenContent(ctx context.Context, p string) (io.ReadCloser, string, error) {
	base, err := s.base()
	if err != nil {
		return nil, "", err
	}
	if !strings.HasPrefix(p, Root+"/") {
		return nil, "", fmt.Errorf("not a library path: %s", p)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+p, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := localClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, "", fmt.Errorf("HTTP %d for %s", resp.StatusCode, p)
	}
	return resp.Body, resp.Header.Get("Content-Type"), nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
