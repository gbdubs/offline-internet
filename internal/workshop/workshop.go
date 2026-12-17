package workshop

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/web"
	"github.com/klauspost/compress/zstd"
)

// Project is a folder someone is working on.
type Project struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Kind    string    `json:"kind"` // "ark" (a private copy) or "folder"
	Created time.Time `json:"created"`
	Missing bool      `json:"missing,omitempty"` // its folder can't be found right now
}

// Task is a long-running step for a project.
type Task struct {
	Kind  string `json:"kind"`
	State string `json:"state"` // running, done, failed
	Log   string `json:"log,omitempty"`
}

// Model is a local AI model Pi can use.
type Model struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Path    string `json:"-"`
	Fits    bool   `json:"fits"`
	Context int    `json:"context"`
}

// Checkpoint is a saved state of a project.
type Checkpoint struct {
	ID    string    `json:"id"`
	Label string    `json:"label"`
	At    time.Time `json:"at"`
	Size  int64     `json:"size"`
}

// Change is one file that differs from a checkpoint.
type Change struct {
	Path  string `json:"path"`
	State string `json:"state"` // added, changed, deleted
}

type running struct {
	url  string
	stop func()
}

// Manager runs the Workshop.
type Manager struct {
	Lib      *library.Library
	Home     string // tools and caches, on this Mac's own disk
	Main     func() http.Handler
	Models   func() []Model
	BeforePi func() // frees memory for a local model

	mu       sync.Mutex
	projects []Project
	tasks    map[string]*Task
	previews map[string]*running
	runs     map[string]*running
	toolMu   sync.Mutex
}

// New opens the Workshop's records.
func New(lib *library.Library, main func() http.Handler, models func() []Model, beforePi func()) *Manager {
	home, _ := os.UserHomeDir()
	m := &Manager{Lib: lib, Home: filepath.Join(home, "Library", "Application Support", "Ark", "workshop"), Main: main, Models: models, BeforePi: beforePi,
		tasks: map[string]*Task{}, previews: map[string]*running{}, runs: map[string]*running{}}
	if b, err := os.ReadFile(m.recordPath()); err == nil {
		json.Unmarshal(b, &m.projects)
	}
	// Private copies live inside the library, which can move: drives mount under
	// different names, and landing brings the Workshop onto this Mac.
	for i, p := range m.projects {
		if p.Kind == "ark" {
			m.projects[i].Path = m.Lib.Path("workshop", "projects", p.ID)
		}
	}
	return m
}

func (m *Manager) recordPath() string { return m.Lib.Path("workshop", "projects.json") }
func (m *Manager) checkpointDir(id string) string {
	return m.Lib.Path("workshop", "checkpoints", id)
}

func (m *Manager) saveLocked() error {
	b, err := json.MarshalIndent(m.projects, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.recordPath()), 0o755); err != nil {
		return err
	}
	return library.WriteFileAtomic(m.recordPath(), b)
}

// Available explains whether the bundled tools can run here.
func (m *Manager) Available() (bool, string) {
	if runtime.GOARCH != "arm64" {
		return false, "The Workshop's tools are built for Apple Silicon Macs."
	}
	if library.BundledFile("workshop", "ark-source.tar.zst") == "" {
		return false, "This copy of Ark doesn't include the Workshop's tools."
	}
	return true, ""
}

// Projects lists projects.
func (m *Manager) Projects() []Project {
	m.mu.Lock()
	out := append([]Project{}, m.projects...)
	m.mu.Unlock()
	for i := range out {
		if fi, err := os.Stat(out[i].Path); err != nil || !fi.IsDir() {
			out[i].Missing = true
		}
	}
	return out
}

func (m *Manager) find(id string) (Project, error) {
	for _, p := range m.Projects() {
		if p.ID == id {
			return p, nil
		}
	}
	return Project{}, errors.New("that project no longer exists")
}

// project returns a project whose files are available to work on.
func (m *Manager) project(id string) (Project, error) {
	p, err := m.find(id)
	if err == nil && p.Missing {
		return p, errors.New("this project's folder isn't available. If it's on a drive, connect the drive")
	}
	return p, err
}

func newID() string { return fmt.Sprintf("p%x", time.Now().UnixNano()) }

