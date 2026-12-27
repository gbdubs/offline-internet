package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/internal/docsearch"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/rag"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
	"github.com/gbdubs/offline-internet/internal/update"
	"github.com/gbdubs/offline-internet/internal/zim"
)

// Passage finding: instead of handing the assistant a list of article
// titles, find the paragraphs that answer its question. See internal/rag.

// passageModels is the catalog item holding the embedding and reranking models.
const passageModels = "passage-models"

// documentsBook names the passage index of the library's standalone documents.
const documentsBook = "documents"

// Passage indexing is automatic unless paused or excluded in Care & Updates.
const passagesOff = "off"

// passageAction is empty when no action is needed to start indexing.
// A floating library can run on a slow flash drive, so ask before writing.
func (s *Server) passageAction(set library.Settings) string {
	if set.PassageIndex == passagesOff {
		return "resume"
	}
	s.driveMedia()
	if s.floating && set.PassageIndex != "on" {
		return "start"
	}
	return ""
}

func (s *Server) passagePrompt(disk sysinfo.Disk, now time.Time) string {
	set := s.Lib.Settings()
	action := s.passageAction(set)
	if action == "" || set.Gift != "" || disk.ReadOnly || set.PassageReminder < 0 ||
		set.PassageReminder > now.Unix() || !s.Reranker.Available() {
		return ""
	}
	st := s.Passages.Status()
	if !st.Available || st.Chosen == 0 {
		return ""
	}
	free := s.passageBudget(disk.Free)
	for _, b := range st.Books {
		if !b.Complete && set.PassageIncluded(b.Item) && rag.Needs(b.Estimate, b.Passages) <= free {
			return action
		}
	}
	return ""
}

// Pausing is indefinite. A reminder can offer to resume, never do it.
func pausePassages(c *library.Settings) {
	c.PassageIndex = passagesOff
	if c.PassageReminder >= 0 {
		c.PassageReminder = time.Now().Add(24 * time.Hour).Unix()
	}
}

// PassagesURL is where ready-made passage indexes are published: the folder
// holding passages.json. Empty until Ark's are published; ARK_PASSAGES_URL
// overrides it.
var PassagesURL = ""

