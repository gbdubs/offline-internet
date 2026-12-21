package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/clone"
	"github.com/gbdubs/offline-internet/internal/docsearch"
	"github.com/gbdubs/offline-internet/internal/doctext"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/install"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/regions"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
	"github.com/gbdubs/offline-internet/internal/userdata"
	"github.com/gbdubs/offline-internet/internal/workshop"
)

func (s *Server) apiStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	disk, _ := s.Lib.Disk()
	disk.Media = s.driveMedia()
	running, books, kerr, bad := s.Kiwix.Status()
	problems := 0
	if rep := s.healthReport(); rep != nil {
		problems = len(rep.Problems)
	}
	installed := s.Lib.List()
	hasContent := slices.ContainsFunc(installed, func(in *library.Installed) bool {
		return in.Item != nil && !in.Item.Required
	})
	return map[string]any{
		"downloads":      s.contentSpace(disk.Free),
		"notices":        s.notices(disk),
		"passagePrompt":  s.passagePrompt(disk, time.Now()),
		"driveMissing":   s.isDriveMissing(),
		"libraryImage":   s.Lib.UsesImage(),
		"problems":       problems,
		"updates":        len(s.findUpdates(false)),
		"version":        Version,
		"name":           s.Lib.Name(),
		"root":           s.Lib.Root,
		"platform":       library.Platform(),
		"ramGB":          sysinfo.MemoryBytes() >> 30,
		"disk":           disk,
		"installedBytes": s.Lib.InstalledSize(),
		"installedCount": len(installed),
		"hasContent":     hasContent,
		"gift":           s.Lib.Settings().Gift,
		"music":          musicTracks(s.Lib),
		"offline":        s.offline(),
		"kiwix":          map[string]any{"running": running, "books": books, "error": kerr, "bad": bad},
		"llm":            s.LLM.Status(),
		"speech":         s.Speech.Status(),
		"busy":           s.Jobs.Active() || s.Land.Active(),
		"tools":          map[string]bool{"dahlia": dahliaApp() != ""},
		"app":            library.AppBundle() != "",
		"mode":           s.mode(),
	}, nil
}

type itemView struct {
	CachedDetail bool `json:"cachedDetail,omitempty"`
	*catalog.Item
	itemSpace
	Installed        bool   `json:"installed"`
	MajorStreets     bool   `json:"majorStreets,omitempty"`
	Regional         bool   `json:"regional,omitempty"`
	InstalledVersion string `json:"installedVersion,omitempty"`
	InstalledSize    int64  `json:"installedSize,omitempty"`
	UpdateAvailable  bool   `json:"updateAvailable,omitempty"`
}

// spaceForNew is what's left for new downloads once unfinished ones are counted:
// space they already hold is theirs, and they still need their full size.
func spaceForNew(free, held, promised int64) int64 { return max(free+held-promised, 0) }

// downloadSpace describes unfinished downloads so the interface doesn't count
// them twice, once as selected and again as space already taken.
func (s *Server) downloadSpace(free int64) map[string]any {
	cat := s.catalog()
	pending := []string{}
	var promised int64
	for _, j := range s.Jobs.List() {
		if j.Kind != "install" || j.State == jobs.Done {
			continue
		}
		if it := cat.Item(j.Key); it != nil {
			pending = append(pending, j.Key)
			pending = append(pending, j.Also...)
			promised += it.Size
		}
	}
	held := s.Lib.PartialBytes()
	return map[string]any{"pending": pending, "held": held, "promised": promised, "available": max(int64(0), spaceForNew(free, held, promised)-s.routingReserve.Load())}
}

func (s *Server) apiCatalog(w http.ResponseWriter, r *http.Request) (any, error) {
	cat, snap := s.catalog(), s.snapshot()
	block := s.driveMedia().AllocationBlockSize
	deep := !s.Lib.Settings().NoDeepIndex
	var installed []string
	items := make([]itemView, 0, len(cat.Items))
	for _, it := range cat.Items {
		v := itemView{Item: it, CachedDetail: s.Inst.CachedDetail(it) != nil, itemSpace: catalogSpace(it, snap, deep, block)}
		if in := s.Lib.Get(it.ID); in != nil {
			installed = append(installed, it.ID)
			v.Installed, v.InstalledVersion, v.InstalledSize = true, in.Version, in.Size
			v.Regional = len(in.Regions) > 0
			v.MajorStreets = in.MajorStreets
			if v.Regional || v.MajorStreets {
				item := *it
				item.Covers = nil
				v.Item = &item
			}
			v.UpdateAvailable = catalog.IsNewer(it.Updated, in.Version)
		}
		items = append(items, v)
	}
	presets := slices.Clone(cat.Presets)
	ram := int(sysinfo.MemoryBytes() >> 30)
	for i, p := range presets {
		presets[i] = cat.PresetForRAM(p, ram, installed)
	}
	return map[string]any{
		"categories":     cat.Categories,
		"items":          items,
		"presets":        presets,
		"snapshotDate":   snap.Generated,
		"bundledRuntime": library.HasBundledRuntime(),
		"offline":        s.offline(),
	}, nil
}

