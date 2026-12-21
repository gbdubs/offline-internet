// Package download fetches large files robustly over unreliable networks:
// parallel ranged chunks spread across mirrors, resumable after crashes or
// network loss, with SHA-256 verification.
package download

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ChunkSize = 8 << 20
	workers   = 6
)

var Client = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConnsPerHost:   workers,
		ResponseHeaderTimeout: 45 * time.Second,
		TLSHandshakeTimeout:   20 * time.Second,
	},
}

const UserAgent = "Ark-offline-library/0.1 (+https://github.com/gbdubs/offline-internet)"

// Totals counts everything the downloader has moved since Ark started.
type Totals struct {
	NetBytes, WrittenBytes, VerifiedBytes int64
	VerifyNanos                           int64
}

var totals struct{ net, written, verified, verifyNanos atomic.Int64 }

// ReadTotals returns the running counters used for speed measurements.
func ReadTotals() Totals {
	return Totals{totals.net.Load(), totals.written.Load(), totals.verified.Load(), totals.verifyNanos.Load()}
}

// CountNet wraps r so what is read from it counts as received from the
// network. Downloads that do not go through Fetch use it so the Download
// Manager's speeds include them.
func CountNet(r io.Reader) io.Reader { return netReader{r: r} }

// CountWritten records bytes such a download wrote to the drive.
func CountWritten(n int64) { totals.written.Add(n) }

type netReader struct {
	r    io.Reader
	read func(int)
}

func (c netReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	totals.net.Add(int64(n))
	if n > 0 && c.read != nil {
		c.read(n)
	}
	return n, err
}

type Progress struct {
	Done, Total int64
	Phase       string // "downloading", "copying" or "verifying"
}

type Request struct {
	CacheOnly bool     // return ErrCacheMiss instead of falling back to the network
	URLs      []string // mirrors in preference order
	Dest      string   // final path
	Size      int64    // expected size; 0 = discover
	Version   string   // revision of an unpinned resource at a stable URL
	SHA256    string   // expected hash (hex); empty = skip verification
	Pieces    []string // optional SHA-1 of each PieceSize block, for targeted repair
	PieceSize int64
	Progress  func(Progress)
}

var errStalled = errors.New("connection stalled")

type partState struct {
	URL   string `json:"url"`
	Size  int64  `json:"size"`
	Chunk int64  `json:"chunk"`
	Done  []byte `json:"done"` // bitset of completed chunks
}

func (s *partState) isDone(i int) bool { return s.Done[i/8]&(1<<(i%8)) != 0 }
func (s *partState) setDone(i int)     { s.Done[i/8] |= 1 << (i % 8) }