// CreateCopy makes a new private copy of Ark's source.
func (m *Manager) CreateCopy(name string) (Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "My Ark"
	}
	src := library.BundledFile("workshop", "ark-source.tar.zst")
	if src == "" {
		return Project{}, errors.New("this copy of Ark doesn't include its source")
	}
	id := newID()
	dir := m.Lib.Path("workshop", "projects", id)
	if err := Unpack(src, dir); err != nil {
		os.RemoveAll(dir)
		return Project{}, err
	}
	p := Project{ID: id, Name: name, Path: dir, Kind: "ark", Created: time.Now()}
	if err := m.add(p); err != nil {
		return p, err
	}
	_, err := m.Checkpoint(id, "Original")
	return p, err
}

// AddFolder registers an existing folder without changing it.
func (m *Manager) AddFolder(path string) (Project, error) {
	fi, err := os.Stat(path)
	if err != nil || !fi.IsDir() {
		return Project{}, errors.New("that folder can't be opened")
	}
	path, _ = filepath.Abs(path)
	for _, p := range m.Projects() {
		if p.Path == path {
			return p, nil
		}
	}
	p := Project{ID: newID(), Name: filepath.Base(path), Path: path, Kind: "folder", Created: time.Now()}
	return p, m.add(p)
}

func (m *Manager) add(p Project) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.projects = append(m.projects, p)
	return m.saveLocked()
}

// Remove forgets a project. Only private copies have their files deleted.
func (m *Manager) Remove(id string) error {
	p, err := m.find(id)
	if err != nil {
		return err
	}
	m.Stop(id)
	m.mu.Lock()
	m.projects = slices.DeleteFunc(m.projects, func(x Project) bool { return x.ID == id })
	err = m.saveLocked()
	m.mu.Unlock()
	os.RemoveAll(m.checkpointDir(id))
	os.RemoveAll(filepath.Join(m.Home, "runs", id))
	if p.Kind == "ark" && strings.HasPrefix(p.Path, m.Lib.Path("workshop", "projects")+string(filepath.Separator)) {
		os.RemoveAll(p.Path)
	}
	return err
}

// --- tools ---

var toolBundles = map[string]string{"go": "go-darwin-arm64.tar.zst", "pi": "pi-darwin-arm64.tar.zst"}

// bundleID identifies a bundle by its contents, so copies of Ark on different
// drives share one unpacked tool whatever their file dates.
func bundleID(name, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	fmt.Fprint(h, name, fi.Size())
	if _, err := io.CopyN(h, f, 1<<20); err != nil && err != io.EOF {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)[:6]), nil
}

