// Package zim reads the parts of ZIM archives that Ark's search index needs.
// It only ever opens archives read-only, and every offset read from a file is
// checked, because archives can be damaged or still be on a drive that was
// unplugged a moment ago.
package zim

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

const magic = 0x044D495A

const (
	mimeRedirect = 0xffff
	mimeDeleted1 = 0xfffe
	mimeDeleted2 = 0xfffd

	maxString  = 4096
	maxCluster = 1 << 30
)

// ErrCorrupt reports data that can't be a valid archive.
var ErrCorrupt = errors.New("archive data is damaged")

// Archive is an open ZIM file. It is safe for concurrent use.
type Archive struct {
	f     *os.File
	Path  string
	Size  int64
	Count uint32 // entries
	// Clusters is the number of data clusters.
	Clusters uint32
	Mimes    []string
	main     uint32

	urlPtr, clusterPtr, checksum int64

	mu    sync.Mutex
	cache map[uint32][]byte
	order []uint32
}

// Entry is one directory entry. Redirect is set instead of Cluster and Blob
// when IsRedirect is true.
type Entry struct {
	Index      uint32
	Mime       string
	Namespace  byte
	URL, Title string
	IsRedirect bool
	Redirect   uint32
	Cluster    uint32
	Blob       uint32
}

// Name is the title people should see: the stored title, or one derived from
// the path when the archive leaves it blank.
func (e *Entry) Name() string {
	if t := strings.TrimSpace(e.Title); t != "" && t != "null" {
		return t
	}
	return NameFromURL(e.URL)
}

// NameFromURL turns a path into a readable title.
func NameFromURL(u string) string {
	base := strings.TrimRight(u, "/")
	base = path.Base(base)
	if d, err := url.PathUnescape(base); err == nil {
		base = d
	}
	base = strings.ReplaceAll(base, "_", " ")
	if i := strings.LastIndexByte(base, '.'); i > 0 && len(base)-i <= 6 && isFileExt(base[i+1:]) {
		base = base[:i]
		if !strings.Contains(base, " ") { // file names like field-manual-3.pdf
			base = strings.ReplaceAll(base, "-", " ")
		}
	}
	return strings.TrimSpace(base)
}

func isFileExt(x string) bool {
	switch strings.ToLower(x) {
	case "pdf", "html", "htm", "epub", "txt", "doc", "docx":
		return true
	}
	return false
}

// Open reads an archive's header and MIME table.
func Open(p string) (*Archive, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	a := &Archive{f: f, Path: p, cache: map[uint32][]byte{}}
	if err := a.load(); err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", path.Base(p), err)
	}
	return a, nil
}

func (a *Archive) load() error {
	fi, err := a.f.Stat()
	if err != nil {
		return err
	}
	a.Size = fi.Size()
	var h [80]byte
	if _, err := a.f.ReadAt(h[:], 0); err != nil {
		return err
	}
	le := binary.LittleEndian
	if le.Uint32(h[:]) != magic {
		return ErrCorrupt
	}
	a.Count, a.Clusters = le.Uint32(h[24:]), le.Uint32(h[28:])
	a.urlPtr = int64(le.Uint64(h[32:]))
	a.clusterPtr = int64(le.Uint64(h[48:]))
	mimePos := int64(le.Uint64(h[56:]))
	a.main = le.Uint32(h[64:])
	a.checksum = int64(le.Uint64(h[72:]))
	bad := func(pos, n int64) bool { return pos < 80 || n < 0 || pos+n > a.Size }
	if bad(a.urlPtr, int64(a.Count)*8) || bad(a.clusterPtr, int64(a.Clusters)*8) || bad(mimePos, 1) || bad(a.checksum, 0) {
		return ErrCorrupt
	}
	r := bufio.NewReader(io.NewSectionReader(a.f, mimePos, min(a.urlPtr-mimePos, 1<<20)))
	for len(a.Mimes) < 65000 {
		s, err := r.ReadString(0)
		if err != nil {
			return ErrCorrupt
		}
		if s = s[:len(s)-1]; s == "" {
			break
		}
		a.Mimes = append(a.Mimes, s)
	}
	return nil
}

// Close releases the file.
func (a *Archive) Close() error { return a.f.Close() }

func (a *Archive) direntOffset(i uint32) (int64, error) {
	if i >= a.Count {
		return 0, ErrCorrupt
	}
	var b [8]byte
	if _, err := a.f.ReadAt(b[:], a.urlPtr+int64(i)*8); err != nil {
		return 0, err
	}
	off := int64(binary.LittleEndian.Uint64(b[:]))
	if off < 80 || off >= a.Size {
		return 0, ErrCorrupt
	}
	return off, nil
}