func passagesURL() string {
	if u := os.Getenv("ARK_PASSAGES_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return strings.TrimRight(PassagesURL, "/")
}

// passagesKey is the key ready-made indexes must be signed with: the
// release key. A development build, which has none, takes ARK_PASSAGES_KEY.
func passagesKey() string {
	if update.PublicKey != "" {
		return update.PublicKey
	}
	return os.Getenv("ARK_PASSAGES_KEY")
}

func (s *Server) newPassages() {
	llama := func() string { return filepath.Join(s.Lib.RuntimeDir(), "llama", "llama-server") }
	weights := func(role string) func() string {
		return func() string {
			in := s.Lib.Get(passageModels)
			if in == nil {
				return ""
			}
			for _, f := range in.Files {
				if f.Role == role {
					return s.Lib.Path(f.Path)
				}
			}
			return ""
		}
	}
	logTo := func(name string) func() io.WriteCloser {
		return func() io.WriteCloser { return s.Lib.LogFile(name) }
	}
	// Each request slot gets the context divided by the slots: 1,024 tokens,
	// enough for a passage with its headings.
	// One copy of the embedding model, or two on a Mac with memory to spare
	// if measuring shows two index faster (see rag.Pool).
	copies := 1
	if sysinfo.MemoryBytes() >= 16<<30 {
		copies = 2
	}
	s.Embedder = rag.NewPool(copies, func(i int) *rag.Helper {
		name := "embed"
		if i > 0 {
			name = fmt.Sprintf("embed-%d", i+1)
		}
		return &rag.Helper{Name: name, Binary: llama, Weights: weights("embed"), Log: logTo("llama-" + name + ".log"), Track: s.Lib.TrackChild, Args: rag.EmbedArgs}
	})
	s.Reranker = &rag.Helper{Name: "rerank", Binary: llama, Weights: weights("rerank"), Log: logTo("llama-rerank.log"), Track: s.Lib.TrackChild,
		Args: []string{"--reranking", "-c", "32768", "-b", "8192", "-ub", "8192", "-np", "32", "--poll", "0"}}
	s.PDF = &rag.PDFReader{Helper: filepath.Join(s.Lib.RuntimeDir(), "pdftext"), Cache: s.Lib.Path("passages", "text")}
	s.Passages = &rag.Manager{
		Dir: s.Lib.Path("passages"), Embed: s.Embedder, PDF: s.PDF, Wording: rag.GemmaWording, Bits: 768,
		Sources: s.passageSources,
		Enabled: func() bool {
			set := s.Lib.Settings()
			return set.Gift == "" && s.passageAction(set) == ""
		},
		Cache:        s.passageCache,
		Prebuilt:     s.prebuiltPassages,
		BuildLocally: func(src rag.Source) bool { return s.Lib.Settings().PassageIncluded(src.Item) },
		Space:        s.passageSpace,
		// The assistant needs the graphics processor to itself while it loads and answers.
		Busy: func() bool {
			return s.Jobs.Active() || s.Land.Active() || s.LLM.Status().Loading != "" || s.assistantAnswering()
		},
	}
}

// Only ZIM archives can be shared. The installer records the digests for
// downloads, but locally assembled books have to be hashed here.
func (s *Server) passageCache(ctx context.Context, src rag.Source, meta rag.Meta) *rag.Cache {
	dir := download.PassageCacheDir()
	if dir == "" || src.Archive == "" {
		return nil
	}
	var modelSHA string
	if models := s.Lib.Get(passageModels); models != nil {
		for _, f := range models.Files {
			if f.Role == "embed" && filepath.Base(f.Path) == meta.Model {
				modelSHA = f.SHA256
			}
		}
	}
	if in := s.Lib.Get(src.Item); in != nil {
		for _, f := range in.Files {
			if s.Lib.Path(f.Path) == src.Archive && f.Size == src.Size {
				sum := f.SHA256
				if sum == "" {
					sum, _ = download.HashFile(ctx, src.Archive, nil)
				}
				return rag.NewCache(dir, meta, sum, modelSHA, rag.GemmaWording, s.PDF.Available())
			}
		}
	}
	return nil
}

// passageSpace is the room there is for passage indexes: what is free on the
// library's drive, less what downloads under way will take and a reserve.
func (s *Server) passageSpace() int64 {
	disk, err := s.Lib.Disk()
	if err != nil {
		return 1 << 62 // unknown: don't hold indexing up over it
	}
	return s.passageBudget(disk.Free)
}

func (s *Server) passageBudget(free int64) int64 {
	v, _ := s.downloadSpace(free)["available"].(int64)
	return v - 256<<20
}

// passageSources lists the collections whose passages can be indexed, the
// most useful first: the subjects people need in a hurry, and within a
// subject what keyword search cannot see into at all.
func (s *Server) passageSources() []rag.Source {
	noText := s.booksWithoutFullText(nil)
	rank := map[string]int{"medical": 1, "survival": 2, "practical": 3, "qa": 4, "learning": 5, "books": 5}
	var out []rag.Source
	for _, a := range s.indexArchives() {
		if !strings.HasSuffix(a.Path, ".zim") || a.Category == "maps" {
			continue
		}
		size := fileSize(a.Path)
		if size <= 0 {
			continue
		}
		pr, ok := rank[a.Category]
		if !ok {
			pr = 6
		}
		pr *= 2
		if noText[a.Book+"|"+a.ItemID] {
			pr--
		}
		title := a.Item
		if a.Multi {
			title = a.Item + ": " + a.Book
		}
		out = append(out, rag.Source{Book: a.Book, Item: a.ItemID, Title: title, Archive: a.Path, Size: size, Priority: pr})
	}
	var files []rag.File
	var total int64
	for _, d := range docsearch.List(s.Lib) {
		if !strings.EqualFold(filepath.Ext(d.Link), ".pdf") {
			continue
		}
		files = append(files, rag.File{Link: d.Link, Path: s.filePath(d.Link), Title: d.Title})
		total += d.Size
	}
	if len(files) > 0 && s.PDF.Available() {
		out = append(out, rag.Source{Book: documentsBook, Item: documentsBook, Title: "Documents", Files: files, Size: total})
	}
	return out
}

// filePath is where a /files/ link's document is on disk.
func (s *Server) filePath(link string) string {
	rel, _ := url.PathUnescape(strings.TrimPrefix(link, "/files/"))
	return s.Lib.Path("content", filepath.FromSlash(rel))
}

// passagesOf cuts an article or document into passages.
func (s *Server) passagesOf(ctx context.Context, link string) (string, []rag.Passage, error) {
	if i := strings.IndexByte(link, '#'); i >= 0 {
		link = link[:i]
	}
	if strings.HasPrefix(link, "/files/") {
		text, err := s.PDF.File(ctx, link, s.filePath(link))
		if err != nil {
			return "", nil, err
		}
		name := filepath.Base(link)
		return strings.TrimSuffix(name, filepath.Ext(name)), rag.SplitPages(text, rag.DefaultSplit), nil
	}
	if strings.HasSuffix(strings.ToLower(link), ".pdf") {
		text, ok := s.PDF.Cached(link)
		if !ok {
			b, _, err := s.Kiwix.Fetch(ctx, link)
			if err != nil {
				return "", nil, err
			}
			if text, err = s.PDF.Bytes(ctx, link, b); err != nil {
				return "", nil, err
			}
		}
		return s.archiveDocTitle(link), rag.SplitPages(text, rag.DefaultSplit), nil
	}
	b, ctype, err := s.Kiwix.Fetch(ctx, link)
	if err != nil {
		return "", nil, err
	}
	if !strings.Contains(ctype, "html") {
		return "", nil, errors.New("not an article")
	}
	title, text := kiwix.HTMLToText(b)
	return s.Find.CleanTitle(bookOf(link), title), rag.Split(text, rag.DefaultSplit), nil
}

func fileSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// archiveDocTitle names a PDF held inside an archive. Document libraries
// list real titles for files otherwise called "Knots (3).pdf".
func (s *Server) archiveDocTitle(link string) string {
	book := bookOf(link)
	path, _ := url.PathUnescape(strings.TrimPrefix(link, kiwix.Root+"/content/"+book+"/"))
	s.docTitlesMu.Lock()
	defer s.docTitlesMu.Unlock()
	titles, ok := s.docTitles[book]
	if !ok {
		for _, a := range s.indexArchives() {
			if a.Book == book {
				if z, err := zim.Open(a.Path); err == nil {
					titles = findex.DocumentTitles(z)
					z.Close()
				}
			}
		}
		if s.docTitles == nil {
			s.docTitles = map[string]map[string]string{}
		}
		s.docTitles[book] = titles
	}
	if t := titles[path]; t != "" {
		return t
	}
	return zim.NameFromURL(path)
}

// bookOf is the book name in a reader link, "" if it has none.
func bookOf(link string) string {
	rest, ok := strings.CutPrefix(link, kiwix.Root+"/content/")
	if !ok {
		return ""
	}
	book, _, _ := strings.Cut(rest, "/")
	return book
}

// findPassages answers the assistant's search with passages. Names limits
// it to some books (nil for all). It returns nothing if this Ark has no
// passage models, so the caller can fall back to article results.
func (a *agentLibrary) findPassages(ctx context.Context, q string, names []string, limit int) ([]llm.Hit, error) {
	// Twice as many as wanted are found, since copies and translations of
	// the same passage are left out afterwards.
	found, err := a.s.findPassages(ctx, q, names, 2*limit)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	found = distinctHits(found, q, false, limit)
	hits := make([]llm.Hit, 0, len(found))
	for _, h := range found {
		title := h.Title
		if h.Section != "" {
			title += " — " + h.Section
		}
		hits = append(hits, llm.Hit{Title: title, Link: h.Href(), Source: h.Source, Passage: h.Text})
	}
	return hits, nil
}

func (s *Server) findPassages(ctx context.Context, q string, names []string, limit int) ([]rag.Hit, error) {
	if !s.Reranker.Available() {
		return nil, nil
	}
	var articles []rag.Article
	seen := map[string]bool{}
	add := func(link, title, source string) {
		if !seen[link] {
			seen[link] = true
			articles = append(articles, rag.Article{Link: link, Title: title, Source: source})
		}
	}
	// Keyword search works on words, not questions.
	words := rag.Keywords(q)
	res, _, _ := s.Kiwix.Search(ctx, words, names, 12)
	for _, r := range res {
		add(r.Link, s.Find.CleanTitle(r.BookName, r.Title), r.Book)
	}
	if items := s.booksWithoutFullText(names); len(items) > 0 && s.Find != nil {
		for _, r := range s.Find.Search(ctx, findex.ParseQuery(words), findex.Options{Limit: 4, Items: items}).Results {
			add(r.Link, r.Title, r.Source)
		}
	}
	var only map[string]bool
	if names != nil {
		only = map[string]bool{}
		for _, n := range names {
			only[n] = true
		}
	}
	r := &rag.Retriever{Rerank: s.Reranker, Passages: s.passagesOf,
		Near: func(ctx context.Context, question string, k int) []rag.Located {
			return s.Passages.Near(ctx, question, k, only)
		}}
	hits, err := r.Search(ctx, q, articles, limit)
	s.anchorSections(ctx, hits)
	return hits, err
}

// anchorSections finds where each hit's section starts in its page, so its
// link opens the page there. Pages are read once each, side by side.
func (s *Server) anchorSections(ctx context.Context, hits []rag.Hit) {
	byLink := map[string][]int{}
	for i, h := range hits {
		if h.Section != "" && h.Page == 0 && strings.HasPrefix(h.Link, kiwix.Root+"/") && !strings.HasSuffix(strings.ToLower(h.Link), ".pdf") {
			byLink[h.Link] = append(byLink[h.Link], i)
		}
	}
	var wg sync.WaitGroup
	for link, at := range byLink {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, ctype, err := s.Kiwix.Fetch(ctx, link)
			if err != nil || !strings.Contains(ctype, "html") {
				return
			}
			for _, i := range at {
				hits[i].Anchor = kiwix.HeadingID(b, hits[i].Section)
			}
		}()
	}
	wg.Wait()
}

