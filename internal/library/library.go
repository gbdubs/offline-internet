// Package library manages the on-drive layout and the record of what is installed.
//
// Drive layout:
//
//	<root>/Ark.app              the application
//	<root>/Start Here.txt
//	<root>/ark/state.json       installed items
//	<root>/ark/settings.json
//	<root>/ark/bin/<platform>/  helper binaries (kiwix-serve, llama/)
//	<root>/ark/content/zim/     Kiwix archives
//	<root>/ark/content/models/  AI models
//	<root>/ark/content/docs/    PDFs and other documents
//	<root>/ark/content/web/     offline websites
//	<root>/ark/downloads/       partial downloads
package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/regions"
)

const DataDirName = "ark"

// SchemaVersion is the layout of state.json this build understands. Older
// states are upgraded when saved; newer ones are left untouched.
const SchemaVersion = 2

type Library struct {
	Root    string // drive root
	Dir     string // ark folder on the drive or inside its mounted image
	volume  os.FileInfo
	unmount func() error

	mu       sync.Mutex
	saveMu   sync.Mutex
	state    *State
	settings *Settings

	notice         string
	needsRebuild   bool
	needsReconcile bool
	tooNew         bool
}

type State struct {
	Version int                   `json:"version"`
	Schema  int                   `json:"schema"`
	Name    string                `json:"name"`
	Created time.Time             `json:"created"`
	Items   map[string]*Installed `json:"items"`
}

type Installed struct {
	// A trimmed overview can be copied to another drive. Keep the digest
	// of its full source so later detail can use the same cached release.
	MapSourceSHA256 string         `json:"mapSourceSHA256,omitempty"`
	MajorStreets    bool           `json:"majorStreets,omitempty"`
	Regions         []regions.Zone `json:"regions,omitempty"`
	ID              string         `json:"id"`
	Item            *catalog.Item  `json:"item"` // catalog entry at install time
	Files           []File         `json:"files"`
	Size            int64          `json:"size"`
	Version         string         `json:"version,omitempty"`
	InstalledAt     time.Time      `json:"installedAt"`
	VerifiedAt      time.Time      `json:"verifiedAt,omitzero"`
}

type File struct {
	Path     string `json:"path"` // relative to Library.Dir
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256,omitempty"`
	Platform string `json:"platform,omitempty"`
	Role     string `json:"role,omitempty"`
}

type Settings struct {
	Gift  string `json:"gift,omitempty"` // identifies a pending handoff across restarts
	Model string `json:"model,omitempty"`
	// NoHistory stops recording reading history.
	NoHistory bool `json:"noHistory,omitempty"`
	// Offline blocks internet access for this library across all profiles.
	Offline bool `json:"offline,omitempty"`
	// AutoCheck looks for updates periodically when online.
	AutoCheck bool `json:"autoCheck,omitempty"`
	// AutoUpdate downloads content updates without asking.
	AutoUpdate bool `json:"autoUpdate,omitempty"`
	// NoDeepIndex keeps the search index to names, skipping section headings.
	NoDeepIndex bool `json:"noDeepIndex,omitempty"`
	// PassageIndex defaults to automatic on the Mac. "on" also allows
	// indexing on external storage. "off" is an explicit pause.
	PassageIndex string `json:"passageIndex,omitempty"`
	// PassageReminder only controls the prompt. Unix seconds, -1 to hide it.
	PassageReminder int64 `json:"passageReminder,omitempty"`
	// PassageExclusions lists items explicitly skipped in Care & Updates.
	// Older passageItems lists only recorded opt-ins, so they don't exclude anything.
	PassageExclusions []string `json:"passageExclusions,omitempty"`
	// Voice reads pages and answers aloud ("model:sid" or "system:Name").
	Voice string `json:"voice,omitempty"`
	// SpeechRate is how fast Voice reads; 1 is normal and 0 means unset.
	SpeechRate float64 `json:"speechRate,omitempty"`
	// Dictation is the speech model that turns speech into text.
	Dictation string `json:"dictation,omitempty"`
}

// Platform is the current OS/arch in the form used for tool directories.
func Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// Open loads the library at root. It never fails because of damaged data: a bad
// state file falls back to its backup, and if that is bad too the library opens
// empty with NeedsRebuild set so its contents can be recovered from disk.
func Open(root string) (*Library, error) { return open(root, true) }

