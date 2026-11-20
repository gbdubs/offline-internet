package rag

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

// Helper runs llama-server with one small model, an embedder or a reranker,
// starting it when first needed and stopping it after a while unused.
type Helper struct {
	Name    string                     // for logs and child tracking: "embed", "rerank"
	Binary  func() string              // llama-server
	Weights func() string              // path of the model file, "" if not installed
	Args    []string                   // beyond the model, host and port
	Log     func() io.WriteCloser      // where the server's output goes; may be nil
	Track   func(name string, pid int) // told the process id; may be nil
	Idle    time.Duration              // stop after this long unused (default 10 minutes)

	start    sync.Mutex // serialises starts
	mu       sync.Mutex
	cmd      *exec.Cmd
	base     string
	model    string
	lastUsed time.Time
	client   http.Client
}

// ErrNoModel means the helper's model has not been added to the library.
var ErrNoModel = errors.New("the model is not installed")

// Model is the path of the helper's model file, "" if it is not installed.
func (h *Helper) Model() string {
	if h == nil || h.Weights == nil {
		return ""
	}
	return h.Weights()
}

// Available reports whether the helper could run.
func (h *Helper) Available() bool {
	if h.Model() == "" {
		return false
	}
	_, err := os.Stat(h.Binary())
	return err == nil
}

// Ensure starts the server if needed and returns its base URL.
func (h *Helper) Ensure(ctx context.Context) (string, error) {
	model := h.Model()
	if model == "" {
		return "", ErrNoModel
	}
	h.start.Lock()
	defer h.start.Unlock()
	h.mu.Lock()
	h.lastUsed = time.Now()
	if h.cmd != nil && h.model == model {
		base := h.base
		h.mu.Unlock()
		return base, nil
	}
	h.stopLocked()
	h.mu.Unlock()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	args := append([]string{"-m", model, "--host", "127.0.0.1", "--port", fmt.Sprint(port), "-ngl", "999", "--no-webui"}, h.Args...)
	cmd := exec.Command(h.Binary(), args...)
	var logw io.WriteCloser
	if h.Log != nil {
		logw = h.Log()
		cmd.Stdout, cmd.Stderr = logw, logw
	}
	if err := cmd.Start(); err != nil {
		if logw != nil {
			logw.Close()
		}
		return "", err
	}
	if h.Track != nil {
		h.Track("llama-"+h.Name, cmd.Process.Pid)
	}
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		if logw != nil {
			logw.Close()
		}
		close(exited)
		h.mu.Lock()
		if h.cmd == cmd {
			h.cmd = nil
		}
		h.mu.Unlock()
	}()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	if err := waitHealthy(ctx, base, exited); err != nil {
		cmd.Process.Kill()
		return "", fmt.Errorf("the %s model failed to start: %w", h.Name, err)
	}
	h.mu.Lock()
	first := h.cmd == nil && h.base == ""
	h.cmd, h.base, h.model, h.lastUsed = cmd, base, model, time.Now()
	h.mu.Unlock()
	if first {
		go h.idleLoop()
	}
	return base, nil
}

