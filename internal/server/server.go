// Package server is Ark's HTTP API and web UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/gps"
	"github.com/gbdubs/offline-internet/internal/install"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/rag"
	"github.com/gbdubs/offline-internet/internal/speech"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
	"github.com/gbdubs/offline-internet/internal/update"
	"github.com/gbdubs/offline-internet/internal/userdata"
	"github.com/gbdubs/offline-internet/internal/workshop"
	"github.com/gbdubs/offline-internet/web"
)

var Version = "0.1.0"

type Server struct {
	installMu      sync.Mutex
	coverageMu     sync.Mutex
	routingReserve atomic.Int64
	routeMu        sync.Mutex

	Lib    *library.Library
	Kiwix  *kiwix.Server
	LLM    *llm.Engine
	Speech *speech.Engine
	Jobs   *jobs.Manager
	Inst   *install.Installer
	house  household
	// Exclude profile writes and periodic flushes while preparing a gift.
	giftMu    sync.RWMutex
	handedOff bool
	Saved     *userdata.Store
	GPS       gps.Manager   // a USB GPS receiver, while the map is open
	Land      *jobs.Manager // landing runs one item at a time: USB drives are slow
	Find      *findex.Manager
	// Passage finding for the assistant; see rag.go.
	Passages *rag.Manager
	Embedder *rag.Pool
	Reranker *rag.Helper
	PDF      *rag.PDFReader

	publishedMu  sync.Mutex
	published    *rag.Published // ready-made passage indexes that can be downloaded
	publishedAt  time.Time
	stopPassages context.CancelFunc
	docTitlesMu  sync.Mutex
	docTitles    map[string]map[string]string // titles of the PDFs inside each archive
	Workshop     *workshop.Manager

	mu           sync.Mutex
	cat          *catalog.Catalog
	snap         *catalog.Snapshot
	liveSnap     bool
	internet     context.Context
	stopInternet context.CancelFunc

	quit     chan struct{}
	quitOnce sync.Once

	landedMu  sync.Mutex
	landedLib *library.Library

	// RootNotice explains why Ark isn't using the drive it was opened from.
	RootNotice string

	health         *library.HealthReport
	unclean        bool
	driveMissing   bool
	release        *update.Manifest
	releaseErr     string
	updatesChecked time.Time
	restartNeeded  bool
	rates          rateTracker
	activityState  activityState
	lands          landsCache
	terrain        terrainCache

	modeOnce sync.Once
	media    sysinfo.Media
	floating bool
	volume   string

	port    int
	handler http.Handler
}

func New(lib *library.Library) (*Server, error) {
	s := &Server{Lib: lib, Kiwix: kiwix.New(lib), LLM: llm.NewEngine(lib), Speech: speech.NewEngine(lib), Jobs: jobs.NewManager(2), quit: make(chan struct{}),
		Saved: userdata.Open(lib.Path("user"))}
	snap, err := catalog.LoadSnapshot(nil)
	if err != nil {
		return nil, err
	}
	if b, err := os.ReadFile(s.snapCachePath()); err == nil {
		if cached, err := catalog.LoadSnapshot(b); err == nil && cached.Generated > snap.Generated {
			snap = cached
		}
	}
	s.snap = snap
	if err := s.reloadCatalog(); err != nil {
		return nil, err
	}
	s.Land = jobs.NewManager(1)
	if err := s.initProfiles(); err != nil {
		return nil, err
	}
	s.Land.Prefix = "l"
	s.Find = s.newFinder()
	s.newPassages()
	s.Workshop = s.newWorkshop()
	s.Inst = &install.Installer{Lib: lib, Snapshot: s.freshSnapshot, Internet: s.internetContext}
	s.Jobs.OnFinish = func(j *jobs.Job) {
		if j.Kind == "install" && j.State == jobs.Done {
			go s.afterContentChange()
		}
	}
	s.Land.OnFinish = func(j *jobs.Job) {
		if j.State != jobs.Done {
			return
		}
		switch j.Kind {
		case "update", "repair":
			go s.afterContentChange()
		case "app-update":
			s.mu.Lock()
			s.restartNeeded = true
			s.mu.Unlock()
		}
	}
	return s, nil
}