// tool unpacks a bundled tool the first time it is needed, onto this Mac's own
// disk, where it runs fastest and leaves the drive alone.
func (m *Manager) tool(name string) (string, error) {
	bundle := library.BundledFile("workshop", toolBundles[name])
	if bundle == "" {
		return "", fmt.Errorf("%s isn't included in this copy of Ark", name)
	}
	id, err := bundleID(name, bundle)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(m.Home, "tools", name+"-"+id)
	m.toolMu.Lock()
	defer m.toolMu.Unlock()
	if _, err := os.Stat(filepath.Join(dir, ".ready")); err == nil {
		return dir, nil
	}
	tmp := dir + ".tmp"
	os.RemoveAll(tmp)
	if err := Unpack(bundle, tmp); err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	if err := os.WriteFile(filepath.Join(tmp, ".ready"), nil, 0o644); err != nil {
		return "", err
	}
	os.RemoveAll(dir)
	return dir, os.Rename(tmp, dir)
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

var unsafeProfileChars = regexp.MustCompile(`["\\\n]`)

// sandboxProfile limits a program to writing in the given folders, reading
// little of the home folder and other drives, and, unless allowed, reaching
// only this computer.
func (m *Manager) sandboxProfile(writes, reads []string, internet bool) (string, error) {
	home, _ := os.UserHomeDir()
	quote := func(p string) (string, error) {
		p = realPath(p)
		if unsafeProfileChars.MatchString(p) {
			return "", fmt.Errorf("this folder's name can't be protected: %s", p)
		}
		return `(subpath "` + p + `")`, nil
	}
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	if !internet {
		b.WriteString("(deny network*)\n(allow network* (remote ip \"localhost:*\"))\n(allow network-bind (local ip \"*:*\"))\n(allow network-inbound (local ip \"localhost:*\"))\n(allow network* (remote unix-socket))\n(allow network* (local unix-socket))\n")
	}
	h, err := quote(home)
	if err != nil {
		return "", err
	}
	b.WriteString("(deny file-read-data " + h + ` (subpath "/Volumes"))` + "\n(deny file-write*)\n")
	b.WriteString(`(allow file-write* (subpath "/private/tmp") (subpath "/private/var/folders") (subpath "/dev"))` + "\n")
	for _, list := range []struct {
		rule  string
		paths []string
	}{{"file-read-data", append(append([]string{m.Home}, reads...), writes...)}, {"file-write*", writes}} {
		for _, p := range list.paths {
			q, err := quote(p)
			if err != nil {
				return "", err
			}
			b.WriteString("(allow " + list.rule + " " + q + ")\n")
		}
	}
	return b.String(), nil
}

type toolEnv struct {
	env     []string
	profile string
	goDir   string
}

// environment prepares the tools and limits for commands in a project.
func (m *Manager) environment(p Project, extraWrites, extraReads []string, internet bool) (*toolEnv, error) {
	goDir, err := m.tool("go")
	if err != nil {
		return nil, err
	}
	piDir, err := m.tool("pi")
	if err != nil {
		return nil, err
	}
	bin := filepath.Join(m.Home, "bin")
	cache, tmp := filepath.Join(m.Home, "cache"), filepath.Join(m.Home, "tmp")
	agent := filepath.Join(m.Home, "pi-agent")
	for _, d := range []string{bin, cache, tmp, agent} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	piBin := filepath.Join(piDir, "pi", "pi")
	check := filepath.Join(bin, "ark-js-check")
	script := "#!/bin/sh\nBUN_BE_BUN=1 exec \"" + piBin + "\" build --no-bundle \"$1\" --outfile=\"${TMPDIR:-/tmp}/ark-js-check.js\" >/dev/null\n"
	if err := os.WriteFile(check, []byte(script), 0o755); err != nil {
		return nil, err
	}
	gobin := filepath.Join(goDir, "go", "bin")
	env := []string{"HOME=" + agent, "PATH=" + gobin + ":" + filepath.Dir(piBin) + ":" + bin + ":/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=" + tmp, "TERM=xterm-256color", "LANG=en_US.UTF-8",
		"GOROOT=" + filepath.Join(goDir, "go"), "GOCACHE=" + filepath.Join(cache, "go-build"), "GOMODCACHE=" + filepath.Join(cache, "go-mod"), "GOPATH=" + filepath.Join(cache, "go"), "GOTOOLCHAIN=local", "GOPROXY=off", "CGO_ENABLED=0",
		"ARK_JS_CHECK=" + check, "PI_CODING_AGENT_DIR=" + agent, "PI_SKIP_VERSION_CHECK=1", "PI_TELEMETRY=0"}
	if !internet {
		env = append(env, "PI_OFFLINE=1")
	}
	if p.Kind == "ark" {
		env = append(env, "GOFLAGS=-mod=vendor")
	}
	writes := append([]string{p.Path, cache, tmp, agent, bin}, extraWrites...)
	profile, err := m.sandboxProfile(writes, extraReads, internet)
	if err != nil {
		return nil, err
	}
	file := filepath.Join(tmp, "sandbox-"+p.ID+".sb")
	if err := os.WriteFile(file, []byte(profile), 0o644); err != nil {
		return nil, err
	}
	return &toolEnv{env: env, profile: file, goDir: goDir}, nil
}

func (m *Manager) setTask(id string, t *Task) {
	m.mu.Lock()
	m.tasks[id] = t
	m.mu.Unlock()
}

// TaskFor returns a project's latest task.
func (m *Manager) TaskFor(id string) *Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.tasks[id]; t != nil {
		c := *t
		return &c
	}
	return nil
}

type taskLog struct {
	m *Manager
	t *Task
}

func (w taskLog) Write(b []byte) (int, error) {
	w.m.mu.Lock()
	w.t.Log += string(b)
	if len(w.t.Log) > 60000 {
		w.t.Log = w.t.Log[len(w.t.Log)-60000:]
	}
	w.m.mu.Unlock()
	return len(b), nil
}

func (m *Manager) begin(id, kind string) (*Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.tasks[id]; t != nil && t.State == "running" {
		return nil, errors.New("wait for the current step to finish")
	}
	t := &Task{Kind: kind, State: "running"}
	m.tasks[id] = t
	return t, nil
}

func (m *Manager) finish(t *Task, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t.State = "done"
	if err != nil {
		t.State = "failed"
		t.Log += "\n" + err.Error() + "\n"
	}
}

func (m *Manager) sandboxed(ctx context.Context, te *toolEnv, dir string, log io.Writer, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append([]string{"-f", te.profile, name}, args...)...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, te.env, log, log
	return cmd
}