func (s *Server) apiCatalogRefresh(w http.ResponseWriter, r *http.Request) (any, error) {
	if _, err := s.refreshSnapshot(r.Context()); err != nil {
		return nil, fmt.Errorf("couldn't reach the Kiwix library: %w", err)
	}
	return s.apiCatalog(w, r)
}

func (s *Server) apiKiwixLibrary(w http.ResponseWriter, r *http.Request) (any, error) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	lang := r.URL.Query().Get("lang")
	if lang == "" {
		lang = "eng"
	}
	installed := map[string]bool{}
	for _, in := range s.Lib.List() {
		installed[in.ID] = true
	}
	var out []map[string]any
	snap := s.snapshot()
	deep := !s.Lib.Settings().NoDeepIndex
	for _, e := range snap.SortedEntries() {
		if lang != "all" && !strings.Contains(e.Lang, lang) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Title+" "+e.Summary+" "+e.Name+" "+e.Tags), q) {
			continue
		}
		id := "kiwix:" + e.Key()
		out = append(out, map[string]any{"id": id, "name": e.Name, "flavour": e.Flavour, "title": e.Title,
			"summary": e.Summary, "size": e.Size, "indexBytes": catalogIndexBytes(catalog.AdHocKiwixItem(e), snap, deep),
			"date": e.Date, "lang": e.Lang, "installed": installed[id]})
		if len(out) >= 200 {
			break
		}
	}
	return map[string]any{"entries": out}, nil
}