// apiPassagesSearch finds passages for a question, as the assistant's search
// does: GET /api/passages/search?q=...&in=medical&limit=8.
func (s *Server) apiPassagesSearch(w http.ResponseWriter, r *http.Request) (any, error) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		return nil, errors.New("q is required")
	}
	if !s.Reranker.Available() {
		return nil, errors.New("the Passage finder is not installed")
	}
	names := s.booksInCategory(r.URL.Query().Get("in"))
	start := time.Now()
	found, err := s.findPassages(r.Context(), q, names, intParam(r, "limit", 8, 1, 30))
	if err != nil {
		return nil, err
	}
	type hit struct {
		Title   string  `json:"title"`
		Section string  `json:"section,omitempty"`
		Link    string  `json:"link"`
		Source  string  `json:"source"`
		Text    string  `json:"text"`
		Score   float64 `json:"score"`
	}
	out := make([]hit, len(found))
	for i, h := range found {
		out[i] = hit{h.Title, h.Section, h.Href(), h.Source, h.Text, h.Score}
	}
	return map[string]any{"results": out, "millis": time.Since(start).Milliseconds()}, nil
}

// --- ready-made indexes ---

// publishedPassages returns the signed list of ready-made indexes, fetched at
// most every few hours, or nil if there is none to be had just now.
func (s *Server) publishedPassages(ctx context.Context) *rag.Published {
	base, key := passagesURL(), passagesKey()
	if base == "" || key == "" {
		return nil
	}
	s.publishedMu.Lock()
	defer s.publishedMu.Unlock()
	if time.Since(s.publishedAt) < 6*time.Hour {
		return s.published
	}
	b, err := download.GetSmall(ctx, base+"/"+rag.PublishedName)
	if err != nil {
		s.publishedAt = time.Now().Add(-6*time.Hour + 10*time.Minute) // offline, perhaps: try again in a while
		return s.published
	}
	s.publishedAt = time.Now()
	sig, err := download.GetSmall(ctx, base+"/"+rag.PublishedName+".sig")
	if err != nil || update.VerifySignature(b, sig, key) != nil {
		return s.published // never trust an unsigned list
	}
	if p, err := rag.ParsePublished(b); err == nil {
		s.published = p
	}
	return s.published
}