func arkOnly(p Project) error {
	if p.Kind != "ark" {
		return errors.New("this works only on a copy of Ark")
	}
	return nil
}

// Check runs a copy's tests in the background.
func (m *Manager) Check(id string) error {
	p, err := m.project(id)
	if err != nil {
		return err
	}
	if err := arkOnly(p); err != nil {
		return err
	}
	t, err := m.begin(id, "check")
	if err != nil {
		return err
	}
	go func() {
		te, err := m.environment(p, nil, nil, false)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			err = m.sandboxed(ctx, te, p.Path, taskLog{m, t}, "/bin/sh", "scripts/check.sh").Run()
		}
		m.finish(t, err)
	}()
	return nil
}

// --- previews ---

// previewAllowed are the only changes a preview may ask the real Ark to make.
var previewAllowed = map[string]bool{"/api/chat": true, "/api/translate": true, "/api/planner": true}

// PreviewHandler shows a copy's interface while reading from the running Ark.
// Everything that would change the library or saved data is refused.
func (m *Manager) PreviewHandler(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/kiwix/") && !strings.HasPrefix(path, "/files/") && !strings.HasPrefix(path, "/android/") && !strings.HasPrefix(path, "/phone/") {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Security-Policy", web.LocalAssets)
			w.Header().Set("X-DNS-Prefetch-Control", "off")
			files.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !previewAllowed[path] {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":"Previews can't change your library or saved data."}`)
			return
		}
		m.Main().ServeHTTP(w, r)
	})
}

// Preview starts or returns the interface preview for a copy of Ark.
func (m *Manager) Preview(id string) (string, error) {
	p, err := m.project(id)
	if err != nil {
		return "", err
	}
	if err := arkOnly(p); err != nil {
		return "", err
	}
	m.mu.Lock()
	r := m.previews[id]
	m.mu.Unlock()
	if r != nil {
		return r.url, nil
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	srv := &http.Server{Handler: m.PreviewHandler(filepath.Join(p.Path, "web")), ReadHeaderTimeout: 20 * time.Second}
	go srv.Serve(l)
	url := fmt.Sprintf("http://127.0.0.1:%d/", l.Addr().(*net.TCPAddr).Port)
	m.mu.Lock()
	m.previews[id] = &running{url: url, stop: func() { srv.Close() }}
	m.mu.Unlock()
	return url, nil
}

// --- running a modified Ark ---

// mirrorLibrary builds a throwaway library of links to the real content.
// Removing or replacing anything there can't touch the originals.
func (m *Manager) mirrorLibrary(root string) error {
	os.RemoveAll(root)
	src := m.Lib.Path("content")
	dst := filepath.Join(root, "ark")
	err := filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil || strings.HasPrefix(fi.Name(), "._") {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, "content", rel)
		if fi.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		return os.Symlink(p, to)
	})
	if err != nil {
		return err
	}
	if b, err := os.ReadFile(m.Lib.Path("state.json")); err == nil {
		os.WriteFile(filepath.Join(dst, "state.json"), b, 0o644)
	}
	if entries, err := os.ReadDir(m.Lib.Path("index")); err == nil {
		os.MkdirAll(filepath.Join(dst, "index"), 0o755)
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				os.Symlink(m.Lib.Path("index", e.Name()), filepath.Join(dst, "index", e.Name()))
			}
		}
	}
	return nil
}

var arkURL = regexp.MustCompile(`ARK_URL=(http://127\.0\.0\.1:\d+/)`)

type urlWatch struct {
	taskLog
	found chan string
	buf   bytes.Buffer
}

func (w *urlWatch) Write(b []byte) (int, error) {
	w.buf.Write(b)
	if m := arkURL.FindSubmatch(w.buf.Bytes()); m != nil {
		select {
		case w.found <- string(m[1]):
		default:
		}
	}
	return w.taskLog.Write(b)
}

// BuildAndRun compiles a copy and runs it, confined, on a throwaway library.
func (m *Manager) BuildAndRun(id string) error {
	p, err := m.project(id)
	if err != nil {
		return err
	}
	if err := arkOnly(p); err != nil {
		return err
	}
	t, err := m.begin(id, "build")
	if err != nil {
		return err
	}
	go func() {
		err := m.buildAndRun(p, t)
		m.finish(t, err)
	}()
	return nil
}