func (s *Server) snapCachePath() string { return s.Lib.Path("cache", "kiwix-library.json") }

func (s *Server) reloadCatalog() error {
	s.mu.Lock()
	snap := s.snap
	s.mu.Unlock()
	cat, err := catalog.Load(s.Lib.Path("catalog.json"), snap)
	if err != nil {
		return err
	}
	// Keep major streets independent of the detailed map, even on drives
	// whose catalog predates the coverage picker.
	for _, id := range []string{"maps-usa", "maps-north-america", "maps-world"} {
		if it := cat.Item(id); install.StreetMap(it) {
			major := *it
			major.ID, major.Group, major.MajorOf = "major-"+id, "major-streets", id
			major.Title = "Major streets · " + it.Title
			major.Description = "Highways, connecting roads and towns. Ark trims the full download."
			major.Tags, major.Covers = nil, nil
			cat.AddItem(&major)
		}
	}
	// Items installed from the full Kiwix library aren't in the curated catalog.
	for _, in := range s.Lib.List() {
		if in.Item != nil && cat.Item(in.ID) == nil {
			it := *in.Item
			cat.AddItem(&it)
		}
	}
	s.mu.Lock()
	s.cat = cat
	s.mu.Unlock()
	return nil
}

func (s *Server) catalog() *catalog.Catalog {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cat
}

func (s *Server) snapshot() *catalog.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snap
}

// freshSnapshot refreshes the Kiwix listing once per session before installing,
// so downloads pick the newest version of each archive.
func (s *Server) freshSnapshot(ctx context.Context) *catalog.Snapshot {
	s.mu.Lock()
	live := s.liveSnap
	s.mu.Unlock()
	if !live {
		if _, err := s.refreshSnapshot(ctx); err != nil {
			log.Printf("kiwix library refresh failed, using bundled listing: %v", err)
		}
	}
	return s.snapshot()
}