// prebuiltPassages downloads the ready-made index for exactly this archive,
// if one is published and was made with the embedding model installed here.
func (s *Server) prebuiltPassages(ctx context.Context, src rag.Source, meta rag.Meta, started func()) (string, error) {
	if src.Archive == "" || !s.Lib.Settings().PassageIncluded(src.Item) {
		return "", nil
	}
	ctx, cancel, err := s.internetContext(ctx)
	if err != nil {
		return "", nil
	}
	defer cancel()
	list := s.publishedPassages(ctx)
	sc := list.Find(meta)
	if sc == nil {
		return "", nil
	}
	// A question's vector only means the same as the passages' if the very
	// same model file made both.
	same := false
	if in := s.Lib.Get(passageModels); in != nil {
		for _, f := range in.Files {
			same = same || (f.Role == "embed" && strings.EqualFold(f.SHA256, list.ModelSHA256))
		}
	}
	if !same {
		return "", nil
	}
	started()
	dest := filepath.Join(s.Lib.DownloadsDir(), "passages-"+filepath.Base(sc.File))
	if _, err := download.Fetch(ctx, download.Request{URLs: []string{passagesURL() + "/" + sc.File}, Dest: dest, Size: sc.Size, SHA256: sc.SHA256}); err != nil {
		return "", err
	}
	return dest, nil
}