// Entry reads one directory entry by index.
func (a *Archive) Entry(i uint32) (*Entry, error) {
	off, err := a.direntOffset(i)
	if err != nil {
		return nil, err
	}
	var buf [512]byte
	n, err := a.f.ReadAt(buf[:], off)
	if n == 0 && err != nil {
		return nil, err
	}
	e := &Entry{Index: i}
	if used := a.parse(buf[:n], e); used > 0 {
		return e, nil
	}
	r := bufio.NewReaderSize(io.NewSectionReader(a.f, off, min(a.Size-off, 2*maxString+64)), 8192)
	if _, err := a.read(r, e); err != nil {
		return nil, err
	}
	return e, nil
}

// parse decodes an entry that lies wholly inside b, returning 0 if it doesn't.
func (a *Archive) parse(b []byte, e *Entry) int {
	if len(b) < 8 {
		return 0
	}
	le := binary.LittleEndian
	m := le.Uint16(b)
	params := int(b[2])
	e.Namespace = b[3]
	p := 8
	switch m {
	case mimeRedirect:
		if len(b) < 12 {
			return 0
		}
		e.IsRedirect, e.Redirect = true, le.Uint32(b[8:])
		p = 12
	case mimeDeleted1, mimeDeleted2:
	default:
		if len(b) < 16 {
			return 0
		}
		e.Cluster, e.Blob = le.Uint32(b[8:]), le.Uint32(b[12:])
		p = 16
		if int(m) < len(a.Mimes) {
			e.Mime = a.Mimes[m]
		}
	}
	i := bytes.IndexByte(b[p:], 0)
	if i < 0 {
		return 0
	}
	e.URL = string(b[p : p+i])
	p += i + 1
	i = bytes.IndexByte(b[p:], 0)
	if i < 0 {
		return 0
	}
	e.Title = string(b[p : p+i])
	p += i + 1 + params
	if p > len(b) {
		return 0
	}
	return p
}

func (a *Archive) read(r *bufio.Reader, e *Entry) (int, error) {
	const window = 2*maxString + 64
	b, err := r.Peek(window)
	if err != nil && err != io.EOF && !errors.Is(err, bufio.ErrBufferFull) {
		return 0, err
	}
	n := a.parse(b, e)
	if n == 0 {
		return 0, ErrCorrupt
	}
	_, err = r.Discard(n)
	return n, err
}

// Scan calls fn for every entry in index order, reading sequentially so that
// even archives with many millions of entries take seconds. A false return
// stops the scan.
func (a *Archive) Scan(fn func(*Entry) bool) error {
	if a.Count == 0 {
		return nil
	}
	ptrs := bufio.NewReaderSize(io.NewSectionReader(a.f, a.urlPtr, int64(a.Count)*8), 1<<20)
	var r *bufio.Reader
	var pos int64 = -1
	var scratch [8]byte
	for i := uint32(0); i < a.Count; i++ {
		if _, err := io.ReadFull(ptrs, scratch[:]); err != nil {
			return err
		}
		off := int64(binary.LittleEndian.Uint64(scratch[:]))
		if off < 80 || off >= a.Size {
			return ErrCorrupt
		}
		switch {
		case r != nil && off >= pos && off-pos < 1<<20:
			if _, err := r.Discard(int(off - pos)); err != nil {
				return err
			}
		default:
			r = bufio.NewReaderSize(io.NewSectionReader(a.f, off, a.Size-off), 1<<20)
		}
		pos = off
		e := Entry{Index: i}
		n, err := a.read(r, &e)
		if err != nil {
			return fmt.Errorf("entry %d: %w", i, err)
		}
		pos += int64(n)
		if !fn(&e) {
			return nil
		}
	}
	return nil
}