func (s *Server) refreshSnapshot(ctx context.Context) (*catalog.Snapshot, error) {
	ctx, cancel, err := s.internetContext(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	snap, err := catalog.FetchKiwixLibrary(ctx)
	if err != nil {
		return nil, err
	}
	snap.Entries = snap.SortedEntries()
	if b, err := snap.Marshal(); err == nil {
		library.WriteFileAtomic(s.snapCachePath(), b)
	}
	s.mu.Lock()
	s.snap, s.liveSnap = snap, true
	s.mu.Unlock()
	return snap, s.reloadCatalog()
}

// Handler builds the HTTP routes.
func (s *Server) Handler() http.Handler {
	if s.handler != nil {
		return s.handler
	}
	mux := http.NewServeMux()
	static, _ := fs.Sub(web.Files, ".")
	fileServer := http.FileServer(http.FS(static))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	}))
	proxy := s.Kiwix.Proxy()
	mux.Handle(kiwix.Root+"/", proxy)
	mux.Handle("GET /kiwix/streets/", s.streetViewer(proxy))
	mux.Handle("/files/", http.StripPrefix("/files/", http.HandlerFunc(s.serveFile)))

	api := func(pattern string, h func(w http.ResponseWriter, r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			v, err := h(w, r)
			if err != nil {
				code := http.StatusBadRequest
				var he httpError
				if errors.As(err, &he) {
					code = he.code
				}
				writeJSON(w, code, map[string]string{"error": err.Error()})
				return
			}
			if v != nil {
				writeJSON(w, 200, v)
			}
		})
	}
	api("GET /api/status", s.apiStatus)
	api("GET /api/offline", s.apiOffline)
	api("POST /api/offline", s.apiOffline)
	api("GET /api/catalog", s.apiCatalog)
	api("POST /api/catalog/refresh", s.apiCatalogRefresh)
	api("GET /api/kiwix-library", s.apiKiwixLibrary)
	api("POST /api/install", s.apiInstall)
	api("POST /api/remove", s.apiRemove)
	api("GET /api/jobs", s.apiJobs)
	api("GET /api/activity", s.apiActivity)
	api("POST /api/jobs/{id}/cancel", s.apiJobCancel)
	api("POST /api/jobs/{id}/retry", s.apiJobRetry)
	api("POST /api/jobs/clear", s.apiJobsClear)
	api("GET /api/library", s.apiLibrary)
	api("GET /api/parts", s.apiParts)
	api("GET /api/search", s.apiSearch)
	api("GET /api/find", s.apiFind)
	api("GET /api/find/text", s.apiFindText)
	api("GET /api/passages", s.apiPassages)
	api("POST /api/passages/settings", s.apiPassagesSettings)
	api("GET /api/passages/search", s.apiPassagesSearch)
	api("POST /api/passages/remove", s.apiPassagesRemove)
	api("GET /api/find/map", s.apiFindMap)
	api("GET /api/map/route", s.apiMapRoute)
	api("POST /api/map/coverage", s.apiCoverage)
	api("GET /api/map/snap", s.apiMapSnap)
	api("GET /api/places/view", s.apiPlacesView)
	api("GET /api/map/articles", s.apiMapArticles)
	api("GET /api/map/about", s.apiMapAbout)
	api("GET /api/lands/view", s.apiLandsView)
	api("GET /api/lands/at", s.apiLandsAt)
	api("GET /api/terrain", s.apiTerrain)
	api("GET /api/terrain/contours", s.apiTerrainContours)
	api("GET /api/terrain/at", s.apiTerrainAt)
	api("POST /api/terrain/profile", s.apiTerrainProfile)
	mux.HandleFunc("GET /api/terrain/tiles/{z}/{x}/{y}", s.serveTerrainTile)
	api("POST /api/links/resolve", s.apiLinksResolve)
	api("GET /api/gps", s.apiGPS)
	api("POST /api/gps/stop", s.apiGPSStop)
	api("GET /api/maps", s.apiMaps)
	api("GET /api/maps/map", s.apiMap)
	api("POST /api/maps/map", s.apiMapSave)
	api("POST /api/maps/copy", s.apiMapCopy)
	api("POST /api/maps/remove", s.apiMapsRemove)
	api("POST /api/maps/move", s.apiMapsMove)
	api("POST /api/maps/folder", s.apiMapFolderSave)
	api("POST /api/maps/folder/remove", s.apiMapFolderRemove)
	api("POST /api/maps/folder/copy", s.apiMapFolderCopy)
	api("POST /api/maps/views", s.apiMapViews)
	api("POST /api/maps/export", s.apiMapExport)
	api("POST /api/maps/import", s.apiMapImport)
	api("GET /api/related", s.apiRelated)
	api("GET /api/related/mentions", s.apiRelatedMentions)
	api("GET /api/browse", s.apiBrowse)
	api("GET /api/workshop", s.apiWorkshop)
	api("POST /api/workshop/projects", s.apiWorkshopCreate)
	api("POST /api/workshop/folders", s.apiWorkshopFolder)
	api("GET /api/workshop/projects/{id}", s.apiWorkshopProject)
	api("GET /api/workshop/projects/{id}/diff", s.apiWorkshopDiff)
	api("POST /api/workshop/projects/{id}/{action}", s.apiWorkshopAction)
	api("GET /api/find/peek", s.apiFindPeek)
	api("GET /api/find/status", s.apiFindStatus)
	api("GET /api/usage", s.apiUsage)
	api("POST /api/find/rebuild", s.apiFindRebuild)
	api("POST /api/find/settings", s.apiFindSettings)
	api("GET /api/llm", s.apiLLM)
	api("POST /api/llm/stop", s.apiLLMStop)
	api("POST /api/settings", s.apiSettings)
	api("GET /api/speech", s.apiSpeech)
	api("POST /api/speech/settings", s.apiSpeechSettings)
	api("POST /api/speech/transcribe", s.apiSpeechTranscribe)
	api("GET /api/volumes", s.apiVolumes)
	api("POST /api/setup/drive", s.apiSetupDrive)
	api("POST /api/setup/gift", s.apiPrepareGift)
	api("POST /api/setup/finish", s.apiFinishGift)
	api("POST /api/clone/plan", s.apiClonePlan)
	api("POST /api/clone", s.apiClone)
	api("POST /api/land/open", s.apiLandOpen)
	api("GET /api/land/plan", s.apiLandPlan)
	api("POST /api/land", s.apiLand)
	api("POST /api/land/remove", s.apiLandRemove)
	api("POST /api/tools/dahlia", s.apiOpenDahlia)
	api("GET /api/updates", s.apiUpdates)
	api("POST /api/updates/check", s.apiUpdatesCheck)
	api("POST /api/updates/apply", s.apiUpdatesApply)
	api("POST /api/updates/settings", s.apiUpdatesSettings)
	api("GET /api/health", s.apiHealth)
	api("POST /api/health/check", s.apiHealthCheck)
	api("POST /api/health/repair", s.apiHealthRepair)
	api("POST /api/eject", s.apiEject)
	api("POST /api/restart", s.apiRestart)
	api("GET /api/guides", s.apiGuides)
	api("GET /api/weather-radio", s.apiWeatherRadio)
	api("GET /api/radio", s.apiRadio)
	api("GET /api/help", s.apiHelp)
	api("GET /api/learn", s.apiLearn)
	api("GET /api/planner", s.apiPlannerOptions)
	api("POST /api/planner", s.apiPlanner)
	api("GET /api/downloads", s.apiDownloads)
	api("POST /api/downloads/pause", s.apiDownloadsPause)
	api("POST /api/downloads/resume", s.apiDownloadsResume)
	api("GET /api/saved/documents", s.apiDocuments)
	api("POST /api/saved/documents", s.apiDocument)
	api("POST /api/saved/documents/pdf", s.apiDocumentPDF)
	api("POST /api/saved/documents/add", s.apiAddDocuments)
	api("GET /api/saved/documents/search", s.apiDocumentSearch)
	api("GET /api/saved/documents/text", s.apiDocumentText)
	api("GET /api/saved/documents/table", s.apiTableFile)
	api("POST /api/saved/documents/table", s.apiTableFile)
	api("GET /api/saved/documents/edit", s.apiRecord)
	api("GET /api/saved/documents/plan", s.apiPlanFile)
	api("POST /api/saved/documents/plan", s.apiPlanFile)
	api("POST /api/saved/documents/edit", s.apiSaveRecord)
	api("POST /api/saved/assets", s.apiAttachmentUpload)
	mux.HandleFunc("GET /api/saved/assets/{name}", s.documentAsset)
	api("GET /api/saved/sheets", s.apiSheets)
	api("POST /api/saved/sheets", s.apiSheetSave)
	api("POST /api/saved/sheets/remove", s.apiSheetRemove)
	api("POST /api/saved/sheets/rename", s.apiSheetRename)
	api("POST /api/saved/sheets/move", s.apiSheetMove)
	api("POST /api/saved/sheets/copy", s.apiSheetCopy)
	api("POST /api/saved/sheets/folders", s.apiSheetFolderSave)
	api("POST /api/saved/sheets/folders/remove", s.apiSheetFolderRemove)
	api("GET /api/saved/profiles", s.apiProfiles)
	api("POST /api/saved/profiles", s.apiProfile)
	api("POST /api/saved/flush", func(w http.ResponseWriter, r *http.Request) (any, error) { return true, person(r).saved.Flush() })
	api("GET /api/saved/history", s.apiHistory)
	api("POST /api/saved/history", s.apiVisit)
	api("POST /api/saved/history/visited", s.apiVisitedLinks)
	api("POST /api/saved/history/remove", s.apiVisitRemove)
	api("POST /api/saved/history/clear", s.apiHistoryClear)
	api("POST /api/saved/history/settings", s.apiHistorySettings)
	api("GET /api/saved/place", s.apiGetPlace)
	api("POST /api/saved/place", s.apiSetPlace)
	api("GET /api/saved/bookmarks", s.apiBookmarks)
	api("POST /api/saved/bookmarks", s.apiBookmarkSave)
	api("POST /api/saved/bookmarks/remove", s.apiBookmarkRemove)
	api("POST /api/saved/bookmarks/move", s.apiBookmarkMove)
	api("POST /api/saved/folders", s.apiFolderSave)
	api("POST /api/saved/folders/remove", s.apiFolderRemove)
	api("GET /api/conversations", s.apiConversations)
	api("GET /api/conversations/{id}", s.apiConversation)
	api("POST /api/conversations/{id}/delete", s.apiConversationDelete)
	api("POST /api/conversations/{id}/send", s.apiChatSend)
	api("POST /api/conversations/{id}/retry", s.apiChatRetry)
	api("POST /api/conversations/{id}/unqueue", s.apiChatUnqueue)
	api("POST /api/conversations/{id}/stop", s.apiChatStop)
	api("POST /api/conversations/{id}/read", s.apiChatRead)
	api("POST /api/conversations/{id}/rename", s.apiChatRename)
	api("POST /api/conversations/{id}/move", s.apiChatMove)
	api("POST /api/conversations/folders", s.apiChatFolderSave)
	api("POST /api/conversations/folders/remove", s.apiChatFolderRemove)
	mux.HandleFunc("GET /api/conversations/events", s.apiChatEvents)
	mux.HandleFunc("POST /api/chat", s.apiChat)
	mux.HandleFunc("POST /api/translate", s.apiTranslate)
	api("POST /api/chat/attachment", s.apiChatAttachment)
	mux.HandleFunc("POST /api/speech/say", s.apiSpeechSay)
	s.handler = s.guard(mux)
	return s.handler
}

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