// --- settings and status ---

// passageRow is one library item on the passage index card: a collection, or
// several archives that were added together.
type passageRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Category string `json:"category,omitempty"`
	Area     string `json:"area"` // the category's name, for people
	Books    int    `json:"books"`
	Size     int64  `json:"size"`     // of the collection
	Passages int    `json:"passages"` // indexed so far
	// Estimate is about how many passages there will be; 0 while unknown.
	Estimate int   `json:"estimate"`
	Bytes    int64 `json:"bytes"` // the index's size so far
	Ready    int   `json:"ready"` // archives whose index is finished
	Selected bool  `json:"selected"`
	Building bool  `json:"building,omitempty"`
	Fetching bool  `json:"fetching,omitempty"`
	// NoSpace is set when the drive is too full for this index, which needs
	// about Needs bytes free.
	NoSpace bool  `json:"noSpace,omitempty"`
	Needs   int64 `json:"needs,omitempty"`
}

func (s *Server) apiPassages(w http.ResponseWriter, r *http.Request) (any, error) {
	st := s.Passages.Status()
	set := s.Lib.Settings()
	rows := map[string]*passageRow{}
	var order []*passageRow
	for _, b := range st.Books {
		row := rows[b.Item]
		if row == nil {
			row = &passageRow{ID: b.Item, Title: b.Title, Area: "Your documents", Selected: set.PassageIncluded(b.Item)}
			if in := s.Lib.Get(b.Item); in != nil && in.Item != nil {
				row.Title, row.Category, row.Area = in.Item.Title, in.Item.Category, in.Item.Category
				for _, c := range s.catalog().Categories {
					if c.ID == in.Item.Category {
						row.Area = c.Title
					}
				}
			}
			rows[b.Item] = row
			order = append(order, row)
		}
		row.Books++
		row.Size += b.Size
		row.Passages += b.Passages
		row.Bytes += b.Bytes
		if b.Estimate == 0 && row.Books > 1 && row.Estimate > 0 {
			// part of the item is not sampled yet: the sum would mislead
			row.Estimate = 0
		} else if row.Books == 1 || row.Estimate > 0 {
			row.Estimate += b.Estimate
		}
		if b.Complete {
			row.Ready++
		}
		if !b.Complete {
			row.Needs += rag.Needs(b.Estimate, b.Passages) - rag.Needs(0, 0)
			row.NoSpace = row.NoSpace || b.NoSpace
		}
		row.Building = row.Building || b.Building
		row.Fetching = row.Fetching || b.Fetching
	}
	st.Books = nil
	free := s.passageSpace()
	for _, row := range order {
		if row.Ready < row.Books {
			row.Needs += rag.Needs(0, 0)
			row.NoSpace = row.NoSpace || row.Needs > free
		} else {
			row.Needs = 0
		}
	}
	action := s.passageAction(set)
	return map[string]any{"status": st, "items": order, "paused": action != "", "action": action, "models": s.Reranker.Available(),
		"free": max(free, 0), "floating": s.mode().State == "floating",
		"documents": s.PDF.Available(), "item": passageModels, "published": !s.offline() && passagesURL() != ""}, nil
}