func (s *Server) apiInstall(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs          []string       `json:"ids"`
		MajorStreets string         `json:"majorStreets"`
		Regional     []string       `json:"regional"`
		Zones        []regions.Zone `json:"zones"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	s.installMu.Lock()
	defer s.installMu.Unlock()
	cat, snap := s.catalog(), s.snapshot()
	if id := req.MajorStreets; id != "" {
		if !slices.Contains(req.IDs, id) || !install.StreetMap(cat.Item(id)) {
			return nil, fmt.Errorf("invalid major streets map %q", id)
		}
		// Coverage drafts from before the two detail levels had separate IDs.
		if cat.Item("major-"+id) == nil {
			return nil, errors.New("invalid major streets map")
		}
		req.IDs[slices.Index(req.IDs, id)] = "major-" + id
		if n := slices.Index(req.Regional, id); n >= 0 {
			req.Regional[n] = "major-" + id
		}
	}
	if len(req.Regional) > 0 {
		if _, err := regions.New(req.Zones); err != nil {
			return nil, err
		}
		for _, id := range req.Regional {
			if !slices.Contains(req.IDs, id) || !install.Regional(cat.Item(id)) {
				return nil, fmt.Errorf("invalid regional collection %q", id)
			}
			if s.Lib.Get(id) != nil {
				return nil, errors.New("remove the existing collection before changing its coverage")
			}
		}
	}
	var items []*catalog.Item
	if !library.HasBundledRuntime() {
		for _, it := range cat.RequiredItems() {
			if s.Lib.Get(it.ID) == nil {
				items = append(items, it)
			}
		}
	}
	for _, id := range req.IDs {
		it := cat.Item(id)
		if it == nil && strings.HasPrefix(id, "kiwix:") {
			key := strings.TrimPrefix(id, "kiwix:")
			name, flavour, _ := strings.Cut(key, "|")
			if e := snap.Lookup(name, flavour); e != nil {
				it = catalog.AdHocKiwixItem(e)
			}
		}
		if it == nil {
			return nil, fmt.Errorf("unknown item %q", id)
		}
		items = append(items, it)
	}
	cached := make(map[string]bool)
	spaceItems := slices.Clone(items)
	for n, it := range items {
		if slices.Contains(req.Regional, it.ID) && !slices.Contains(req.IDs, "major-"+it.ID) && s.Inst.CachedDetail(it) != nil {
			cached[it.ID] = true
			// Only the output goes on the target. Leave at least 512 MB
			// for it in addition to the full index reserve and drive margin.
			local := *it
			local.Size = min(it.Size, 512e6)
			spaceItems[n] = &local
		}
	}
	if s.offline() {
		for _, it := range items {
			if !cached[it.ID] && !install.Bundled(it) {
				return nil, errOffline
			}
		}
	}
	disk, err := s.Lib.Disk()
	if err != nil {
		return nil, err
	}
	if disk.ReadOnly {
		return nil, errors.New("this drive is read-only")
	}
	space := s.contentSpace(disk.Free)
	pending := space["pending"].([]string)
	if err := checkContentSpace(spaceItems, snap, !s.Lib.Settings().NoDeepIndex, pending, space["availableForContent"].(int64), s.driveMedia().AllocationBlockSize); err != nil {
		return nil, err
	}
	zonesFor := func(id string) []regions.Zone {
		if slices.Contains(req.Regional, id) {
			return req.Zones
		}
		return nil
	}
	pairs := map[string]*catalog.Item{}
	for _, it := range items {
		if it.MajorOf != "" && slices.Contains(req.IDs, it.MajorOf) &&
			!slices.Contains(pending, it.ID) && !slices.Contains(pending, it.MajorOf) {
			pairs[it.MajorOf] = it
		}
	}
	count := 0
	for _, it := range items {
		if it.MajorOf != "" && pairs[it.MajorOf] != nil {
			continue
		}
		if cat.Item(it.ID) == nil {
			cat.AddItem(it)
		}
		zones := zonesFor(it.ID)
		title := it.Title
		if len(zones) > 0 {
			title += " (regional)"
		}
		count++
		if major := pairs[it.ID]; major != nil {
			s.Jobs.Submit("install", it.ID, title+" + "+major.Title, func(ctx context.Context, j *jobs.Job) error {
				return s.Inst.InstallMapPair(ctx, j, it, major, zones, zonesFor(major.ID))
			}, major.ID)
			continue
		}
		if cached[it.ID] {
			s.Jobs.SubmitLocal("install", it.ID, title, func(ctx context.Context, j *jobs.Job) error {
				return s.Inst.InstallCachedDetail(ctx, j, it, zones)
			})
			continue
		}
		s.SubmitInstall(it, title, func(ctx context.Context, j *jobs.Job) error {
			return s.Inst.InstallSelection(ctx, it, j, zones)
		})
	}
	return map[string]any{"jobs": count}, nil
}

func (s *Server) apiRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	in := s.Lib.Get(req.ID)
	if in == nil {
		return nil, fmt.Errorf("%s is not installed", req.ID)
	}
	if in.Item != nil && in.Item.Required {
		return nil, errors.New("this component is required by Ark")
	}
	if in.Item != nil && in.Item.Kind == catalog.KindModel {
		s.LLM.Stop()
		s.Embedder.Stop()
		s.Reranker.Stop()
	}
	if in.Item != nil && in.Item.Kind == catalog.KindZIM {
		s.Kiwix.Stop() // release open file handles before deleting
	}
	if err := s.Lib.Remove(req.ID); err != nil {
		return nil, err
	}
	go s.Kiwix.Sync()
	s.Find.Kick()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiJobs(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{"jobs": append(s.Jobs.List(), s.Land.List()...)}, nil
}

func (s *Server) apiJobCancel(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.PathValue("id") == "passages" { // Stop on the passage index pauses it; Care & Updates resumes it
		err := s.Lib.UpdateSettings(pausePassages)
		s.Passages.Kick()
		return map[string]bool{"ok": err == nil}, err
	}
	if !s.Jobs.Cancel(r.PathValue("id")) {
		s.Land.Cancel(r.PathValue("id"))
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiJobRetry(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.offline() {
		for _, m := range []*jobs.Manager{s.Jobs, s.Land} {
			if j, ok := m.Get(r.PathValue("id")); ok && s.requiresInternet(j) {
				return nil, errOffline
			}
		}
	}
	if !s.Jobs.Retry(r.PathValue("id")) {
		s.Land.Retry(r.PathValue("id"))
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiJobsClear(w http.ResponseWriter, r *http.Request) (any, error) {
	s.Jobs.ClearFinished()
	s.Land.ClearFinished()
	return map[string]bool{"ok": true}, nil
}

// musicTracks counts installed recordings, so the Music screen is offered
// only once there is something to play.
func musicTracks(lib *library.Library) int {
	n := 0
	for _, in := range lib.List() {
		if in.Item != nil && in.Item.Kind == catalog.KindFile && in.Item.Category == "music" {
			n += len(in.Files)
		}
	}
	return n
}

func (s *Server) apiLibrary(w http.ResponseWriter, r *http.Request) (any, error) {
	// An ark:// link can launch the app before Kiwix has opened its books.
	// Resolve that link against a ready library. Ordinary listings stay fast.
	if r.URL.Query().Get("wait") == "1" {
		if running, _, _, _ := s.Kiwix.Status(); !running {
			if err := s.Kiwix.Sync(); err != nil {
				return nil, err
			}
		}
	}
	books := s.Kiwix.Books()
	if books == nil {
		books = []kiwix.Book{}
	}
	docs := docsearch.List(s.Lib)
	if docs == nil {
		docs = []docsearch.Doc{}
	}
	licenses := map[string]string{}
	for _, in := range s.Lib.List() {
		if in.Item != nil && in.Item.License != "" {
			licenses[in.ID] = in.Item.License
		}
	}
	var streets []string
	for _, b := range s.streetBooks(books) {
		streets = append(streets, b.Name)
	}
	return map[string]any{"books": books, "streetMaps": streets, "docs": docs, "parts": s.partsPath() != "", "licenses": licenses, "categories": s.catalog().Categories}, nil
}

func (s *Server) apiSearch(w http.ResponseWriter, r *http.Request) (any, error) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		return map[string]any{"results": []any{}}, nil
	}
	cat := r.URL.Query().Get("cat")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	names := s.booksInCategory(cat)
	item := r.URL.Query().Get("item")
	if item != "" {
		names = nil
		for _, b := range s.Kiwix.Books() {
			if b.ItemID == item {
				names = append(names, b.Name)
			}
		}
	}
	var results []kiwix.Result
	total := 0
	var err error
	if (cat == "" && item == "") || len(names) > 0 {
		results, total, err = s.Kiwix.Search(ctx, q, names, 60)
	}
	if results == nil {
		results = []kiwix.Result{}
	}
	docs := docsearch.Search(ctx, s.Lib, q, 20)
	if item != "" {
		filtered := docs[:0]
		for _, d := range docs {
			if d.ItemID == item {
				filtered = append(filtered, d)
			}
		}
		docs = filtered
	}
	if cat != "" {
		filtered := docs[:0]
		for _, d := range docs {
			if d.Category == cat {
				filtered = append(filtered, d)
			}
		}
		docs = filtered
	}
	if docs == nil {
		docs = []docsearch.Doc{}
	}
	if (item == "" || item == "documents") && (cat == "" || cat == "documents") {
		for _, hit := range person(r).search(ctx, findex.ParseQuery(q), false) {
			docs = append(docs, docsearch.Doc{ItemID: "documents", Title: hit.Title, Item: hit.Source, Link: hit.Link, Size: int64(hit.Size)})
		}
	}
	resp := map[string]any{"results": results, "total": total, "docs": docs}
	if err != nil {
		resp["error"] = err.Error()
	}
	return resp, nil
}

// booksWithoutFullText lists, as search index keys, the books Kiwix can't
// search by content, among names (or all books when names is nil).
func (s *Server) booksWithoutFullText(names []string) map[string]bool {
	return withoutFullText(s.Kiwix.Books(), names)
}

func withoutFullText(books []kiwix.Book, names []string) map[string]bool {
	out := map[string]bool{}
	for _, b := range books {
		if (names == nil || slices.Contains(names, b.Name)) && !strings.Contains(b.Tags, "_ftindex:yes") {
			out[b.Name+"|"+b.ItemID] = true
		}
	}
	return out
}

func (s *Server) booksInCategory(cat string) []string {
	if cat == "" {
		return nil
	}
	var names []string
	for _, b := range s.Kiwix.Books() {
		if b.Category == cat {
			names = append(names, b.Name)
		}
	}
	return names
}

// Mode says whether this Ark is Landed (on the computer's own disk) or
// Floating (running from an external drive).
type Mode struct {
	State         string `json:"state"` // "landed" or "floating"
	Volume        string `json:"volume"`
	LandedRoot    string `json:"landedRoot,omitempty"`
	LandedExists  bool   `json:"landedExists,omitempty"`
	LandedName    string `json:"landedName,omitempty"`
	LandedItems   int    `json:"landedItems,omitempty"`
	CanOpenLanded bool   `json:"canOpenLanded,omitempty"`
}

func classifyFloating(root, mount string, internal, known bool) bool {
	if known {
		return !internal
	}
	return strings.HasPrefix(root, "/Volumes/")
}

// Cache diskutil metadata for the library volume, but always measure free space afresh.
func (s *Server) driveMedia() sysinfo.Media {
	s.modeOnce.Do(func() {
		mount, internal, known, media := sysinfo.VolumeDetails(s.Lib.Root)
		// Keep the USB drive's identity, but estimate file overhead on the
		// filesystem where the library actually writes its files.
		if s.Lib.UsesImage() {
			_, _, _, inner := sysinfo.VolumeDetails(filepath.Dir(s.Lib.Dir))
			media.AllocationBlockSize = inner.AllocationBlockSize
		}
		s.media = media
		s.floating = classifyFloating(s.Lib.Root, mount, internal, known)
		s.volume = filepath.Base(mount)
	})
	return s.media
}

func (s *Server) mode() Mode {
	s.driveMedia()
	m := Mode{State: "landed", Volume: s.volume}
	if !s.floating {
		return m
	}
	m.State = "floating"
	home, err := os.UserHomeDir()
	if err != nil {
		return m
	}
	m.LandedRoot = clone.TargetRoot(home)
	if _, err := os.Stat(filepath.Join(m.LandedRoot, library.DataDirName, "state.json")); err == nil || library.HasBundle(m.LandedRoot) {
		if l, err := library.OpenExisting(m.LandedRoot); err == nil {
			defer l.Close()
			m.LandedExists, m.LandedName, m.LandedItems = true, l.Name(), len(l.List())
		}
	}
	if fi, err := os.Stat(filepath.Join(m.LandedRoot, clone.AppName)); err == nil && fi.IsDir() {
		m.CanOpenLanded = library.AppBundle() != ""
	}
	return m
}

// apiLandOpen hands over from this floating Ark to the landed copy.
func (s *Server) apiLandOpen(w http.ResponseWriter, r *http.Request) (any, error) {
	m := s.mode()
	if !m.CanOpenLanded {
		return nil, errors.New("there is no landed Ark to open on this computer yet")
	}
	app := filepath.Join(m.LandedRoot, clone.AppName)
	// Started detached and delayed so this copy has released its port and windows.
	script := `sleep 1; exec /usr/bin/open -n "$1"`
	if _, ok := library.InstanceAt(m.LandedRoot); ok {
		script = `sleep 1; exec /usr/bin/open "$1"` // bring the open copy forward
	}
	cmd := exec.Command("/bin/sh", "-c", script, "ark-open", app)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go cmd.Wait()
	s.quitSoon()
	return map[string]bool{"ok": true}, nil
}

// landedLibrary returns the computer's Ark. While landing jobs run they share
// one instance; otherwise it is re-read, since the landed app may have changed it.
func (s *Server) landedLibrary() (*library.Library, error) {
	m := s.mode()
	if m.State != "floating" || m.LandedRoot == "" {
		return nil, errors.New("this Ark is already landed")
	}
	s.landedMu.Lock()
	defer s.landedMu.Unlock()
	if s.landedLib != nil && s.Land.Active() {
		return s.landedLib, nil
	}
	l, err := library.Open(m.LandedRoot)
	if err != nil {
		return nil, err
	}
	s.landedLib = l
	return l, nil
}

const landedOpenMsg = "Your landed Ark is open. Close it first, then try again."

func (s *Server) apiLandPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	landed, err := s.landedLibrary()
	if err != nil {
		return nil, err
	}
	plan, err := clone.MakeLandPlan(s.Lib, landed, clone.LandOptions{RAMGB: int(sysinfo.MemoryBytes() >> 30), AIUnsupported: s.LLM.Unsupported() != ""})
	if err != nil {
		return nil, err
	}
	return map[string]any{"plan": plan, "landedOpen": landed.RunningElsewhere()}, nil
}

func (s *Server) apiLand(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs []string `json:"ids"`
		App bool     `json:"app"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	landed, err := s.landedLibrary()
	if err != nil {
		return nil, err
	}
	if landed.RunningElsewhere() {
		return nil, errors.New(landedOpenMsg)
	}
	if req.App {
		s.Land.Submit("land", "land:app", "Ark app", func(ctx context.Context, j *jobs.Job) error {
			if err := clone.LandApp(ctx, landed, j); err != nil {
				return err
			}
			s.flushProfiles() // history, bookmarks and conversations come along
			if err := userdata.CopyIfMissing(s.Lib.Path("user"), landed.Path("user")); err != nil {
				return err
			}
			return workshop.CopyData(s.Lib.Path("workshop"), landed.Path("workshop"))
		})
	}
	for _, id := range req.IDs {
		id := id
		rec := s.Lib.Get(id)
		if rec == nil || rec.Item == nil {
			return nil, fmt.Errorf("%s is not on this drive", id)
		}
		s.Land.Submit("land", "land:"+id, rec.Item.Title, func(ctx context.Context, j *jobs.Job) error {
			return clone.LandOne(ctx, s.Lib, landed, id, j)
		})
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiLandRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if s.Land.Active() {
		return nil, errors.New("wait for landing to finish or pause it first")
	}
	landed, err := s.landedLibrary()
	if err != nil {
		return nil, err
	}
	if landed.RunningElsewhere() {
		return nil, errors.New(landedOpenMsg)
	}
	if err := clone.RemoveLanded(s.Lib, landed, req.ID, req.Kind); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

var minSystemRE = regexp.MustCompile(`<key>LSMinimumSystemVersion</key>\s*<string>([^<]+)</string>`)

// dahliaApp returns the bundled disk explorer if it can run on this Mac.
func dahliaApp() string {
	app := library.BundledTool("Dahlia")
	if app == "" || runtime.GOARCH != "arm64" {
		return ""
	}
	plist, err := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		return ""
	}
	if m := minSystemRE.FindSubmatch(plist); m != nil && !llm.VersionAtLeast(sysinfo.MacOSVersion(), string(m[1])) {
		return ""
	}
	return app
}

func (s *Server) apiOpenDahlia(w http.ResponseWriter, r *http.Request) (any, error) {
	app := dahliaApp()
	if app == "" {
		return nil, errors.New("the disk explorer isn't available on this computer")
	}
	if err := exec.Command("/usr/bin/open", app).Run(); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiLLM(w http.ResponseWriter, r *http.Request) (any, error) {
	return struct {
		llm.Status
		Languages []string `json:"languages"`
	}{s.LLM.Status(), llm.TranslationLanguages}, nil
}

func (s *Server) apiLLMStop(w http.ResponseWriter, r *http.Request) (any, error) {
	s.LLM.Stop()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Model *string `json:"model"`
		Name  *string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Model != nil {
		if err := s.Lib.UpdateSettings(func(st *library.Settings) { st.Model = *req.Model }); err != nil {
			return nil, err
		}
	}
	if req.Name != nil {
		if err := s.Lib.SetName(*req.Name); err != nil {
			return nil, err
		}
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiVolumes(w http.ResponseWriter, r *http.Request) (any, error) {
	vols := sysinfo.Volumes()
	out := make([]map[string]any, 0, len(vols))
	for _, v := range vols {
		current := strings.HasPrefix(s.Lib.Root+"/", v.Path+"/") && v.Path != "/"
		if strings.HasPrefix(v.Name, "This Mac") {
			current = strings.HasPrefix(s.Lib.Root, clone.TargetRoot(v.Path))
		}
		entry := map[string]any{"largeFiles": library.CanBundle(v), "current": current, "target": clone.TargetRoot(v.Path)}
		if r.URL.Query().Get("setup") == "1" && filepath.Dir(v.Path) == "/Volumes" && !current {
			if mount, internal, _, media := sysinfo.VolumeDetails(v.Path); mount == v.Path && !internal {
				v.Media = media
				entry["removable"] = true
				entry["hasArk"] = setupDriveApp(v.Path) != ""
			}
		}
		entry["disk"] = v
		out = append(out, entry)
	}
	return map[string]any{"volumes": out}, nil
}

type cloneReq struct {
	Gift   bool     `json:"gift"`
	Dest   string   `json:"dest"`
	Items  []string `json:"items"`
	Name   string   `json:"name"`
	Verify bool     `json:"verify"`
}

func (s *Server) apiClonePlan(w http.ResponseWriter, r *http.Request) (any, error) {
	var req cloneReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return clone.MakePlan(s.Lib, req.Dest, req.Items)
}

func (s *Server) apiClone(w http.ResponseWriter, r *http.Request) (any, error) {
	var req cloneReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	plan, err := clone.MakePlan(s.Lib, req.Dest, req.Items)
	if err != nil {
		return nil, err
	}
	if len(plan.Blockers) > 0 {
		return nil, errors.New(plan.Blockers[0])
	}
	j := s.Jobs.Submit("clone", "clone:"+plan.Target, "Copy to "+plan.Target, func(ctx context.Context, j *jobs.Job) error {
		return clone.RunCopy(ctx, s.Lib, req.Dest, req.Items, req.Name, req.Verify, req.Gift, j)
	})
	return map[string]any{"job": j.ID}, nil
}

// --- AI chat ---

func (s *Server) apiChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		llm.ModelChoice
		Messages []llm.UIMessage `json:"messages"`
	}
	if err := decode(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	emit := modelStream(w)
	done := s.track("assistant", "The assistant is answering", "#/ask")
	err := s.LLM.Chat(r.Context(), s.chatLibrary(person(r), req.Messages), req.ModelChoice, req.Messages, emit)
	done()
	if err != nil && r.Context().Err() == nil {
		emit(modelError(err))
	}
}

func modelError(err error) llm.Event {
	ev := llm.Event{Type: "error", Text: err.Error()}
	errors.As(err, &ev.Memory)
	return ev
}

func modelStream(w http.ResponseWriter) func(llm.Event) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	return func(e llm.Event) {
		b, _ := json.Marshal(e)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}
}

// maxAttachment is the largest file that can be attached to a question.
const maxAttachment = 64 << 20

// apiChatAttachment reads the text of a file attached to a question. The file
// is the request body; it isn't kept.
func (s *Server) apiChatAttachment(w http.ResponseWriter, r *http.Request) (any, error) {
	name := filepath.Base(r.URL.Query().Get("name"))
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAttachment))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, fmt.Errorf("%s is too large to attach. Files can be up to %d MB", name, maxAttachment>>20)
		}
		return nil, err
	}
	text, cut, err := doctext.Extract(r.Context(), name, data)
	if err != nil {
		return nil, fmt.Errorf("%s: %s", name, err.Error())
	}
	return map[string]any{"name": name, "text": text, "truncated": cut}, nil
}