func forbidden(msg string) error { return httpError{http.StatusForbidden, msg} }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<20)).Decode(v)
}

func isLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Apply this before the browser parses a page, including direct
		// archive URLs. The web collection handler sets a stricter sandbox.
		w.Header().Set("X-DNS-Prefetch-Control", "off")
		w.Header().Set("Content-Security-Policy", web.LocalAssets)
		if !isLoopback(r) {
			http.Error(w, "local connections only", http.StatusForbidden)
			return
		}
		// Block DNS rebinding even when the connection is local.
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "localhost" && host != "127.0.0.1" && host != "::1" && host != "[::1]" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		write := r.Method != "GET" && r.Method != "HEAD"
		if write {
			// Custom header defeats cross-site form posts from other web pages.
			if r.Header.Get("X-Ark") != "1" {
				http.Error(w, "missing X-Ark header", http.StatusForbidden)
				return
			}
		}
		path := r.URL.Path
		personal := strings.HasPrefix(path, "/api/saved/") || strings.HasPrefix(path, "/api/maps") || strings.HasPrefix(path, "/api/conversations") ||
			path == "/api/activity" || path == "/api/map/route" || path == "/api/find/text" || path == "/api/search" || path == "/api/chat"
		// Profile reads can migrate files. Don't hold a lock for the lifetime
		// of the read-only chat event stream.
		guarded := write || personal && path != "/api/conversations/events"
		if r.Method == "POST" && path == "/api/setup/gift" {
			if !s.giftMu.TryLock() {
				writeJSON(w, 409, map[string]string{"error": "Ark is busy. Wait for other work to finish and try again."})
				return
			}
			defer s.giftMu.Unlock()
		} else if guarded {
			s.giftMu.RLock()
			defer s.giftMu.RUnlock()
		}
		if guarded && s.handedOff {
			writeJSON(w, 409, map[string]string{"error": "Ark is closing."})
			return
		}
		if personal {
			id := r.Header.Get("X-Ark-Profile")
			if id == "" {
				id = r.URL.Query().Get("profile")
			}
			if id == "" {
				id = "default"
			}
			s.house.mu.Lock()
			p := s.openPerson(id)
			s.house.mu.Unlock()
			w.Header().Set("Cache-Control", "no-store")
			if p == nil {
				writeJSON(w, 400, map[string]string{"error": "Unknown Ark profile"})
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), profileKey{}, p))
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request) {
	rel := filepath.Clean("/" + r.URL.Path)[1:]
	if itemPath, web := strings.CutPrefix(rel, "web/"); web {
		id, _, _ := strings.Cut(itemPath, "/")
		in := s.Lib.Get(id)
		if in == nil || in.Item == nil || in.Item.Kind != catalog.KindWeb {
			http.NotFound(w, r)
			return
		}
		// The collection can run scripts but cannot access the reader's origin,
		// register service workers, or fetch other websites' assets.
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; manifest-src 'self'; worker-src 'none'; form-action 'none'; base-uri 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if s.serveCollectionHTML(w, r, rel, id) {
			return
		}
	} else if !strings.HasPrefix(rel, "docs/") {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, s.Lib.Path("content", rel))
}