func (s *Server) apiPassagesSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Paused *bool           `json:"paused"`
		Remind string          `json:"remind"`
		Select map[string]bool `json:"select"` // library item → index it here, or not
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Remind != "" {
		if req.Paused != nil || len(req.Select) != 0 {
			return nil, errors.New("change the reminder separately from indexing")
		}
		var remind int64
		switch req.Remind {
		case "day":
			remind = time.Now().Add(24 * time.Hour).Unix()
		case "week":
			remind = time.Now().Add(7 * 24 * time.Hour).Unix()
		case "never":
			remind = -1
		default:
			return nil, errors.New("unknown reminder interval")
		}
		err := s.Lib.UpdateSettings(func(c *library.Settings) { c.PassageReminder = remind })
		return map[string]bool{"ok": err == nil}, err
	}
	known := map[string]bool{}
	if len(req.Select) > 0 {
		for _, src := range s.passageSources() {
			known[src.Item] = true
		}
	}
	for id, on := range req.Select {
		if !known[id] {
			return nil, fmt.Errorf("%s is not a collection that can be indexed", id)
		}
		// Check there is room before any reading starts.
		if need := s.passageNeeds(id); on && need > s.passageSpace() {
			return nil, fmt.Errorf("There isn't room for this index: it needs about %s free and the drive has %s to spare. Remove something in Storage first.", sizeText(need), sizeText(max(s.passageSpace(), 0)))
		}
	}
	s.driveMedia()
	err := s.Lib.UpdateSettings(func(c *library.Settings) {
		if req.Paused != nil {
			if *req.Paused {
				pausePassages(c)
			} else {
				c.PassageIndex = ""
				if s.floating {
					c.PassageIndex = "on"
				}
				if c.PassageReminder > 0 {
					c.PassageReminder = 0
				}
			}
		}
		for id, on := range req.Select {
			c.PassageExclusions = slices.DeleteFunc(c.PassageExclusions, func(x string) bool { return x == id })
			if !on {
				c.PassageExclusions = append(c.PassageExclusions, id)
			}
		}
		slices.Sort(c.PassageExclusions)
	})
	if err != nil {
		return nil, err
	}
	s.Passages.Kick()
	return map[string]bool{"ok": true}, nil
}

// passageNeeds is about how many bytes must be free to finish the indexes of
// a library item.
func (s *Server) passageNeeds(item string) int64 {
	need := rag.Needs(0, 0)
	for _, b := range s.Passages.Status().Books {
		if b.Item == item && !b.Complete {
			need += rag.Needs(b.Estimate, b.Passages) - rag.Needs(0, 0)
		}
	}
	return need
}

// sizeText writes a size for people.
func sizeText(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%d MB", n/1e6)
	}
	return fmt.Sprintf("%d KB", max(n/1e3, 1))
}

// apiPassagesRemove deletes the passage index of a library item that is not
// chosen for indexing.
func (s *Server) apiPassagesRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if s.Lib.Settings().PassageIncluded(req.ID) {
		return nil, errors.New("clear this collection’s box to stop automatic indexing before removing its index")
	}
	for _, src := range s.passageSources() {
		if src.Item == req.ID {
			s.Passages.Remove(src.Book)
			s.Lib.ReclaimSpace()
		}
	}
	return map[string]bool{"ok": true}, nil
}

// FindsPassages tells the assistant that search returns passages it can
// answer from, not just titles to open.
func (a *agentLibrary) FindsPassages() bool { return a.s.Reranker.Available() }