// agentLibrary adapts the library for the AI agent.
type agentLibrary struct {
	miles   bool
	s       *Server
	profile *personal
}

func (s *Server) chatLibrary(p *personal, history []llm.UIMessage) *agentLibrary {
	a := &agentLibrary{s: s, profile: p}
	if n := len(history); n > 0 && history[n-1].Imperial != nil {
		a.miles = history[n-1].Imperial.Distance
	}
	return a
}

func (a *agentLibrary) Search(ctx context.Context, q, collection string, limit int) ([]llm.Hit, error) {
	names := a.s.booksInCategory(collection)
	if collection != "" && len(names) == 0 {
		names = nil // unknown topic: search everything
	}
	var hits []llm.Hit
	if a.profile != nil && (collection == "" || strings.EqualFold(collection, "documents") || strings.EqualFold(collection, "Ark Documents")) {
		for _, hit := range a.profile.search(ctx, findex.ParseQuery(q), true) {
			hits = append(hits, llm.Hit{Title: hit.Title, Link: hit.Link, Source: hit.Source, Snippet: hit.Snippet, Passage: hit.Snippet})
			if len(hits) >= min(limit, 4) {
				break
			}
		}
		if strings.EqualFold(collection, "documents") || strings.EqualFold(collection, "Ark Documents") {
			return hits, nil
		}
	}
	for _, p := range catalog.FindHandbook([]string{q}) {
		hits = append(hits, llm.Hit{Title: p.Title, Link: p.Href(), Snippet: p.Summary, Source: "Ark handbook"})
	}
	// With the passage models, answer with the paragraphs themselves.
	if found, err := a.findPassages(ctx, q, names, min(limit, 6)); err == nil && len(found) > 0 {
		return append(hits, found...), nil
	}
	res, _, err := a.s.Kiwix.Search(ctx, q, names, limit)
	for _, r := range res {
		hits = append(hits, llm.Hit{Title: r.Title, Link: r.Link, Snippet: r.Snippet, Source: r.Book})
	}
	// Kiwix searches only collections with a full-text index. Those without
	// one, such as the articles Ark builds itself, are found by Ark's index.
	if items := a.s.booksWithoutFullText(names); len(items) > 0 && a.s.Find != nil {
		for _, r := range a.s.Find.Search(ctx, findex.ParseQuery(q), findex.Options{Limit: 4, Items: items}).Results {
			hits = append(hits, llm.Hit{Title: r.Title, Link: r.Link, Snippet: r.Snippet, Source: r.Book})
		}
	}
	for _, d := range docsearch.Search(ctx, a.s.Lib, q, 3) {
		what := "PDF document in "
		if docsearch.IsAudio(d.Link) {
			what = "Music recording in "
		}
		hits = append(hits, llm.Hit{Title: d.Title, Link: d.Link, Snippet: what + d.Item, Source: d.Item})
	}
	if err != nil && len(hits) == 0 {
		return nil, err
	}
	return hits, nil
}