func (s *Server) serveCollectionHTML(w http.ResponseWriter, r *http.Request, rel, id string) bool {
	// Let ServeFile handle its usual /index.html redirect.
	if strings.HasSuffix(r.URL.Path, "/index.html") {
		return false
	}
	if strings.HasSuffix(r.URL.Path, "/") {
		rel = filepath.Join(rel, "index.html")
	}
	ext := strings.ToLower(filepath.Ext(rel))
	if ext != ".html" && ext != ".htm" {
		return false
	}
	b, err := os.ReadFile(s.Lib.Path("content", rel))
	if err != nil {
		return false
	}
	html := string(b)
	if id == "papergames" {
		// The pinned collection references scripts omitted at install time.
		// Its Lichess controls also require internet.
		html = strings.NewReplacer(
			`<script src="sw-register.js"></script>`, "",
			`<script src="update-banner.js"></script>`, "",
			`<script src="confirm-actions.js"></script>`, "",
			"</head>", `<style>#mode-online,#login-button,#online-controls{display:none!important}</style></head>`,
		).Replace(html)
	}
	// Adapt the response while preserving the installed files and their sandbox.
	html += "\n" + `<script src="/collection-visits.js" defer></script>`
	http.ServeContent(w, r, rel, time.Time{}, strings.NewReader(html))
	return true
}

