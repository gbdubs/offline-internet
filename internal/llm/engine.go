// Package llm runs a local model with llama-server and drives a small
// research agent that answers questions using the offline library.
package llm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

const idleTimeout = 20 * time.Minute

// defaultMinMacOS applies when the runtime has no manifest (development builds).
const defaultMinMacOS = "13.3"

// forcedMacOSVersion lets a test build pretend to run on another macOS:
// go build -ldflags "-X .../internal/llm.forcedMacOSVersion=12.7"
var forcedMacOSVersion string

// VersionAtLeast compares dotted versions; a missing part counts as 0.
func VersionAtLeast(have, want string) bool {
	h, w := strings.Split(have, "."), strings.Split(want, ".")
	for i := 0; i < len(h) || i < len(w); i++ {
		var a, b int
		if i < len(h) {
			a, _ = strconv.Atoi(h[i])
		}
		if i < len(w) {
			b, _ = strconv.Atoi(w[i])
		}
		if a != b {
			return a > b
		}
	}
	return true
}

func unsupportedMessage(have, min string) string {
	if have == "" || min == "" || VersionAtLeast(have, min) {
		return ""
	}
	return fmt.Sprintf("Ask needs macOS %s or newer, and this Mac has macOS %s. Search, maps and the rest of the library still work.", min, have)
}

// Unsupported explains why the AI runtime can't run on this Mac ("" if it can).
func (e *Engine) Unsupported() string {
	_, reason := e.runtimeRequirements()
	return reason
}

func (e *Engine) runtimeRequirements() (min, reason string) {
	have := forcedMacOSVersion
	if have == "" {
		have = sysinfo.MacOSVersion()
	}
	min = e.Lib.Manifest().LlamaMinMacOS
	if min == "" {
		min = defaultMinMacOS
	}
	return min, unsupportedMessage(have, min)
}

type Engine struct {
	Lib *library.Library

	inUse    chan struct{} // one answer or translation chunk at a time
	mu       sync.Mutex
	cmd      *exec.Cmd
	exited   <-chan struct{}
	port     int
	model    string
	vision   bool
	nctx     int // tokens the running model can hold: a request and its answer
	lastUsed time.Time
	loading  string
	lastErr  string

	loadStart time.Time
	loadBytes int64
	loadRate  float64 // bytes a second, measured on the last load
}

type Model struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Params    string `json:"params"`
	MinRAMGB  int    `json:"minRamGB"`
	Vision    bool   `json:"vision"`
	Size      int64  `json:"size"`
	Fits      bool   `json:"fits"`
	Weights   string `json:"-"`
	MMProj    string `json:"-"`
	Context   int    `json:"context"`
	Installed bool   `json:"installed"`
}

func NewEngine(lib *library.Library) *Engine {
	e := &Engine{Lib: lib, inUse: make(chan struct{}, 1)}
	go e.idleLoop()
	return e
}

func ramGB() int { return int(sysinfo.MemoryBytes() >> 30) }

// Models lists installed models, best first.
func (e *Engine) Models() []Model {
	ram := ramGB()
	out := []Model{}
	for _, in := range e.Lib.List() {
		if !in.Item.IsAssistant() {
			continue
		}
		m := Model{ID: in.ID, Title: in.Item.Title, Params: in.Item.Model.Params, MinRAMGB: in.Item.Model.MinRAMGB,
			Vision: in.Item.Model.Vision, Size: in.Size, Context: in.Item.Model.Context, Installed: true}
		m.Fits = ram == 0 || m.MinRAMGB <= ram
		for _, f := range in.Files {
			switch f.Role {
			case "mmproj":
				m.MMProj = e.Lib.Path(f.Path)
			default:
				// For split GGUFs, llama-server opens the other numbered
				// shards alongside the first, regardless of inventory order.
				if path := e.Lib.Path(f.Path); m.Weights == "" || path < m.Weights {
					m.Weights = path
				}
			}
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Fits != out[j].Fits {
			return out[i].Fits
		}
		return out[i].MinRAMGB > out[j].MinRAMGB
	})
	return out
}