func waitHealthy(ctx context.Context, base string, exited chan struct{}) error {
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			return errors.New("llama-server exited")
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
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

func (h *Helper) idleLoop() {
	for range time.Tick(time.Minute) {
		idle := h.Idle
		if idle == 0 {
			idle = 10 * time.Minute
		}
		h.mu.Lock()
		if h.cmd != nil && time.Since(h.lastUsed) > idle {
			h.stopLocked() // free the memory for other apps
		}
		h.mu.Unlock()
	}
}

func (h *Helper) stopLocked() {
	if h.cmd != nil && h.cmd.Process != nil {
		h.cmd.Process.Kill()
	}
	h.cmd, h.model = nil, ""
}

// Stop ends the server, if it is running.
func (h *Helper) Stop() {
	h.mu.Lock()
	h.stopLocked()
	h.mu.Unlock()
}

// errTooLong is llama-server refusing an input longer than its context.
var errTooLong = errors.New("input too long for the model")

func (h *Helper) post(ctx context.Context, path string, in, out any) error {
	base, err := h.Ensure(ctx)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(in)
	req, _ := http.NewRequestWithContext(ctx, "POST", base+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	h.mu.Lock()
	h.lastUsed = time.Now()
	h.mu.Unlock()
	if resp.StatusCode == http.StatusBadRequest {
		return errTooLong
	}
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("%s: %s: %s", h.Name, resp.Status, b)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// shorten cuts text to about three fifths, on a rune boundary.
func shorten(s string) string {
	n := len(s) * 3 / 5
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// Rerank scores how well each document answers the query; higher is better.
// Documents too long for the model are scored on their beginnings.
func (h *Helper) Rerank(ctx context.Context, query string, docs []string) ([]float64, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	for len(query) > 600 { // a question, not an essay
		query = shorten(query)
	}
	var out struct {
		Results []struct {
			Index int     `json:"index"`
			Score float64 `json:"relevance_score"`
		} `json:"results"`
	}
	err := h.post(ctx, "/v1/rerank", map[string]any{"query": query, "documents": docs}, &out)
	if errors.Is(err, errTooLong) {
		scores := make([]float64, len(docs))
		for i, d := range docs {
			for {
				one, err := h.rerankOne(ctx, query, d)
				if err == nil {
					scores[i] = one
					break
				}
				if !errors.Is(err, errTooLong) || len(d) < 200 {
					return nil, err
				}
				d = shorten(d)
			}
		}
		return scores, nil
	}
	if err != nil {
		return nil, err
	}
	scores := make([]float64, len(docs))
	for _, r := range out.Results {
		if r.Index >= 0 && r.Index < len(scores) {
			scores[r.Index] = r.Score
		}
	}
	return scores, nil
}

func (h *Helper) rerankOne(ctx context.Context, query, doc string) (float64, error) {
	var out struct {
		Results []struct {
			Score float64 `json:"relevance_score"`
		} `json:"results"`
	}
	if err := h.post(ctx, "/v1/rerank", map[string]any{"query": query, "documents": []string{doc}}, &out); err != nil {
		return 0, err
	}
	if len(out.Results) == 0 {
		return 0, errors.New("rerank: empty reply")
	}
	return out.Results[0].Score, nil
}

// EmbedArgs are llama-server's settings for embedding passages: sixteen
// requests decoded together (measured as the fastest, with 8 close behind),
// 1,024 tokens each, and no busy-waiting between batches, which costs
// nothing in speed and saves more than a processor core.
var EmbedArgs = []string{"--embedding", "-c", "16384", "-b", "4096", "-ub", "4096", "-np", "16", "--poll", "0"}

// Embed turns texts into unit vectors. Texts too long for the model are
// embedded from their beginnings.
func (h *Helper) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	// Vectors come back as base64 of their bytes, a fifth the size of
	// decimal numbers and far quicker to write and to read.
	var out struct {
		Data []struct {
			Index     int    `json:"index"`
			Embedding string `json:"embedding"`
		} `json:"data"`
	}
	err := h.post(ctx, "/v1/embeddings", map[string]any{"input": texts, "encoding_format": "base64"}, &out)
	if errors.Is(err, errTooLong) {
		if len(texts) == 1 {
			if len(texts[0]) < 50 {
				return nil, err
			}
			return h.Embed(ctx, []string{shorten(texts[0])})
		}
		vecs := make([][]float32, 0, len(texts))
		for _, t := range texts {
			v, err := h.Embed(ctx, []string{t})
			if err != nil {
				return nil, err
			}
			vecs = append(vecs, v[0])
		}
		return vecs, nil
	}
	if err != nil {
		return nil, err
	}
	vecs := make([][]float32, len(texts))
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= len(vecs) {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(d.Embedding)
		if err != nil || len(raw)%4 != 0 {
			return nil, errors.New("embed: unreadable vector in reply")
		}
		v := make([]float32, len(raw)/4)
		for i := range v {
			v[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
		}
		vecs[d.Index] = v
	}
	for _, v := range vecs {
		if v == nil {
			return nil, errors.New("embed: missing vector in reply")
		}
	}
	return vecs, nil
}

// Pool is several copies of the embedding model, used in turn. One copy
// leaves a fast graphics processor idle about a third of the time, while it
// prepares each batch and writes out the answers; a second fills the gaps.
type Pool struct {
	helpers []*Helper
	active  atomic.Int32
	next    atomic.Uint64
}

// NewPool makes a pool of up to n copies; mk makes the i-th. Only the first
// is used until SetActive says otherwise, and none starts before it is used.
func NewPool(n int, mk func(i int) *Helper) *Pool {
	p := &Pool{}
	for i := 0; i < max(n, 1); i++ {
		p.helpers = append(p.helpers, mk(i))
	}
	p.active.Store(1)
	return p
}

// SetActive chooses how many copies share the work, stopping the rest.
func (p *Pool) SetActive(n int) {
	n = min(max(n, 1), len(p.helpers))
	p.active.Store(int32(n))
	for _, h := range p.helpers[n:] {
		h.Stop()
	}
}

// Active is how many copies share the work, and Size how many there could be.
func (p *Pool) Active() int { return int(p.active.Load()) }
func (p *Pool) Size() int   { return len(p.helpers) }

func (p *Pool) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return p.helpers[int(p.next.Add(1))%p.Active()].Embed(ctx, texts)
}

// Available and Model describe the model, the same in every copy.
func (p *Pool) Available() bool { return p.helpers[0].Available() }
func (p *Pool) Model() string   { return p.helpers[0].Model() }

// Stop ends every copy.
func (p *Pool) Stop() {
	for _, h := range p.helpers {
		h.Stop()
	}
}