// ScanPrefix calls fn for each entry whose URL starts with prefix, in order.
func (a *Archive) ScanPrefix(ns byte, prefix string, fn func(*Entry) bool) error {
	want := string(ns) + prefix
	lo, hi := uint32(0), a.Count
	for lo < hi {
		mid := lo + (hi-lo)/2
		e, err := a.Entry(mid)
		if err != nil {
			return err
		}
		if string(e.Namespace)+e.URL < want {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	for i := lo; i < a.Count; i++ {
		e, err := a.Entry(i)
		if err != nil {
			return err
		}
		if e.Namespace != ns || !strings.HasPrefix(e.URL, prefix) || !fn(e) {
			return nil
		}
	}
	return nil
}

// Find returns the entry with the exact namespace and URL, using the sorted
// URL table.
func (a *Archive) Find(ns byte, u string) (*Entry, error) {
	want := string(ns) + u
	lo, hi := uint32(0), a.Count
	for lo < hi {
		mid := lo + (hi-lo)/2
		e, err := a.Entry(mid)
		if err != nil {
			return nil, err
		}
		got := string(e.Namespace) + e.URL
		switch {
		case got == want:
			return e, nil
		case got < want:
			lo = mid + 1
		default:
			hi = mid
		}
	}
	return nil, os.ErrNotExist
}

// Resolve follows redirects to the entry holding content.
func (a *Archive) Resolve(e *Entry) (*Entry, error) {
	for hop := 0; e.IsRedirect; hop++ {
		if hop > 8 {
			return nil, ErrCorrupt
		}
		var err error
		if e, err = a.Entry(e.Redirect); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// Content returns an entry's bytes, following redirects.
func (a *Archive) Content(e *Entry) ([]byte, error) {
	e, err := a.Resolve(e)
	if err != nil {
		return nil, err
	}
	if e.Mime == "" {
		return nil, os.ErrNotExist
	}
	c, err := a.Cluster(e.Cluster)
	if err != nil {
		return nil, err
	}
	return Blob(c, e.Blob)
}

// FrontArticles returns the indexes of the pages an archive presents as its
// articles, or nil if it has no usable list.
func (a *Archive) FrontArticles() []uint32 {
	e, err := a.Find('X', "listing/titleOrdered/v1")
	if err != nil {
		return nil
	}
	b, err := a.Content(e)
	if err != nil || len(b)%4 != 0 {
		return nil
	}
	out := make([]uint32, 0, len(b)/4)
	for i := 0; i+4 <= len(b); i += 4 {
		v := binary.LittleEndian.Uint32(b[i:])
		if v < a.Count {
			out = append(out, v)
		}
	}
	return out
}

// Metadata returns an M/ value, or "" if absent.
func (a *Archive) Metadata(name string) string {
	e, err := a.Find('M', name)
	if err != nil {
		return ""
	}
	b, err := a.Content(e)
	if err != nil {
		return ""
	}
	return string(b)
}

// Cluster is a decompressed cluster.
type Cluster struct {
	data []byte
	wide bool
}

var zstdDec, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(maxCluster))

// RawCluster reads the compressed bytes of cluster i.
func (a *Archive) RawCluster(i uint32) ([]byte, error) {
	if i >= a.Clusters {
		return nil, ErrCorrupt
	}
	var b [16]byte
	n := 16
	if i == a.Clusters-1 {
		n = 8
	}
	if _, err := a.f.ReadAt(b[:n], a.clusterPtr+int64(i)*8); err != nil {
		return nil, err
	}
	start := int64(binary.LittleEndian.Uint64(b[:]))
	end := a.checksum
	if n == 16 {
		end = int64(binary.LittleEndian.Uint64(b[8:]))
	}
	if start < 80 || end <= start || end > a.Size || end-start > maxCluster {
		return nil, ErrCorrupt
	}
	raw := make([]byte, end-start)
	if _, err := a.f.ReadAt(raw, start); err != nil {
		return nil, err
	}
	return raw, nil
}

// DecodeCluster decompresses bytes from RawCluster.
func DecodeCluster(raw []byte) (*Cluster, error) {
	if len(raw) < 1 {
		return nil, ErrCorrupt
	}
	info := raw[0]
	c := &Cluster{wide: info&0x10 != 0}
	body := raw[1:]
	var err error
	switch info & 0x0f {
	case 0, 1:
		c.data = body
	case 4:
		var r io.Reader
		if r, err = xz.NewReader(bytes.NewReader(body)); err == nil {
			c.data, err = io.ReadAll(io.LimitReader(r, maxCluster))
		}
	case 5:
		c.data, err = zstdDec.DecodeAll(body, nil)
	default:
		err = ErrCorrupt
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return c, nil
}

// Cluster reads and decompresses cluster i, keeping a few recent ones.
func (a *Archive) Cluster(i uint32) (*Cluster, error) {
	a.mu.Lock()
	b, ok := a.cache[i]
	a.mu.Unlock()
	if !ok {
		raw, err := a.RawCluster(i)
		if err != nil {
			return nil, err
		}
		c, err := DecodeCluster(raw)
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if !c.wide && len(c.data) < 16<<20 {
			a.cache[i] = c.data
			a.order = append(a.order, i)
			if len(a.order) > 8 {
				delete(a.cache, a.order[0])
				a.order = a.order[1:]
			}
		}
		return c, nil
	}
	return &Cluster{data: b}, nil
}

// Blobs is the number of blobs in the cluster.
func (c *Cluster) Blobs() int {
	w := 4
	if c.wide {
		w = 8
	}
	if len(c.data) < w {
		return 0
	}
	first := c.offset(0)
	if first < uint64(w) || first > uint64(len(c.data)) {
		return 0
	}
	return int(first)/w - 1
}

func (c *Cluster) offset(i int) uint64 {
	if c.wide {
		return binary.LittleEndian.Uint64(c.data[i*8:])
	}
	return uint64(binary.LittleEndian.Uint32(c.data[i*4:]))
}

// Blob returns blob i. The result shares the cluster's memory.
func Blob(c *Cluster, i uint32) ([]byte, error) {
	if int64(i) >= int64(c.Blobs()) {
		return nil, ErrCorrupt
	}
	s, e := c.offset(int(i)), c.offset(int(i)+1)
	if s > e || e > uint64(len(c.data)) {
		return nil, ErrCorrupt
	}
	return c.data[s:e], nil
}