// DefaultModel picks the user's choice, else the largest model that fits in memory.
func (e *Engine) DefaultModel() string {
	models := e.Models()
	want := e.Lib.Settings().Model
	for _, m := range models {
		if m.ID == want {
			return m.ID
		}
	}
	if len(models) > 0 {
		return models[0].ID
	}
	return ""
}

type Status struct {
	Running bool   `json:"running"`
	Model   string `json:"model"`
	Loading string `json:"loading,omitempty"`
	// While loading: when it began, how much is read, and how fast the last
	// load went (0 before any), for estimating how long it will take.
	LoadingSince time.Time `json:"loadingSince,omitempty"`
	LoadingBytes int64     `json:"loadingBytes,omitempty"`
	LoadRate     float64   `json:"loadRate,omitempty"`
	Error        string    `json:"error,omitempty"`
	Models       []Model   `json:"models"`
	Default      string    `json:"default"`
	RAMGB        int       `json:"ramGB"`
	Vision       bool      `json:"vision"`
	Platform     string    `json:"platform"`
	MinMacOS     string    `json:"minMacOS"`
	// Unsupported is set when this Mac can't run the AI runtime.
	Unsupported string `json:"unsupported,omitempty"`
}

func (e *Engine) Status() Status {
	e.mu.Lock()
	st := Status{Running: e.cmd != nil, Model: e.model, Loading: e.loading, Error: e.lastErr, Vision: e.vision, LoadRate: e.loadRate}
	if e.loading != "" {
		st.LoadingSince, st.LoadingBytes = e.loadStart, e.loadBytes
	}
	e.mu.Unlock()
	st.Models = e.Models()
	st.Default = e.DefaultModel()
	st.RAMGB = ramGB()
	st.Platform = library.Platform()
	st.MinMacOS, st.Unsupported = e.runtimeRequirements()
	return st
}

func (e *Engine) binary() string {
	return filepath.Join(e.Lib.RuntimeDir(), "llama", "llama-server")
}

// Hold the model through inference. Switching models stops the old server.
func (e *Engine) acquire(ctx context.Context, emit func(Event)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case e.inUse <- struct{}{}:
		return nil
	default:
		emit(Event{Type: "status", Text: "Waiting for the local model…"})
	}
	select {
	case e.inUse <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Engine) release() {
	e.Touch()
	<-e.inUse
}

// Allow room for the passage models and the rest of Ark on smaller Macs.
func modelContext(m Model, ram int) int {
	ctxSize := m.Context
	if ctxSize == 0 {
		ctxSize = 16384
	}
	if ram > 0 && ram < 16 {
		ctxSize = min(ctxSize, 8192)
	} else if m.ID == readerModel && ram == 16 {
		ctxSize = min(ctxSize, 16384)
	}
	return ctxSize
}

