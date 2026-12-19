package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/clone"
	"github.com/gbdubs/offline-internet/internal/install"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
	"github.com/gbdubs/offline-internet/internal/update"
)

const updateInterval = 6 * time.Hour

// startup runs once the server is listening. Nothing here may stop Ark opening.
func (s *Server) startup(unclean bool) {
	clone.RemoveOldApp(s.Lib.Root)
	if unclean || s.Lib.NeedsReconcile() {
		done := s.track("startup", "Checking what's on the drive", "#/care")
		if n, err := s.Lib.Reconcile(s.catalog(), s.snapshot()); err != nil {
			log.Printf("reconcile: %v", err)
		} else if n > 0 {
			log.Printf("recovered %d items found on disk", n)
		}
		done()
	}
	s.setUnclean(unclean)
	done := s.track("startup", "Checking your files", "#/care")
	s.quickCheck()
	done()
	s.Kiwix.Sync()
	s.Find.Start()
}

func (s *Server) setUnclean(v bool) {
	s.mu.Lock()
	s.unclean = v
	s.mu.Unlock()
}

// quickCheck refreshes the health report, keeping damage found by a full check
// until the file is actually replaced.
func (s *Server) quickCheck() {
	r := s.Lib.QuickCheck()
	if prev := s.Lib.LoadHealth(); prev != nil && prev.Full {
		seen := map[string]bool{}
		for _, p := range r.Problems {
			seen[p.Path] = true
		}
		for _, p := range prev.Problems {
			in := s.Lib.Get(p.ItemID)
			if p.Kind == library.ProblemChecksum && in != nil && in.VerifiedAt.Before(prev.CheckedAt) && !seen[p.Path] && in.InstalledAt.Before(prev.CheckedAt) {
				r.Problems = append(r.Problems, p)
			}
		}
		r.Full = len(r.Problems) > 0 && prev.Full
	}
	s.storeHealth(r)
}

func (s *Server) storeHealth(r library.HealthReport) {
	s.mu.Lock()
	s.health = &r
	s.mu.Unlock()
	_ = s.Lib.SaveHealth(r)
}

func (s *Server) healthReport() *library.HealthReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.health
}

// monitor notices the drive disappearing and coming back.
func (s *Server) monitor() {
	present := true
	for range time.Tick(3 * time.Second) {
		_, err := s.Lib.Disk()
		now := err == nil
		if now == present {
			continue
		}
		present = now
		s.mu.Lock()
		s.driveMissing = !now
		s.mu.Unlock()
		if !now {
			s.Kiwix.Stop()
			s.LLM.Stop()
			// A reconnected USB needs a new mount and new native file handles.
			if s.Lib.UsesImage() {
				return
			}
			continue
		}
		s.Kiwix.ClearBad()
		s.quickCheck()
		s.Kiwix.Sync()
		for _, m := range []*jobs.Manager{s.Jobs, s.Land} {
			for _, j := range m.List() {
				if j.State == jobs.Failed && (!s.offline() || !s.requiresInternet(j)) {
					m.Retry(j.ID)
				}
			}
		}
	}
}

func (s *Server) autoUpdateLoop() {
	time.Sleep(45 * time.Second)
	for {
		st := s.Lib.Settings()
		if st.AutoCheck && !st.Offline {
			s.checkForUpdates(context.Background(), false)
			if st.AutoUpdate && !s.offline() && !s.Jobs.Active() && !s.Land.Active() {
				var ids []string
				var need int64
				disk, _ := s.Lib.Disk()
				for _, u := range s.findUpdates(false) {
					if need+u.Size+clone.LandReserve < disk.Free {
						need += u.Size
						ids = append(ids, u.ID)
					}
				}
				s.applyUpdates(ids, false)
			}
		}
		time.Sleep(updateInterval)
	}
}

// --- other Arks: offline sources for updates and repairs ---

type peer struct {
	Name string
	Lib  *library.Library
}