func (m *Manager) buildAndRun(p Project, t *Task) error {
	m.stopRun(p.ID)
	runDir := filepath.Join(m.Home, "runs", p.ID)
	lib := filepath.Join(runDir, "library")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return err
	}
	reads := []string{m.Lib.Root}
	if app := library.AppBundle(); app != "" {
		reads = append(reads, app)
	}
	te, err := m.environment(p, []string{runDir}, reads, false)
	if err != nil {
		return err
	}
	log := taskLog{m, t}
	fmt.Fprintln(log, "Building…")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	bin := filepath.Join(runDir, "ark")
	version := "dev"
	if b, err := os.ReadFile(filepath.Join(p.Path, "VERSION")); err == nil && regexp.MustCompile(`^[0-9A-Za-z.+-]+$`).Match(bytes.TrimSpace(b)) {
		version = string(bytes.TrimSpace(b))
	}
	if err := m.sandboxed(ctx, te, p.Path, log, filepath.Join(te.goDir, "go", "bin", "go"), "build", "-ldflags", "-X github.com/gbdubs/offline-internet/internal/server.Version="+version+"-modified", "-o", bin, "./cmd/ark").Run(); err != nil {
		return fmt.Errorf("the build failed: %w", err)
	}
	fmt.Fprintln(log, "Starting your version on a temporary copy of the library…")
	if err := m.mirrorLibrary(lib); err != nil {
		return err
	}
	runCtx, stop := context.WithCancel(context.Background())
	w := &urlWatch{taskLog: log, found: make(chan string, 1)}
	cmd := m.sandboxed(runCtx, te, runDir, w, bin, "--root", lib, "--no-browser", "--port", "0")
	cmd.Env = append(cmd.Env, "ARK_RUNTIME="+m.Lib.RuntimeDir())
	stopGently(cmd)
	if err := cmd.Start(); err != nil {
		stop()
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case url := <-w.found:
		m.mu.Lock()
		m.runs[p.ID] = &running{url: url, stop: stop}
		m.mu.Unlock()
		fmt.Fprintln(log, "Running at", url)
		return nil
	case err := <-exited:
		stop()
		return fmt.Errorf("your version stopped while starting: %v", err)
	case <-time.After(45 * time.Second):
		stop()
		return errors.New("your version didn't start within 45 seconds")
	}
}

// stopGently asks a running Ark to quit when its context ends, so it can stop
// the programs it started. Killing it outright would leave them running.
func stopGently(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
}

func (m *Manager) stopRun(id string) {
	m.mu.Lock()
	r := m.runs[id]
	delete(m.runs, id)
	m.mu.Unlock()
	if r != nil {
		r.stop()
	}
}

// Stop ends a project's preview and running version.
func (m *Manager) Stop(id string) {
	m.stopRun(id)
	m.mu.Lock()
	r := m.previews[id]
	delete(m.previews, id)
	m.mu.Unlock()
	if r != nil {
		r.stop()
	}
}

// StopAll ends everything when Ark quits.
func (m *Manager) StopAll() {
	for _, p := range m.Projects() {
		m.Stop(p.ID)
	}
}

// URLs reports what is running for a project.
func (m *Manager) URLs(id string) (preview, run string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.previews[id]; r != nil {
		preview = r.url
	}
	if r := m.runs[id]; r != nil {
		run = r.url
	}
	return
}

// --- editor and Pi ---

// OpenEditor opens a project in Vim, which comes with macOS, in Terminal.
func (m *Manager) OpenEditor(id string) error {
	p, err := m.project(id)
	if err != nil {
		return err
	}
	file, err := m.editorLauncher(p)
	if err != nil {
		return err
	}
	return launch("-a", "Terminal", file)
}

const vimPath = "/usr/bin/vim"

// vimSetup makes Vim approachable and keeps its files out of the project. It is
// only a starting point: the file is never replaced, so people can change it.
const vimSetup = `" Ark's setup for Vim. Change anything you like; Ark won't overwrite this file.
set nocompatible
filetype plugin indent on
syntax enable

" Files can't run commands just by being opened.
set nomodeline noexrc secure

set number ruler showcmd showmode laststatus=2
set mouse=a backspace=indent,eol,start
set hlsearch incsearch ignorecase smartcase wildmenu hidden
set statusline=%f\ %m%=i\ type\ \ Esc\ stop\ \ :w\ save\ \ :Ex\ files\ \ :q\ quit\ \ %l:%c

let &directory = $ARK_VIM_DIR . '/swap//'
let &viminfofile = $ARK_VIM_DIR . '/viminfo'

" The file list.
let g:netrw_home = $ARK_VIM_DIR
let g:netrw_banner = 0
let g:netrw_liststyle = 3
let g:netrw_list_hide = '^\._.*,^\.DS_Store$'
`