func open(root string, create bool) (*Library, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	l := &Library{Root: abs, Dir: filepath.Join(abs, DataDirName)}
	if err := l.openStorage(create); err != nil {
		return nil, err
	}
	l.state = newState()
	l.load()
	l.settings = &Settings{}
	if b, err := os.ReadFile(filepath.Join(l.Dir, "settings.json")); err == nil {
		_ = json.Unmarshal(b, l.settings)
	}
	return l, nil
}

func newState() *State {
	return &State{Version: 1, Schema: SchemaVersion, Created: time.Now(), Items: map[string]*Installed{}}
}

func (l *Library) load() {
	damaged := false
	for i, path := range []string{l.statePath(), l.statePath() + ".bak"} {
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		st := newState()
		st.Schema = 0
		if err != nil || json.Unmarshal(b, st) != nil {
			damaged = true
			continue
		}
		if st.Items == nil {
			st.Items = map[string]*Installed{}
		}
		for id, in := range st.Items {
			if in == nil {
				delete(st.Items, id)
			}
		}
		l.state = st
		if st.Schema > SchemaVersion {
			l.tooNew = true
			l.notice = "This library was last used by a newer version of Ark, so this version won't change it. Update Ark to manage it."
		} else if i == 1 {
			l.notice = "Ark's list of contents was damaged and has been restored from its backup."
			l.needsReconcile = true
		}
		st.Schema = max(st.Schema, SchemaVersion)
		return
	}
	l.needsRebuild = damaged
}

// NeedsReconcile reports that the state may be older than the files on disk.
func (l *Library) NeedsReconcile() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.needsReconcile || l.needsRebuild
}

func (l *Library) statePath() string { return filepath.Join(l.Dir, "state.json") }

func (l *Library) Path(rel ...string) string {
	return filepath.Join(append([]string{l.Dir}, rel...)...)
}

func (l *Library) ContentDir(kind string) string {
	switch kind {
	case catalog.KindZIM:
		return l.Path("content", "zim")
	case catalog.KindModel:
		return l.Path("content", "models")
	case catalog.KindFile:
		return l.Path("content", "docs")
	case catalog.KindWeb:
		return l.Path("content", "web")
	case catalog.KindParts:
		return l.Path("content", "parts")
	case catalog.KindPlaces:
		return l.Path("content", "places")
	case catalog.KindTerrain:
		return l.Path("content", "terrain")
	case catalog.KindTool:
		return l.Path("bin")
	}
	return l.Path("content", "other")
}

func (l *Library) DownloadsDir() string { return l.Path("downloads") }

func (l *Library) BinDir(platform string) string { return l.Path("bin", platform) }

// AppBundle finds the .app bundle containing the running executable ("" in development).
func AppBundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	exe, _ = filepath.EvalSymlinks(exe)
	for d := filepath.Dir(exe); d != "/" && d != "."; d = filepath.Dir(d) {
		if strings.HasSuffix(d, ".app") {
			return d
		}
	}
	return ""
}

// bundledRuntimeDir returns the helper programs for platform inside app, or
// "" if the app doesn't carry a complete set.
func bundledRuntimeDir(app, platform string) string {
	if app == "" {
		return ""
	}
	dir := filepath.Join(app, "Contents", "Resources", "runtime", platform)
	for _, rel := range []string{"kiwix-serve", filepath.Join("llama", "llama-server")} {
		if fi, err := os.Stat(filepath.Join(dir, rel)); err != nil || fi.IsDir() {
			return ""
		}
	}
	return dir
}

// HasBundledRuntime reports whether Ark.app itself carries the helper programs
// for this computer, so nothing needs to be downloaded to run them.
func HasBundledRuntime() bool { return bundledRuntimeDir(AppBundle(), Platform()) != "" }

// RuntimeDir is where kiwix-serve and llama/ live: inside the app when it
// carries them, otherwise in the library (development builds, older drives).
func (l *Library) RuntimeDir() string {
	if dir := os.Getenv("ARK_RUNTIME"); dir != "" { // a modified Ark run from the Workshop
		return dir
	}
	if dir := bundledRuntimeDir(AppBundle(), Platform()); dir != "" {
		return dir
	}
	return l.BinDir(Platform())
}