// otherArks finds Arks on this computer and on attached drives.
func (s *Server) otherArks() []peer {
	self, _ := filepath.EvalSymlinks(s.Lib.Root)
	var roots []string
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, clone.TargetRoot(home))
	}
	if entries, err := os.ReadDir("/Volumes"); err == nil {
		for _, e := range entries {
			roots = append(roots, filepath.Join("/Volumes", e.Name()), filepath.Join("/Volumes", e.Name(), "Ark"))
		}
	}
	var out []peer
	seen := map[string]bool{self: true}
	for _, root := range roots {
		real, err := filepath.EvalSymlinks(root)
		if err != nil || seen[real] {
			continue
		}
		seen[real] = true
		if _, err := os.Stat(filepath.Join(real, library.DataDirName, "state.json")); err != nil && !library.HasBundle(real) {
			continue
		}
		if l, err := library.OpenExisting(real); err == nil {
			if l.NeedsRebuild() {
				l.Close()
				continue
			}
			name := filepath.Base(real)
			if strings.HasPrefix(real, "/Volumes/") {
				name = strings.Split(real, "/")[2]
			} else {
				name = "this computer"
			}
			out = append(out, peer{name, l})
		}
	}
	return out
}

func closePeers(peers []peer) {
	for _, p := range peers {
		p.Lib.Close()
	}
}

// A queued job may run long after discovery or be retried. Reopen the source
// for the duration of the copy so an idle drive stays ejectable.
func copyFromPeer(root string, copyItem func(*library.Library) error) error {
	src, err := library.OpenExisting(root)
	if err != nil {
		return err
	}
	defer src.Close()
	return copyItem(src)
}

// --- updates ---

type UpdateItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Category string `json:"category"`
	From     string `json:"from"`
	To       string `json:"to"`
	Size     int64  `json:"size"`
	Source   string `json:"source"` // "internet" or the name of another Ark's drive

	peer string
}