// Fetch downloads req to req.Dest. It is safe to call again after an error
// or cancellation; completed chunks are kept.
func Fetch(ctx context.Context, req Request) (sha string, err error) {
	if len(req.URLs) == 0 {
		return "", errors.New("no download URL")
	}
	if fi, err := os.Stat(req.Dest); err == nil && (req.Size == 0 || fi.Size() == req.Size) {
		if req.SHA256 == "" {
			return "", nil // already present
		}
		if sum, err := hashFile(ctx, req.Dest, req.Progress); err != nil {
			return "", err
		} else if strings.EqualFold(sum, req.SHA256) {
			return sum, nil // already present and intact
		}
		if err := os.Rename(req.Dest, req.Dest+".part"); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(filepath.Dir(req.Dest), 0o755); err != nil {
		return "", err
	}
	cache := cachePath(req.URLs[len(req.URLs)-1], req.Version, req.SHA256)
	if restore(ctx, cache, req) {
		os.Remove(req.Dest + ".part")
		os.Remove(req.Dest + ".part.json")
		return strings.ToLower(req.SHA256), nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if req.CacheOnly {
		return "", ErrCacheMiss
	}
	// With a known size, assume range support (true for Kiwix mirrors and
	// Hugging Face) and skip probing: a hung mirror would stall the probe.
	// A single source is probed so a server without range support still works.
	size, ranges := req.Size, req.Size > 0
	if size <= 0 || len(req.URLs) == 1 {
		n, r, err := probeAny(ctx, req.URLs)
		if err != nil {
			return "", err
		}
		ranges = r
		if n > 0 {
			size = n
		}
	}
	part := req.Dest + ".part"
	if size > 0 && ranges {
		err = fetchChunked(ctx, req, size, part)
	} else {
		err = fetchStream(ctx, req, part)
	}
	if err != nil {
		return "", err
	}
	// Only hash when there is something to compare against: hashing a
	// 100 GB archive on a slow USB stick takes a long time.
	var sum string
	for round := 0; req.SHA256 != ""; round++ {
		if sum, err = hashFile(ctx, part, req.Progress); err != nil {
			return "", err
		}
		if strings.EqualFold(sum, req.SHA256) {
			break
		}
		// Damaged pieces can be fetched again instead of the whole archive.
		if round >= 2 || size <= 0 || !ranges {
			break
		}
		bad, err := markBadChunks(ctx, req, part, size)
		if err != nil || bad == 0 {
			break
		}
		if err = fetchChunked(ctx, req, size, part); err != nil {
			return "", err
		}
	}
	if req.SHA256 != "" && !strings.EqualFold(sum, req.SHA256) {
		os.Remove(part)
		os.Remove(part + ".json")
		return "", fmt.Errorf("checksum mismatch for %s (got %s, want %s); the partial file was discarded, try again", filepath.Base(req.Dest), sum[:12], req.SHA256[:12])
	}
	if err := os.Rename(part, req.Dest); err != nil {
		return "", err
	}
	os.Remove(part + ".json")
	remember(ctx, cache, req)
	return sum, nil
}

func newReq(ctx context.Context, method, url string) *http.Request {
	r, _ := http.NewRequestWithContext(ctx, method, url, nil)
	r.Header.Set("User-Agent", UserAgent)
	return r
}

// probeAny probes all mirrors at once and uses the first answer.
func probeAny(ctx context.Context, urls []string) (int64, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	type res struct {
		size   int64
		ranges bool
		err    error
	}
	ch := make(chan res, len(urls))
	for _, u := range urls {
		go func(u string) {
			n, r, err := probe(ctx, u)
			ch <- res{n, r, err}
		}(u)
	}
	var lastErr error
	for range urls {
		r := <-ch
		if r.err == nil {
			return r.size, r.ranges, nil
		}
		lastErr = r.err
	}
	return 0, false, lastErr
}

// probe returns the content length and whether byte ranges are supported.
func probe(ctx context.Context, url string) (int64, bool, error) {
	r := newReq(ctx, "GET", url)
	r.Header.Set("Range", "bytes=0-0")
	resp, err := Client.Do(r)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	switch resp.StatusCode {
	case http.StatusPartialContent:
		cr := resp.Header.Get("Content-Range") // bytes 0-0/12345
		if i := strings.LastIndex(cr, "/"); i >= 0 {
			n, err := strconv.ParseInt(cr[i+1:], 10, 64)
			if err == nil {
				return n, true, nil
			}
		}
		return 0, false, nil
	case http.StatusOK:
		return resp.ContentLength, false, nil
	default:
		return 0, false, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
}

type mirror struct {
	url    string
	speed  float64 // EWMA bytes/sec; 0 = untested
	active int
	fails  int
	dead   bool
}

func fetchChunked(ctx context.Context, req Request, size int64, part string) error {
	statePath := part + ".json"
	nChunks := int((size + ChunkSize - 1) / ChunkSize)
	st := &partState{}
	if b, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(b, st)
	}
	if st.Size != size || st.Chunk != ChunkSize || len(st.Done) != (nChunks+7)/8 {
		st = &partState{URL: req.URLs[0], Size: size, Chunk: ChunkSize, Done: make([]byte, (nChunks+7)/8)}
	}
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		return err
	}

	return downloadChunks(ctx, req, f, statePath, st)
}

type chunkFile interface {
	io.WriterAt
	Sync() error
}

func downloadChunks(ctx context.Context, req Request, f chunkFile, statePath string, st *partState) error {
	size := st.Size
	nChunks := int((size + ChunkSize - 1) / ChunkSize)
	var done atomic.Int64
	todo := make(chan int, nChunks)
	for i := 0; i < nChunks; i++ {
		if st.isDone(i) {
			done.Add(chunkLen(i, size))
		} else {
			todo <- i
		}
	}
	remaining := int64(len(todo))
	if remaining == 0 {
		return nil
	}

	var mu sync.Mutex
	mirrors := make([]*mirror, len(req.URLs))
	for i, u := range req.URLs {
		mirrors[i] = &mirror{url: u}
	}
	// pick chooses the mirror with the best expected throughput, skipping
	// `not` (used when racing a slow chunk on a second mirror).
	pick := func(not *mirror) *mirror { // caller holds mu
		var best *mirror
		bestScore := -1.0
		for _, m := range mirrors {
			if m.dead || (m == not && len(mirrors) > 1) {
				continue
			}
			s := m.speed
			if s == 0 {
				s = 1e12 // try untested mirrors first
			}
			s /= float64(m.active + 1)
			if s > bestScore {
				best, bestScore = m, s
			}
		}
		if best != nil {
			best.active++
		}
		return best
	}
	// Data is flushed before the record of it, so a power cut can't leave a
	// chunk marked done that never reached the disk.
	saved := done.Load()
	saveState := func() error {
		mu.Lock()
		n := done.Load()
		if n == saved {
			mu.Unlock()
			return nil
		}
		snapshot := append([]byte(nil), st.Done...)
		mu.Unlock()
		if err := f.Sync(); err != nil {
			return err
		}
		b, _ := json.Marshal(&partState{URL: st.URL, Size: st.Size, Chunk: st.Chunk, Done: snapshot})
		tmp := statePath + ".tmp"
		if os.WriteFile(tmp, b, 0o644) == nil && os.Rename(tmp, statePath) == nil {
			saved = n
		}
		return nil
	}

	type flight struct {
		started time.Time
		mirror  *mirror
		cancels []context.CancelFunc
		active  int
	}
	inflight := map[int]*flight{}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var left atomic.Int64
	left.Store(remaining)
	errCh := make(chan error, workers)
	// Serialize whole chunks without holding the scheduler lock across I/O.
	writing := make(chan struct{}, 1)
	writeChunk := func(i int, data []byte) bool {
		select {
		case <-ctx.Done():
			return false
		case writing <- struct{}{}:
		}
		defer func() { <-writing }()
		if ctx.Err() != nil {
			return false
		}
		if _, err := f.WriteAt(data, int64(i)*ChunkSize); err != nil {
			errCh <- err
			cancel()
			return false
		}
		totals.written.Add(int64(len(data)))
		mu.Lock()
		st.setDone(i)
		done.Add(int64(len(data)))
		mu.Unlock()
		return true
	}

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Reuse at most one chunk per worker. Finish the network request
			// before writing, so slow storage never trips a mirror timeout.
			var buf []byte
			for {
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				var i int
				var m *mirror
				select {
				case i = <-todo:
					m = pick(nil)
				default:
					// Race a slow request only while it is still on the network.
					i = -1
					for ci, fl := range inflight {
						if len(fl.cancels) != 1 || time.Since(fl.started) <= 4*time.Second {
							continue
						}
						if i < 0 || fl.started.Before(inflight[i].started) {
							i = ci
						}
					}
					if i >= 0 {
						m = pick(inflight[i].mirror)
					}
					if m == nil {
						mu.Unlock()
						select {
						case <-ctx.Done():
							return
						case <-time.After(time.Second):
							continue
						}
					}
				}
				if m == nil {
					mu.Unlock()
					errCh <- errors.New("all download mirrors failed; check your connection and try again")
					cancel()
					return
				}
				cctx, ccancel := context.WithCancel(ctx)
				fl := inflight[i]
				if fl == nil {
					fl = &flight{started: time.Now(), mirror: m}
					inflight[i] = fl
				}
				fl.cancels = append(fl.cancels, ccancel)
				fl.active++
				mu.Unlock()

				n := chunkLen(i, size)
				if int64(cap(buf)) < n {
					buf = make([]byte, n)
				}
				start := time.Now()
				err := fetchChunk(cctx, m.url, i, buf[:n])
				ccancel()
				mu.Lock()
				m.active--
				fl.active--
				if inflight[i] != fl {
					mu.Unlock() // the other racer won
					continue
				}
				if err != nil {
					if ctx.Err() != nil {
						mu.Unlock()
						return
					}
					m.fails++
					if m.fails >= 8 {
						m.dead = true
					}
					if m.speed == 0 {
						m.speed = 1 // no longer "untested": stop preferring it
					}
					m.speed /= 2
					if fl.active == 0 {
						delete(inflight, i)
						todo <- i
					}
					fails := m.fails
					mu.Unlock()
					time.Sleep(time.Duration(min(fails, 5)) * time.Second)
					continue
				}
				m.fails = 0
				sp := float64(n) / max(time.Since(start).Seconds(), 0.001)
				if m.speed == 0 {
					m.speed = sp
				} else {
					m.speed = 0.7*m.speed + 0.3*sp
				}
				delete(inflight, i)
				for _, c := range fl.cancels {
					c()
				}
				mu.Unlock()

				if !writeChunk(i, buf[:n]) {
					return
				}
				if left.Add(-1) == 0 {
					cancel()
					return
				}
			}
		}()
	}

	// A full sync can take minutes on a USB stick. Serialize checkpoints
	// off the progress loop and join the final one before closing the file.
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	synced := make(chan error, 1)
	go func() {
		for {
			select {
			case <-finished:
				synced <- saveState()
				return
			case <-time.After(10 * time.Second):
				_ = saveState() // retry a failed sync at the next checkpoint
			}
		}
	}()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	report := func() {
		if req.Progress != nil {
			req.Progress(Progress{Done: done.Load(), Total: size, Phase: "downloading"})
		}
	}
	for {
		select {
		case err := <-synced:
			report()
			if err != nil || left.Load() == 0 {
				return err
			}
			select {
			case err := <-errCh:
				return err
			default:
			}
			return context.Canceled
		case <-ticker.C:
			report()
		}
	}
}