// editorLauncher writes the script Terminal runs to open a project in Vim.
func (m *Manager) editorLauncher(p Project) (string, error) {
	if _, err := os.Stat(vimPath); err != nil {
		return "", errors.New("this Mac doesn't have Vim, which normally comes with macOS")
	}
	dir := filepath.Join(m.Home, "editor")
	if err := os.MkdirAll(filepath.Join(dir, "swap"), 0o755); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(m.Home, "tmp"), 0o755); err != nil {
		return "", err
	}
	vimrc := filepath.Join(dir, "vimrc")
	if _, err := os.Stat(vimrc); errors.Is(err, os.ErrNotExist) {
		if err := library.WriteFileAtomic(vimrc, []byte(vimSetup)); err != nil {
			return "", err
		}
	}
	script := "#!/bin/bash\nclear\ncd " + shellQuote(p.Path) + " || exit 1\nexport ARK_VIM_DIR=" + shellQuote(dir) + "\nexec " + vimPath + " -u " + shellQuote(vimrc) + " .\n"
	file := filepath.Join(m.Home, "tmp", "editor-"+p.ID+".command")
	return file, os.WriteFile(file, []byte(script), 0o700)
}

// launch opens a Mac app. Automated tests set ARK_WORKSHOP_DRY_RUN so no windows appear.
func launch(args ...string) error {
	if os.Getenv("ARK_WORKSHOP_DRY_RUN") != "" {
		return nil
	}
	return exec.Command("/usr/bin/open", args...).Run()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// OpenPi starts Pi in Terminal, confined to the project, with a local model.
func (m *Manager) OpenPi(id, modelID string, internet bool) error {
	p, err := m.project(id)
	if err != nil {
		return err
	}
	var model *Model
	for _, x := range m.Models() {
		if x.ID == modelID {
			x := x
			model = &x
		}
	}
	if model == nil && !internet {
		return errors.New("choose an AI model first, or allow internet access to use an online one")
	}
	if p.Kind == "ark" {
		if _, err := m.Checkpoint(id, "Before Pi"); err != nil {
			return err
		}
	}
	te, err := m.environment(p, nil, nil, internet)
	if err != nil {
		return err
	}
	piDir, err := m.tool("pi")
	if err != nil {
		return err
	}
	pi := filepath.Join(piDir, "pi", "pi")
	agent := filepath.Join(m.Home, "pi-agent")
	var s strings.Builder
	s.WriteString("#!/bin/bash\nclear\ncd " + shellQuote(p.Path) + " || exit 1\n")
	for _, e := range te.env {
		k, v, _ := strings.Cut(e, "=")
		s.WriteString("export " + k + "=" + shellQuote(v) + "\n")
	}
	args := ""
	if model != nil {
		port, err := freePort()
		if err != nil {
			return err
		}
		if m.BeforePi != nil {
			m.BeforePi()
		}
		cfg := map[string]any{"providers": map[string]any{"ark": map[string]any{"name": "Ark", "baseUrl": fmt.Sprintf("http://127.0.0.1:%d/v1", port), "api": "openai-completions", "apiKey": "local",
			"models": []any{map[string]any{"id": model.ID, "name": model.Title, "contextWindow": model.Context, "maxTokens": 8192, "reasoning": false, "input": []string{"text"}, "cost": map[string]int{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0}}}}}}
		b, _ := json.MarshalIndent(cfg, "", " ")
		if err := os.WriteFile(filepath.Join(agent, "models.json"), b, 0o600); err != nil {
			return err
		}
		llama := filepath.Join(m.Lib.RuntimeDir(), "llama", "llama-server")
		fmt.Fprintf(&s, "echo 'Starting %s. This can take a minute.'\n", strings.ReplaceAll(model.Title, "'", ""))
		fmt.Fprintf(&s, "%s -m %s --host 127.0.0.1 --port %d --jinja -c %d -ngl 999 --no-webui >%s 2>&1 &\nLLAMA=$!\ntrap 'kill $LLAMA 2>/dev/null' EXIT\n", shellQuote(llama), shellQuote(model.Path), port, model.Context, shellQuote(filepath.Join(m.Home, "tmp", "llama.log")))
		fmt.Fprintf(&s, "until /usr/bin/curl -fs http://127.0.0.1:%d/health >/dev/null; do kill -0 $LLAMA 2>/dev/null || { echo 'The model could not start.'; read -r; exit 1; }; sleep 0.5; done\n", port)
		args = " --provider ark --model " + shellQuote(model.ID)
	}
	if p.Kind == "ark" {
		args += " --approve" // these instructions ship with Ark; other folders get Pi's own prompt
	}
	s.WriteString("clear\necho 'Pi is limited to this folder. Ark saved a checkpoint first, when this is a copy of Ark.'\n")
	s.WriteString("/usr/bin/sandbox-exec -f " + shellQuote(te.profile) + " " + shellQuote(pi) + args + "\n")
	file := filepath.Join(m.Home, "tmp", "pi-"+id+".command")
	if err := os.WriteFile(file, []byte(s.String()), 0o700); err != nil {
		return err
	}
	return launch("-a", "Terminal", file)
}

// --- checkpoints ---

var skippedDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "build": true, "dist": true, ".cache": true, ".venv": true, "__pycache__": true}