// ensure starts llama-server with the given model. The caller holds inUse.
func (e *Engine) ensure(ctx context.Context, choice ModelChoice, emit func(Event)) (string, bool, error) {
	modelID := choice.Model
	if msg := e.Unsupported(); msg != "" {
		return "", false, errors.New(msg)
	}
	if modelID == "" {
		modelID = e.DefaultModel()
	}
	if modelID == "" {
		return "", false, errors.New("add a model under Assistant models in Get Content to use Ask")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastUsed = time.Now()
	if e.cmd != nil && e.model == modelID {
		return fmt.Sprintf("http://127.0.0.1:%d", e.port), e.vision, nil
	}
	models := e.Models()
	var m *Model
	for _, x := range models {
		if x.ID == modelID {
			x := x
			m = &x
		}
	}
	if m == nil || m.Weights == "" {
		return "", false, fmt.Errorf("model %s is not installed", modelID)
	}
	if _, err := os.Stat(e.binary()); err != nil {
		return "", false, errors.New("the llama.cpp server is not installed yet")
	}
	e.stopLocked()
	ctxSize := modelContext(*m, ramGB())
	if !choice.LoadAnyway {
		if warning := CheckMemory(*m, models, ctxSize); warning != nil {
			return "", false, warning
		}
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	port, err := freePort()
	if err != nil {
		return "", false, err
	}
	args := []string{"-m", m.Weights, "--host", "127.0.0.1", "--port", fmt.Sprint(port),
		"--jinja", "-c", fmt.Sprint(ctxSize), "-ngl", "999", "--no-webui"}
	if m.ID == readerModel {
		// Ask and Translate serialize inference. Keep one full context and
		// reserve room to answer after Qwen's private thinking.
		args = append(args, "-np", "1", "-b", "512", "-ub", "128", "--cache-ram", "0",
			"--reasoning", "auto", "--reasoning-format", "deepseek", "--reasoning-budget", "1024")
	} else {
		args = append(args, "--reasoning-budget", fmt.Sprint(thinkingRoom(ctxSize)), "--reasoning-budget-message", thinkingOver)
	}
	if m.MMProj != "" {
		args = append(args, "--mmproj", m.MMProj)
	}
	cmd := exec.Command(e.binary(), args...)
	logPath := e.Lib.Path("logs", "llama.log")
	logf := e.Lib.LogFile("llama.log")
	cmd.Stdout, cmd.Stderr = logf, logf
	e.loading = m.Title
	e.loadStart, e.loadBytes = time.Now(), m.Size
	if err := cmd.Start(); err != nil {
		logf.Close()
		e.loading = ""
		return "", false, err
	}
	e.Lib.TrackChild("llama-server", cmd.Process.Pid)
	exited := make(chan struct{})
	go func() { cmd.Wait(); logf.Close(); close(exited) }()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	// Loading a large model from a USB drive can take a few minutes.
	e.mu.Unlock()
	emit(Event{Type: "status", Text: "Loading the model into memory. This can take a minute or more."})
	err = waitHealthy(ctx, base, exited)
	e.mu.Lock()
	e.loading = ""
	if err != nil {
		cmd.Process.Kill()
		tail := tailFile(logPath, 600)
		e.lastErr = fmt.Sprintf("The model failed to start: %v. %s", err, tail)
		return "", false, errors.New(e.lastErr)
	}
	e.exited = exited
	e.cmd, e.port, e.model, e.vision, e.nctx, e.lastErr = cmd, port, modelID, m.MMProj != "", ctxSize, ""
	if secs := time.Since(e.loadStart).Seconds(); secs > 1 && e.loadBytes > 0 {
		e.loadRate = float64(e.loadBytes) / secs
	}
	go func() {
		<-exited
		e.mu.Lock()
		if e.cmd == cmd {
			e.cmd = nil
		}
		e.mu.Unlock()
	}()
	return base, e.vision, nil
}

func waitHealthy(ctx context.Context, base string, exited chan struct{}) error {
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			return errors.New("llama-server exited")
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
		resp, err := http.Get(base + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
	}
	return errors.New("timed out loading the model")
}

func tailFile(p string, n int) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(b)
}

// contextSize is how many tokens the running model can hold.
func (e *Engine) contextSize() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.nctx == 0 {
		return 8192
	}
	return e.nctx
}

func (e *Engine) Touch() {
	e.mu.Lock()
	e.lastUsed = time.Now()
	e.mu.Unlock()
}

func (e *Engine) idleLoop() {
	for range time.Tick(time.Minute) {
		e.mu.Lock()
		if e.cmd != nil && len(e.inUse) == 0 && time.Since(e.lastUsed) > idleTimeout {
			e.stopLocked() // free the memory for other apps
		}
		e.mu.Unlock()
	}
}

func (e *Engine) stopLocked() {
	if e.cmd != nil && e.cmd.Process != nil {
		// On a switch, measure memory after the old model has exited.
		if e.cmd.Process.Kill() == nil && e.exited != nil {
			select {
			case <-e.exited:
			case <-time.After(time.Second):
			}
		}
	}
	e.cmd, e.exited, e.model = nil, nil, ""
}

func (e *Engine) Stop() {
	e.mu.Lock()
	e.stopLocked()
	e.mu.Unlock()
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