// BundledFile returns a file shipped inside Ark.app ("" if absent).
func BundledFile(parts ...string) string {
	app := AppBundle()
	if app == "" {
		return ""
	}
	p := filepath.Join(append([]string{app, "Contents", "Resources"}, parts...)...)
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		return p
	}
	return ""
}

// BundledTool returns the path of an app shipped inside Ark.app ("" if absent).
func BundledTool(name string) string {
	app := AppBundle()
	if app == "" {
		return ""
	}
	p := filepath.Join(app, "Contents", "Resources", "tools", name+".app")
	if fi, err := os.Stat(p); err == nil && fi.IsDir() {
		return p
	}
	return ""
}

// RuntimeManifest describes the helper programs built into the app.
type RuntimeManifest struct {
	Kiwix         string `json:"kiwix"`
	Llama         string `json:"llama"`
	KiwixMinMacOS string `json:"kiwixMinMacOS"`
	LlamaMinMacOS string `json:"llamaMinMacOS"`
}

// Manifest returns the manifest of the active runtime; it is empty for
// runtimes installed into the library.
func (l *Library) Manifest() RuntimeManifest {
	var m RuntimeManifest
	if b, err := os.ReadFile(filepath.Join(l.RuntimeDir(), "manifest.json")); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (l *Library) Name() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.state.Name != "" {
		return l.state.Name
	}
	return filepath.Base(l.Root)
}

// SetNameIfEmpty names a library that hasn't been given a name yet.
func (l *Library) SetNameIfEmpty(name string) error {
	l.mu.Lock()
	named := l.state.Name != ""
	l.mu.Unlock()
	if named {
		return l.save()
	}
	return l.SetName(name)
}

// Keep the running marker accessible before attaching an exclusive image.
func (l *Library) runPath() string {
	if l.UsesImage() || HasBundle(l.Root) {
		return filepath.Join(l.Root, ".ark-running")
	}
	return l.Path("run.pid")
}

func InstanceAt(root string) (int, bool) {
	return (&Library{Root: root, Dir: filepath.Join(root, DataDirName)}).OtherInstance()
}

// MarkRunning records that an Ark app is using this library, on which port.
func (l *Library) MarkRunning(port int) error {
	return WriteFileAtomic(l.runPath(), []byte(fmt.Sprintf("%d %d", os.Getpid(), port)))
}

// ClearRunning removes the marker written by MarkRunning.
func (l *Library) ClearRunning() { os.Remove(l.runPath()) }

func (l *Library) runInfo() (pid, port int, ok bool) {
	b, err := os.ReadFile(l.runPath())
	if err != nil {
		return 0, 0, false
	}
	n, _ := fmt.Sscan(string(b), &pid, &port)
	return pid, port, n >= 1 && pid > 0
}