const maxCheckpointBytes = 500 << 20

func skipInCheckpoint(rel string, fi os.FileInfo) bool {
	if fi.IsDir() {
		return skippedDirs[fi.Name()]
	}
	return fi.Size() > 25<<20
}

// Checkpoint saves a project's current files.
func (m *Manager) Checkpoint(id, label string) (Checkpoint, error) {
	p, err := m.project(id)
	if err != nil {
		return Checkpoint{}, err
	}
	dir := m.checkpointDir(id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Checkpoint{}, err
	}
	cp := Checkpoint{ID: fmt.Sprintf("%d", time.Now().UnixNano()), Label: strings.TrimSpace(label), At: time.Now()}
	if cp.Label == "" {
		cp.Label = "Saved"
	}
	file := filepath.Join(dir, cp.ID+".tar.zst")
	f, err := os.Create(file)
	if err != nil {
		return cp, err
	}
	defer f.Close()
	z, err := zstd.NewWriter(f, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return cp, err
	}
	t := tar.NewWriter(z)
	var total int64
	err = writeTree(t, p.Path, func(rel string, fi os.FileInfo) bool {
		if skipInCheckpoint(rel, fi) {
			return true
		}
		total += fi.Size()
		return false
	})
	if e := t.Close(); err == nil {
		err = e
	}
	if e := z.Close(); err == nil {
		err = e
	}
	if err == nil && total > maxCheckpointBytes {
		err = errors.New("this folder is too large for checkpoints")
	}
	if err != nil {
		os.Remove(file)
		return cp, err
	}
	fi, _ := f.Stat()
	cp.Size = fi.Size()
	b, _ := json.Marshal(cp)
	return cp, os.WriteFile(filepath.Join(dir, cp.ID+".json"), b, 0o644)
}

// Checkpoints lists saved states, newest first.
func (m *Manager) Checkpoints(id string) []Checkpoint {
	out := []Checkpoint{}
	files, _ := filepath.Glob(filepath.Join(m.checkpointDir(id), "*.json"))
	for _, f := range files {
		var c Checkpoint
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &c) == nil {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Checkpoint) int { return b.At.Compare(a.At) })
	return out
}

func (m *Manager) checkpointFile(id, cp string) (string, error) {
	if !regexp.MustCompile(`^\d+$`).MatchString(cp) {
		return "", errors.New("unknown checkpoint")
	}
	p := filepath.Join(m.checkpointDir(id), cp+".tar.zst")
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("unknown checkpoint")
	}
	return p, nil
}

func readCheckpoint(file string, fn func(name string, data []byte) error) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := zstd.NewReader(f)
	if err != nil {
		return err
	}
	defer z.Close()
	t := tar.NewReader(z)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(t)
		if err != nil {
			return err
		}
		if err := fn(h.Name, b); err != nil {
			return err
		}
	}
}

func currentFiles(root string) map[string]string {
	out := map[string]string{}
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			return nil
		}
		if strings.HasPrefix(fi.Name(), "._") || fi.Name() == ".DS_Store" || skipInCheckpoint(rel, fi) {
			if fi.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if fi.Mode().IsRegular() {
			out[filepath.ToSlash(rel)] = p
		}
		return nil
	})
	return out
}