func (s *Server) findUpdates(withPeers bool) []UpdateItem {
	cat := s.catalog()
	found := map[string]*UpdateItem{}
	offline := s.offline()
	for _, in := range s.Lib.List() {
		if offline || in.Item == nil || in.Item.Required {
			continue
		}
		if it := cat.Item(in.ID); it != nil && catalog.IsNewer(it.Updated, in.Version) {
			found[in.ID] = &UpdateItem{ID: in.ID, Title: it.Title, Category: it.Category, From: in.Version, To: it.Updated, Size: it.Size, Source: "internet"}
		}
	}
	if withPeers {
		peers := s.otherArks()
		defer closePeers(peers)
		for _, p := range peers {
			for _, rec := range p.Lib.List() {
				in := s.Lib.Get(rec.ID)
				if in == nil || in.MajorStreets || rec.MajorStreets || len(in.Regions) > 0 || len(rec.Regions) > 0 || rec.Item == nil || rec.Item.Required || !catalog.IsNewer(rec.Version, in.Version) {
					continue
				}
				// A nearby drive beats a download unless the internet copy is newer.
				cur := found[rec.ID]
				if cur == nil || cur.peer != "" && catalog.DatedNewer(rec.Version, cur.To) || cur.peer == "" && !catalog.DatedNewer(cur.To, rec.Version) {
					found[rec.ID] = &UpdateItem{ID: rec.ID, Title: rec.Item.Title, Category: rec.Item.Category, From: in.Version, To: rec.Version, Size: rec.Size, Source: p.Name, peer: p.Lib.Root}
				}
			}
		}
	}
	out := make([]UpdateItem, 0, len(found))
	for _, u := range found {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

// checkForUpdates refreshes every source of update information.
func (s *Server) checkForUpdates(ctx context.Context, withPeers bool) (items []UpdateItem, err error) {
	ctx, cancel, err := s.internetContext(ctx)
	if err != nil {
		return s.findUpdates(withPeers), err
	}
	defer cancel()
	if _, e := s.refreshSnapshot(ctx); e != nil {
		err = e
	}
	m, e := update.Check(ctx)
	s.mu.Lock()
	s.release, s.releaseErr = m, ""
	if e != nil {
		s.releaseErr = e.Error()
	}
	s.updatesChecked = time.Now()
	s.mu.Unlock()
	if m != nil && llm.VersionAtLeast(m.Version, Version) {
		if e := update.InstallCatalog(ctx, s.Lib, m); e == nil {
			_ = s.reloadCatalog()
		}
	}
	return s.findUpdates(withPeers), err
}

func (s *Server) applyUpdates(ids []string, withPeers bool) int {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	n := 0
	cat := s.catalog()
	for _, u := range s.findUpdates(withPeers) {
		if !want[u.ID] {
			continue
		}
		u := u
		n++
		if u.peer != "" {
			s.Land.Submit("update", "update:"+u.ID, u.Title, func(ctx context.Context, j *jobs.Job) error {
				return copyFromPeer(u.peer, func(src *library.Library) error {
					return clone.LandOne(ctx, src, s.Lib, u.ID, j)
				})
			})
			continue
		}
		it := cat.Item(u.ID)
		s.Jobs.Submit("install", u.ID, it.Title, func(ctx context.Context, j *jobs.Job) error {
			return s.Inst.Install(ctx, it, j)
		})
	}
	return n
}

// CheckUpdates and ApplyUpdates serve the command-line updater.
func (s *Server) CheckUpdates(ctx context.Context) ([]UpdateItem, error) {
	return s.checkForUpdates(ctx, true)
}

func (s *Server) ApplyUpdates(ids []string) { s.applyUpdates(ids, true) }

func (s *Server) updatesView(items []UpdateItem) map[string]any {
	s.mu.Lock()
	m, relErr, checked, restart := s.release, s.releaseErr, s.updatesChecked, s.restartNeeded
	s.mu.Unlock()
	st := s.Lib.Settings()
	disk, _ := s.Lib.Disk()
	app := map[string]any{"current": Version, "configured": update.PublicKey != "", "restartNeeded": restart, "error": relErr, "canInstall": update.OwnsApp(s.Lib)}
	if m != nil {
		app["latest"] = m.Version
		app["notes"] = m.Notes
		app["size"] = m.App.Size
		app["available"] = !llm.VersionAtLeast(Version, m.Version)
	}
	return map[string]any{"items": items, "app": app, "checkedAt": checked, "offline": st.Offline, "free": disk.Free,
		"autoCheck": st.AutoCheck, "autoUpdate": st.AutoUpdate}
}

func (s *Server) apiUpdates(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.updatesView(s.findUpdates(false)), nil
}

func (s *Server) apiUpdatesCheck(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.offline() {
		return nil, errOffline
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	items, err := s.checkForUpdates(ctx, true)
	view := s.updatesView(items)
	if err != nil {
		view["warning"] = "Couldn't reach the internet, so only connected drives were checked."
	}
	return view, nil
}

func (s *Server) apiUpdatesApply(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		IDs []string `json:"ids"`
		App bool     `json:"app"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if s.offline() {
		return nil, errOffline
	}
	n := s.applyUpdates(req.IDs, true)
	if req.App {
		s.mu.Lock()
		m := s.release
		s.mu.Unlock()
		if m == nil || llm.VersionAtLeast(Version, m.Version) {
			return nil, errors.New("no newer version of Ark is available")
		}
		s.Land.Submit("app-update", "app-update", "Ark "+m.Version, func(ctx context.Context, j *jobs.Job) error {
			ctx, cancel, err := s.internetContext(ctx)
			if err != nil {
				return err
			}
			defer cancel()
			return update.InstallApp(ctx, s.Lib, m, j)
		})
		n++
	}
	return map[string]int{"queued": n}, nil
}

func (s *Server) apiUpdatesSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.offline() {
		return nil, errOffline
	}
	var req struct {
		AutoCheck  bool `json:"autoCheck"`
		AutoUpdate bool `json:"autoUpdate"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.Lib.UpdateSettings(func(st *library.Settings) {
		st.AutoCheck, st.AutoUpdate = req.AutoCheck, req.AutoUpdate && req.AutoCheck
	})
}

// --- health ---

func (s *Server) apiHealth(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{"report": s.healthReport(), "unclean": s.isUnclean()}, nil
}

func (s *Server) isDriveMissing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.driveMissing
}

func (s *Server) isUnclean() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unclean
}

func (s *Server) apiHealthCheck(w http.ResponseWriter, r *http.Request) (any, error) {
	since := time.Now()
	j := s.Land.Submit("verify", "verify", "Checking every file", func(ctx context.Context, j *jobs.Job) error {
		rep, err := s.Lib.FullCheck(ctx, since, func(done, total int64, cur string) {
			j.Update(done, total, "verifying")
			j.SetMessage(cur)
		})
		if err != nil {
			return err
		}
		if app := library.AppBundle(); app != "" {
			if exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", app).Run() != nil {
				rep.Problems = append(rep.Problems, library.Problem{ItemID: "app", Title: "Ark app", Path: clone.AppName, Kind: library.ProblemChecksum})
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		s.storeHealth(rep)
		s.setUnclean(false)
		j.SetMessage(fmt.Sprintf("Checked %d items; %d problem(s) found", rep.Items, len(rep.Problems)))
		return nil
	})
	return map[string]any{"ok": true, "jobId": j.ID}, nil
}

// goodCopy finds another Ark holding intact-looking copies of the given files.
func goodCopy(peers []peer, id string, paths []string, have *library.Installed) *peer {
	want := map[string]library.File{}
	for _, f := range have.Files {
		want[f.Path] = f
	}
next:
	for i := range peers {
		rec := peers[i].Lib.Get(id)
		if rec == nil {
			continue
		}
		theirs := map[string]library.File{}
		for _, f := range rec.Files {
			theirs[f.Path] = f
		}
		for _, p := range paths {
			mine, t := want[p], theirs[p]
			if t.Path == "" || t.Size != mine.Size || (mine.SHA256 != "" && t.SHA256 != "" && !strings.EqualFold(mine.SHA256, t.SHA256)) {
				continue next
			}
			if fi, err := os.Stat(peers[i].Lib.Path(p)); err != nil || fi.Size() != t.Size {
				continue next
			}
		}
		return &peers[i]
	}
	return nil
}

func (s *Server) apiHealthRepair(w http.ResponseWriter, r *http.Request) (any, error) {
	rep := s.healthReport()
	if rep == nil || len(rep.Problems) == 0 {
		return map[string]any{"queued": 0, "unfixable": []string{}}, nil
	}
	byItem := map[string][]string{}
	for _, p := range rep.Problems {
		byItem[p.ItemID] = append(byItem[p.ItemID], p.Path)
	}
	peers := s.otherArks()
	var repairs []func()
	online := !s.offline()
	cat := s.catalog()
	queued, unfixable := 0, []string{}
	for id, paths := range byItem {
		id, paths := id, paths
		in := s.Lib.Get(id)
		if in == nil {
			if id == "app" {
				unfixable = append(unfixable, "the Ark app (copy Ark.app from another Ark drive)")
			}
			continue
		}
		title := id
		if in.Item != nil {
			title = in.Item.Title
		}
		if p := goodCopy(peers, id, paths, in); p != nil {
			repairs = append(repairs, func() {
				s.Land.Submit("repair", "repair:"+id, "Repair "+title, func(ctx context.Context, j *jobs.Job) error {
					j.SetMessage("Copying a good version from " + p.Name)
					return copyFromPeer(p.Lib.Root, func(src *library.Library) error {
						return clone.RepairFrom(ctx, src, s.Lib, id, paths, j)
					})
				})
			})
			queued++
			continue
		}
		it := cat.Item(id)
		if it == nil || !online && !install.Bundled(it) {
			unfixable = append(unfixable, title)
			continue
		}
		s.Jobs.Submit("install", id, "Repair "+title, func(ctx context.Context, j *jobs.Job) error {
			return s.Inst.Install(ctx, it, j)
		})
		queued++
	}
	closePeers(peers)
	for _, submit := range repairs {
		submit()
	}
	sort.Strings(unfixable)
	return map[string]any{"queued": queued, "unfixable": unfixable}, nil
}

func (s *Server) afterContentChange() {
	s.Kiwix.ClearBad()
	s.quickCheck()
	s.Kiwix.Sync()
	s.Find.Kick()
	s.Passages.Kick()
}

// --- eject and restart ---

func spawnDetached(script string, args ...string) error {
	cmd := exec.Command("/bin/sh", append([]string{"-c", script, "ark"}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func (s *Server) quitSoon() {
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.quitOnce.Do(func() { close(s.quit) })
	}()
}

// apiEject safely ejects a drive. With no path it closes Ark and ejects the
// drive Ark is running from.
func (s *Server) apiEject(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if s.Jobs.Active() || s.Land.Active() {
		return nil, errors.New("wait for copies and downloads to finish or pause them first")
	}
	if req.Path == "" {
		m := s.mode()
		mount, _, _ := sysinfo.VolumeAt(s.Lib.Root)
		if m.State != "floating" || !strings.HasPrefix(mount, "/Volumes/") {
			return nil, errors.New("this Ark isn't running from an external drive")
		}
		if err := spawnDetached(`sleep 4; exec /usr/sbin/diskutil eject "$1"`, mount); err != nil {
			return nil, err
		}
		s.Find.Close()
		s.quitSoon()
		return map[string]bool{"closing": true}, nil
	}
	if filepath.Dir(req.Path) != "/Volumes" {
		return nil, errors.New("that isn't an external drive")
	}
	if _, internal, ok := sysinfo.VolumeAt(req.Path); ok && internal {
		return nil, errors.New("that isn't an external drive")
	}
	if out, err := exec.Command("/usr/sbin/diskutil", "eject", req.Path).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("couldn't eject: %s", strings.TrimSpace(string(out)))
	}
	return map[string]bool{"ejected": true}, nil
}

func (s *Server) apiRestart(w http.ResponseWriter, r *http.Request) (any, error) {
	if !update.OwnsApp(s.Lib) && library.AppBundle() == "" {
		return nil, errors.New("not running from the app")
	}
	if err := spawnDetached(`sleep 1; exec /usr/bin/open -n "$1"`, filepath.Join(s.Lib.Root, clone.AppName)); err != nil {
		return nil, err
	}
	s.quitSoon()
	return map[string]bool{"ok": true}, nil
}

// --- notices shown across the app ---

type Notice struct {
	Level  string `json:"level"` // "warn" or "error"
	Text   string `json:"text"`
	Link   string `json:"link,omitempty"`
	Label  string `json:"label,omitempty"`
	Action string `json:"action,omitempty"`
}

func (s *Server) notices(disk sysinfo.Disk) []Notice {
	out := []Notice{}
	s.mu.Lock()
	missing, unclean, rootNotice, restart := s.driveMissing, s.unclean, s.RootNotice, s.restartNeeded
	s.mu.Unlock()
	if missing {
		message := "The drive holding this Ark was disconnected. Plug it back in to continue."
		if s.Lib.UsesImage() {
			message = "The library drive was disconnected. Plug it back in, then quit and reopen Ark."
		}
		return append(out, Notice{Level: "error", Text: message})
	}
	if rootNotice != "" {
		out = append(out, Notice{Level: "warn", Text: rootNotice})
	}
	if n := s.Lib.Notice(); n != "" {
		out = append(out, Notice{Level: "warn", Text: n})
	}
	if disk.ReadOnly {
		out = append(out, Notice{Level: "warn", Text: "This drive is read-only. Reading, search and the assistant still work, but nothing can be saved. If that's unexpected, the drive may need First Aid in Disk Utility."})
	}
	if rep := s.healthReport(); rep != nil && len(rep.Problems) > 0 {
		out = append(out, Notice{Level: "error", Text: fmt.Sprintf("%d file(s) in this library are missing or damaged.", len(rep.Problems)), Link: "#/care", Label: "Review and repair"})
	} else if unclean {
		out = append(out, Notice{Level: "warn", Text: "Ark wasn't closed properly last time, perhaps because the drive was unplugged. Files are present; a full check will confirm they're intact.", Label: "Check files", Action: "check-files"})
	}
	if restart {
		out = append(out, Notice{Level: "warn", Text: "An Ark update is installed.", Link: "#/care", Label: "Restart to finish"})
	}
	return out
}