// markBadChunks checks the partial file against its piece hashes and clears
// the chunks that need fetching again.
func markBadChunks(ctx context.Context, req Request, part string, size int64) (int, error) {
	if len(req.Pieces) == 0 || req.PieceSize <= 0 {
		return 0, nil
	}
	f, err := os.Open(part)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	nChunks := int((size + ChunkSize - 1) / ChunkSize)
	st := &partState{URL: req.URLs[0], Size: size, Chunk: ChunkSize, Done: make([]byte, (nChunks+7)/8)}
	for i := 0; i < nChunks; i++ {
		st.setDone(i)
	}
	buf := make([]byte, req.PieceSize)
	bad := 0
	for i, want := range req.Pieces {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		off := int64(i) * req.PieceSize
		n, err := f.ReadAt(buf, off)
		if err != nil && err != io.EOF {
			return 0, err
		}
		sum := sha1.Sum(buf[:n])
		if strings.EqualFold(hex.EncodeToString(sum[:]), want) {
			continue
		}
		bad++
		for c := int(off / ChunkSize); c <= int((off+int64(max(n, 1))-1)/ChunkSize) && c < nChunks; c++ {
			st.Done[c/8] &^= 1 << (c % 8)
		}
	}
	b, _ := json.Marshal(st)
	return bad, os.WriteFile(part+".json", b, 0o644)
}