// Changes compares a project with a checkpoint (the oldest by default).
func (m *Manager) Changes(id, cp string) ([]Change, string, error) {
	p, err := m.project(id)
	if err != nil {
		return nil, "", err
	}
	if cp == "" {
		list := m.Checkpoints(id)
		if len(list) == 0 {
			return []Change{}, "", nil
		}
		cp = list[len(list)-1].ID
	}
	file, err := m.checkpointFile(id, cp)
	if err != nil {
		return nil, "", err
	}
	now := currentFiles(p.Path)
	out := []Change{}
	err = readCheckpoint(file, func(name string, data []byte) error {
		cur, ok := now[name]
		delete(now, name)
		if !ok {
			out = append(out, Change{name, "deleted"})
		} else if b, err := os.ReadFile(cur); err != nil || !bytes.Equal(b, data) {
			out = append(out, Change{name, "changed"})
		}
		return nil
	})
	for name := range now {
		out = append(out, Change{name, "added"})
	}
	slices.SortFunc(out, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return out, cp, err
}

// DiffLine is one line of a comparison.
type DiffLine struct {
	Op   string `json:"op"` // " ", "+", "-"
	Text string `json:"text"`
}

// Diff compares one file with a checkpoint.
func (m *Manager) Diff(id, cp, name string) ([]DiffLine, error) {
	p, err := m.project(id)
	if err != nil {
		return nil, err
	}
	file, err := m.checkpointFile(id, cp)
	if err != nil {
		return nil, err
	}
	var before []byte
	if err := readCheckpoint(file, func(n string, d []byte) error {
		if n == name {
			before = d
		}
		return nil
	}); err != nil {
		return nil, err
	}
	target := filepath.Join(p.Path, filepath.FromSlash(name))
	if rel, err := filepath.Rel(p.Path, target); err != nil || strings.HasPrefix(rel, "..") {
		return nil, errors.New("that file is outside this project")
	}
	after, _ := os.ReadFile(target)
	return diffLines(string(before), string(after)), nil
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func diffLines(before, after string) []DiffLine {
	a, b := splitLines(before), splitLines(after)
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	ea, eb := len(a), len(b)
	for ea > start && eb > start && a[ea-1] == b[eb-1] {
		ea--
		eb--
	}
	out := []DiffLine{}
	for _, l := range a[max(0, start-3):start] {
		out = append(out, DiffLine{" ", l})
	}
	x, y := a[start:ea], b[start:eb]
	if len(x)*len(y) > 4_000_000 {
		for _, l := range x {
			out = append(out, DiffLine{"-", l})
		}
		for _, l := range y {
			out = append(out, DiffLine{"+", l})
		}
	} else {
		t := make([][]int32, len(x)+1)
		for i := range t {
			t[i] = make([]int32, len(y)+1)
		}
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				if x[i] == y[j] {
					t[i][j] = t[i+1][j+1] + 1
				} else {
					t[i][j] = max(t[i+1][j], t[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(x) || j < len(y) {
			switch {
			case i < len(x) && j < len(y) && x[i] == y[j]:
				out = append(out, DiffLine{" ", x[i]})
				i++
				j++
			case j >= len(y) || (i < len(x) && t[i+1][j] >= t[i][j+1]):
				out = append(out, DiffLine{"-", x[i]})
				i++
			default:
				out = append(out, DiffLine{"+", y[j]})
				j++
			}
		}
	}
	for _, l := range a[ea:min(len(a), ea+3)] {
		out = append(out, DiffLine{" ", l})
	}
	return out
}

// Restore returns a project to a checkpoint, saving the current state first.
func (m *Manager) Restore(id, cp string) error {
	p, err := m.project(id)
	if err != nil {
		return err
	}
	file, err := m.checkpointFile(id, cp)
	if err != nil {
		return err
	}
	if _, err := m.Checkpoint(id, "Before restoring"); err != nil {
		return err
	}
	now := currentFiles(p.Path)
	err = readCheckpoint(file, func(name string, data []byte) error {
		delete(now, name)
		target := filepath.Join(p.Path, filepath.FromSlash(name))
		if rel, err := filepath.Rel(p.Path, target); err != nil || strings.HasPrefix(rel, "..") {
			return errors.New("unsafe path in checkpoint")
		}
		if cur, err := os.ReadFile(target); err == nil && bytes.Equal(cur, data) {
			return nil
		}
		os.MkdirAll(filepath.Dir(target), 0o755)
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		return err
	}
	for _, f := range now {
		os.Remove(f)
	}
	return nil
}