func (a *agentLibrary) Read(ctx context.Context, link string) (string, string, error) {
	if key, ok := strings.CutPrefix(link, documentLink); ok {
		id, err := url.QueryUnescape(key)
		if a.profile == nil || err != nil {
			return "", "", errors.New("personal document unavailable")
		}
		return a.readPersonal(ctx, id)
	}
	if link == "#/maps" {
		hit, err := a.mapDatasets()
		return hit.Title, hit.Snippet, err
	}
	if query, ok := strings.CutPrefix(link, "#/maps?"); ok {
		v, err := url.ParseQuery(query)
		if err != nil {
			return "", "", err
		}
		return v.Get("label"), "Latitude " + v.Get("lat") + ", longitude " + v.Get("lon"), nil
	}
	if strings.HasPrefix(link, "#/help") {
		pages, err := catalog.LoadHandbook()
		if err != nil {
			return "", "", err
		}
		for _, p := range pages {
			if p.Href() == link {
				return p.Title, strings.Join(p.Text, "\n\n"), nil
			}
		}
		return "", "", errors.New("that handbook page doesn't exist")
	}
	if title, text, ok := a.s.documentText(ctx, link); ok {
		return title, text, nil
	}
	if strings.HasPrefix(link, "/files/") {
		return "", "This is a PDF document. Its text can't be read by the assistant yet; tell the user they can open it from the sources list: " + link, nil
	}
	b, ctype, err := a.s.Kiwix.Fetch(ctx, link)
	if err != nil {
		return "", "", err
	}
	if !strings.Contains(ctype, "html") {
		return "", fmt.Sprintf("This is a %s file, not an article. The user can open it from the sources list.", ctype), nil
	}
	title, text := kiwix.HTMLToText(b)
	return title, text, nil
}