func chunkLen(i int, size int64) int64 {
	start := int64(i) * ChunkSize
	return min(ChunkSize, size-start)
}

func fetchChunk(ctx context.Context, url string, i int, buf []byte) error {
	start := int64(i) * ChunkSize
	end := start + int64(len(buf)) - 1
	// A stalled connection should not hold a chunk forever: abort if no
	// bytes arrive for 30 seconds.
	cctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	watchdog := time.AfterFunc(45*time.Second, func() { cancel(errStalled) })
	defer watchdog.Stop()
	r := newReq(cctx, "GET", url)
	r.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	resp, err := Client.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("range not honoured: HTTP %d", resp.StatusCode)
	}
	if cr := resp.Header.Get("Content-Range"); !strings.HasPrefix(cr, fmt.Sprintf("bytes %d-%d/", start, end)) {
		return fmt.Errorf("unexpected Content-Range %q", cr)
	}
	for len(buf) > 0 {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			totals.net.Add(int64(n))
			buf = buf[n:]
			watchdog.Reset(30 * time.Second)
		}
		if err != nil && len(buf) > 0 {
			if context.Cause(cctx) == errStalled {
				return errStalled
			}
			if err == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return err
		}
	}
	return nil
}

// fetchStream is the fallback for servers without range support.
func fetchStream(ctx context.Context, req Request, part string) error {
	var lastErr error
	for _, u := range req.URLs {
		resp, err := Client.Do(newReq(ctx, "GET", u))
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			lastErr = fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
			continue
		}
		f, err := os.Create(part)
		if err != nil {
			resp.Body.Close()
			return err
		}
		total := resp.ContentLength
		pw := &progressWriter{w: f, total: total, cb: req.Progress}
		_, err = io.Copy(pw, resp.Body)
		resp.Body.Close()
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

type progressWriter struct {
	w     io.Writer
	n     int64
	total int64
	last  time.Time
	cb    func(Progress)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	totals.net.Add(int64(n))
	totals.written.Add(int64(n))
	p.n += int64(n)
	if p.cb != nil && time.Since(p.last) > 500*time.Millisecond {
		p.last = time.Now()
		p.cb(Progress{Done: p.n, Total: p.total, Phase: "downloading"})
	}
	return n, err
}

func hashFile(ctx context.Context, path string, cb func(Progress)) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, _ := f.Stat()
	h := sha256.New()
	buf := make([]byte, 4<<20)
	var n int64
	last := time.Time{}
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		began := time.Now()
		k, err := f.Read(buf)
		h.Write(buf[:k])
		totals.verified.Add(int64(k))
		totals.verifyNanos.Add(int64(time.Since(began)))
		n += int64(k)
		if cb != nil && time.Since(last) > 500*time.Millisecond {
			last = time.Now()
			cb(Progress{Done: n, Total: fi.Size(), Phase: "verifying"})
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashFile computes the SHA-256 of a file.
func HashFile(ctx context.Context, path string, cb func(Progress)) (string, error) {
	return hashFile(ctx, path, cb)
}

// GetSmall fetches a small resource (catalog pages, metadata) into memory.
func GetSmall(ctx context.Context, url string) ([]byte, error) {
	return GetWithin(ctx, url, 60*time.Second, 64<<20)
}

// GetWithin fetches a resource into memory, giving up after timeout and
// refusing more than limit bytes.
func GetWithin(ctx context.Context, url string, timeout time.Duration, limit int64) ([]byte, error) {
	return GetWithProgress(ctx, url, timeout, limit, nil)
}

// GetWithProgress counts incoming bytes when read is supplied. Metadata
// fetched with GetWithin stays out of the download manager's network rate.
func GetWithProgress(ctx context.Context, url string, timeout time.Duration, limit int64, read func(n int, total int64)) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := Client.Do(newReq(ctx, "GET", url))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	var body io.Reader = resp.Body
	if read != nil {
		body = netReader{r: body, read: func(n int) { read(n, resp.ContentLength) }}
	}
	b, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = fmt.Errorf("%s: more than %d bytes", url, limit)
	}
	return b, err
}