func processNamed(pid int, name string) bool {
	out, err := exec.Command("/bin/ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	return err == nil && strings.Contains(string(out), name)
}

// RunningElsewhere reports whether another live Ark process is using this library.
func (l *Library) RunningElsewhere() bool {
	_, ok := l.OtherInstance()
	return ok
}

// OtherInstance returns the port of another live Ark using this library.
func (l *Library) OtherInstance() (port int, ok bool) {
	pid, port, found := l.runInfo()
	if !found || pid == os.Getpid() || !processNamed(pid, "ark") {
		return 0, false
	}
	return port, true
}

// WasUncleanlyClosed reports that the last session ended without shutting down
// (a crash, power cut or unplugged drive).
func (l *Library) WasUncleanlyClosed() bool {
	pid, _, found := l.runInfo()
	return found && pid != os.Getpid() && !processNamed(pid, "ark")
}

// TrackChild remembers a helper process so a later launch can stop it if Ark
// itself dies without cleaning up.
func (l *Library) TrackChild(name string, pid int) {
	_ = WriteFileAtomic(l.Path("run-"+name+".pid"), []byte(strconv.Itoa(pid)))
}

// ReapChildren stops helpers orphaned by a previous session.
func (l *Library) ReapChildren() {
	// The passage models run in llama-server too, each with its own record.
	for _, child := range [][2]string{{"kiwix-serve", "kiwix-serve"}, {"llama-server", "llama-server"}, {"llama-embed", "llama-server"}, {"llama-embed-2", "llama-server"}, {"llama-rerank", "llama-server"}} {
		name := child[1]
		path := l.Path("run-" + child[0] + ".pid")
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 && processNamed(pid, name) {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
		}
		os.Remove(path)
	}
}

// LogFile opens a log, falling back to discarding output on read-only drives.
func (l *Library) LogFile(name string) *os.File {
	if err := os.MkdirAll(l.Path("logs"), 0o755); err == nil {
		if f, err := os.Create(l.Path("logs", name)); err == nil {
			return f
		}
	}
	f, _ := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	return f
}

func (l *Library) SetName(name string) error {
	l.mu.Lock()
	l.state.Name = name
	l.mu.Unlock()
	return l.save()
}

func (l *Library) Get(id string) *Installed {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Keep legacy records and files on disk without offering them for use or copying.
	in := l.state.Items[id]
	if in != nil && in.Item.IsLegacyInstaller() {
		return nil
	}
	return in
}

func (l *Library) List() []*Installed {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]*Installed, 0, len(l.state.Items))
	for _, it := range l.state.Items {
		if it.Item.IsLegacyInstaller() {
			continue
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (l *Library) Put(in *Installed) error {
	in.Size = 0
	for _, f := range in.Files {
		in.Size += f.Size
	}
	l.mu.Lock()
	l.state.Items[in.ID] = in
	l.mu.Unlock()
	return l.save()
}

// Remove deletes an item's files and forgets it.
func (l *Library) Remove(id string) error {
	l.mu.Lock()
	in := l.state.Items[id]
	delete(l.state.Items, id)
	l.mu.Unlock()
	if in == nil {
		return nil
	}
	for _, f := range in.Files {
		if err := os.Remove(l.Path(f.Path)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	l.ReclaimSpace()
	// Clean up per-item directories (models, tools) if now empty, along with
	// empty folders inside an unpacked model, up to its own folder.
	for _, f := range in.Files {
		dir := filepath.Dir(filepath.Clean(f.Path))
		if os.Remove(l.Path(dir)) != nil {
			continue
		}
		for d := filepath.Dir(dir); strings.Count(d, string(filepath.Separator)) >= 2; d = filepath.Dir(d) {
			if os.Remove(l.Path(d)) != nil {
				break
			}
		}
	}
	return l.save()
}

func (l *Library) save() error {
	l.saveMu.Lock()
	defer l.saveMu.Unlock()
	l.mu.Lock()
	if l.tooNew {
		l.mu.Unlock()
		return errors.New("this library belongs to a newer version of Ark")
	}
	b, err := json.MarshalIndent(l.state, "", " ")
	l.mu.Unlock()
	if err != nil {
		return err
	}
	// Keep the last good state: exFAT has no journal, so an unplugged drive can
	// damage whatever was written most recently.
	if cur, err := os.ReadFile(l.statePath()); err == nil && json.Valid(cur) {
		_ = WriteFileAtomic(l.statePath()+".bak", cur)
	}
	return WriteFileAtomic(l.statePath(), b)
}

// PassageIncluded applies to existing and newly installed collections alike.
func (s Settings) PassageIncluded(item string) bool {
	return !slices.Contains(s.PassageExclusions, item)
}

func (l *Library) Settings() Settings {
	l.mu.Lock()
	defer l.mu.Unlock()
	return *l.settings
}

func (l *Library) UpdateSettings(fn func(*Settings)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Serialize writers and only publish changes that will survive a restart.
	next := *l.settings
	next.PassageExclusions = slices.Clone(next.PassageExclusions)
	fn(&next)
	b, err := json.MarshalIndent(next, "", " ")
	if err != nil {
		return err
	}
	if err := WriteFileAtomic(filepath.Join(l.Dir, "settings.json"), b); err != nil {
		return err
	}
	l.settings = &next
	return nil
}

// FilesOfKind returns absolute paths of installed files for items of kind,
// filtered to the current platform for tools.
func (l *Library) FilesOfKind(kind string) []string {
	var out []string
	for _, in := range l.List() {
		if in.Item == nil || in.Item.Kind != kind {
			continue
		}
		for _, f := range in.Files {
			out = append(out, l.Path(f.Path))
		}
	}
	return out
}

// InstalledSize is the total size of installed content.
func (l *Library) InstalledSize() int64 {
	var n int64
	for _, in := range l.List() {
		n += in.Size
	}
	return n
}

// WriteFileAtomic writes via a temp file + rename so a power cut never
// leaves a half-written state file.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil { // not every filesystem supports this
		_ = d.Sync()
		d.Close()
	}
	return nil
}