// AboutArk finds handbook pages for a question about Ark.
func (a *agentLibrary) AboutArk(messages []string) *llm.ArkHelp {
	// Keep the search tools available for questions about personal files.
	if a.profile != nil && len(messages) > 0 {
		last := strings.ToLower(messages[len(messages)-1])
		for _, ref := range []string{"my documents", "my notes", "my files", "my saved", "in ark documents", "my chats", "my plans"} {
			if strings.Contains(last, ref) {
				return nil
			}
		}
	}
	pages := catalog.FindHandbook(messages)
	if len(pages) == 0 {
		return nil
	}
	help := &llm.ArkHelp{Facts: fmt.Sprintf("version %s, %d items installed.", Version, len(a.s.Lib.List()))}
	if ok, why := a.s.Workshop.Available(); !ok {
		help.Facts += " The Workshop isn't available here: " + why
	}
	for _, p := range pages {
		help.Pages = append(help.Pages, llm.HelpPage{Title: p.Title, Link: p.Href(), Text: strings.Join(p.Text, "\n")})
	}
	return help
}

func (a *agentLibrary) Collections() map[string][]string {
	out := map[string][]string{}
	if a.profile != nil {
		out["documents"] = []string{"Ark Documents (personal files, notes, plans and prior conversations)"}
	}
	for _, b := range a.s.Kiwix.Books() {
		c := b.Category
		if c == "" {
			c = "other"
		}
		out[c] = append(out[c], b.Title)
	}
	for _, d := range docsearch.List(a.s.Lib) {
		key := d.Category
		found := false
		for _, t := range out[key] {
			if t == d.Item {
				found = true
			}
		}
		if !found {
			out[key] = append(out[key], d.Item)
		}
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}