// documentText returns the text of a PDF document for the assistant to
// read, starting at the page a "#page=N" link names. It reports false when
// the link is not a PDF or this Ark cannot read inside documents.
func (s *Server) documentText(ctx context.Context, link string) (title, text string, ok bool) {
	doc, frag, _ := strings.Cut(link, "#")
	if !strings.HasSuffix(strings.ToLower(doc), ".pdf") || (!strings.HasPrefix(doc, "/files/") && !strings.HasPrefix(doc, kiwix.Root+"/")) {
		return "", "", false
	}
	var err error
	if strings.HasPrefix(doc, "/files/") {
		name := filepath.Base(doc)
		title = strings.TrimSuffix(name, filepath.Ext(name))
		text, err = s.PDF.File(ctx, doc, s.filePath(doc))
	} else {
		title = s.archiveDocTitle(doc)
		var cached bool
		if text, cached = s.PDF.Cached(doc); !cached {
			var b []byte
			if b, _, err = s.Kiwix.Fetch(ctx, doc); err == nil {
				text, err = s.PDF.Bytes(ctx, doc, b)
			}
		}
	}
	if err != nil {
		return "", "", false
	}
	if page, found := strings.CutPrefix(frag, "page="); found {
		if i := strings.Index(text, "\f[page "+page+"]"); i >= 0 {
			text = text[i:]
		}
	}
	return title, strings.ReplaceAll(text, "\f", "\n"), true
}

// ReaderPassages looks only in published library material. Personal searches
// and opening a particular article belong to the regular tool loop.
func (a *agentLibrary) ReaderPassages(ctx context.Context, query string) ([]llm.Hit, error) {
	hits, err := a.s.findPassages(ctx, query, nil, 12)
	if err != nil {
		return nil, err
	}
	return readerHits(hits, query), nil
}

// distinctHits leaves out what only repeats or cannot be read: the same
// passage in a second book, the same page at a site's translated addresses,
// and passages in another language than the question's, which otherwise
// take the places of passages the reader could use. onePerSection also
// keeps a single passage from each section of an article.
func distinctHits(hits []rag.Hit, query string, onePerSection bool, limit int) []rag.Hit {
	type section struct {
		title, heading string
		page           int
	}
	sections := make(map[section]bool)
	seen := make(map[string]bool)
	if findex.LikelyEnglish(query, "") {
		var english []rag.Hit
		for _, h := range hits {
			path := h.Link
			if rest, ok := strings.CutPrefix(path, kiwix.Root+"/content/"); ok {
				_, path, _ = strings.Cut(rest, "/")
			}
			if findex.LikelyEnglish(h.Text, path) {
				english = append(english, h)
			}
		}
		// A short query can be ambiguous. Keep the original candidates
		// if the language filter would discard the whole set.
		if len(english) > 0 {
			hits = english
		}
	}
	keyOf := func(h rag.Hit) string {
		text := strings.Join(strings.Fields(strings.ToLower(h.Text)), " ")
		return text[:min(len(text), 160)]
	}
	// Of a passage's copies, always the same one: then two passages of a
	// page in two books cite one book, in this search and the next.
	first := map[string]int{}
	for i, h := range hits {
		if j, ok := first[keyOf(h)]; !ok || h.Link < hits[j].Link {
			first[keyOf(h)] = i
		}
	}
	var out []rag.Hit
	for _, h := range hits {
		key := keyOf(h)
		sec := section{strings.ToLower(h.Title), strings.ToLower(h.Section), h.Page}
		if key == "" || seen[key] || onePerSection && sections[sec] {
			continue
		}
		seen[key], sections[sec] = true, true
		out = append(out, hits[first[key]])
		if len(out) == limit {
			break
		}
	}
	return out
}

// Take six distinct results after reranking. The same section often turns
// up in several books, or in many translations on a single site.
func readerHits(hits []rag.Hit, query string) []llm.Hit {
	var out []llm.Hit
	for _, h := range distinctHits(hits, query, true, 6) {
		out = append(out, llm.Hit{Title: h.Title, Link: h.Href(), Source: h.Source, Passage: h.Text})
	}
	return out
}