// Listen serves on 127.0.0.1 (port 0 = any free port) and returns the URL.
func (s *Server) Listen(port int) (string, error) {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		l, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
	}
	s.port = l.Addr().(*net.TCPAddr).Port
	unclean := s.Lib.WasUncleanlyClosed()
	s.Lib.ReapChildren()
	if err := s.Lib.MarkRunning(s.port); err != nil {
		log.Printf("couldn't record running state: %v", err)
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 30 * time.Second}
	go srv.Serve(l)
	go s.startup(unclean)
	ctx, stop := context.WithCancel(context.Background())
	s.stopPassages = stop
	s.Passages.Start(ctx)
	go s.monitor()
	go s.sampleRates()
	go s.autoUpdateLoop()
	go s.flushSaved()
	return fmt.Sprintf("http://127.0.0.1:%d/", s.port), nil
}

// Done is closed when the app should exit (it handed over to a landed copy).
func (s *Server) Done() <-chan struct{} { return s.quit }

func (s *Server) Shutdown() {
	s.mu.Lock()
	if s.stopInternet != nil {
		s.stopInternet()
	}
	s.mu.Unlock()
	s.Lib.ClearRunning()
	s.flushProfiles()
	s.Workshop.StopAll()
	s.Find.Close()
	s.Kiwix.Stop()
	s.LLM.Stop()
	if s.stopPassages != nil {
		s.stopPassages()
	}
	s.Embedder.Stop()
	s.Reranker.Stop()
	s.GPS.Stop()
}
