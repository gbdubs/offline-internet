package rag

import (
	"bufio"
	"container/heap"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math/bits"
	"os"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// A passage index holds, for one archive, a short binary code for each
// passage: the signs of its embedding. Codes are compared by counting
// differing bits, which is fast enough to scan millions of passages a query
// without any further structure. Passage text is not stored; a passage is
// named by its article and its position in that article's Split, and carries
// a hash of its text. The hash lets a newer version of the archive reuse the
// codes of passages that did not change, and lets a search notice that the
// article has changed since it was indexed.
//
// File layout, little endian:
//
//	"ARKRAG1\n"
//	uint32 n, then n bytes of header JSON (Meta)
//	Docs article paths, each a uvarint length and the bytes
//	Passages records of 14 bytes: article number uint32, position uint16, text hash uint64
//	zero bytes up to a multiple of 8
//	Passages codes of Bits/8 bytes
//
// The codes, nearly all of the file, are mapped rather than read, so an
// index larger than free memory still works.

const storeMagic = "ARKRAG1\n"

// StoreSchema changes when the file layout, the splitting or the text given
// to the embedding model changes, so that old indexes are rebuilt.
const StoreSchema = 2

const recSize = 14

// Meta describes a passage index.
type Meta struct {
	Schema   int          `json:"schema"`
	Model    string       `json:"model"` // file name of the embedding model
	Bits     int          `json:"bits"`  // code length; a multiple of 64
	Split    SplitOptions `json:"split"`
	Docs     int          `json:"docs"`
	Passages int          `json:"passages"`
	// The archive the index was built from; it is stale if these differ.
	Archive     string `json:"archive"`
	ArchiveSize int64  `json:"archiveSize"`
}

// Quantize keeps the signs of the first bits values of a vector.
func Quantize(v []float32, nbits int) []uint64 {
	code := make([]uint64, nbits/64)
	for i := 0; i < nbits && i < len(v); i++ {
		if v[i] > 0 {
			code[i/64] |= 1 << (i % 64)
		}
	}
	return code
}

// Writer builds a passage index in memory and writes it out on Close.
type Writer struct {
	path  string
	meta  Meta
	docs  []string
	recs  []byte
	codes []uint64
}

func NewWriter(path string, meta Meta) (*Writer, error) {
	if meta.Bits <= 0 || meta.Bits%64 != 0 {
		return nil, fmt.Errorf("code length %d is not a multiple of 64", meta.Bits)
	}
	meta.Schema = StoreSchema
	return &Writer{path: path, meta: meta}, nil
}

// AddDoc starts a new article; passages added next belong to it.
func (w *Writer) AddDoc(path string) { w.docs = append(w.docs, path) }

// PassageHash identifies a passage's text and headings. Equal hashes mean
// the embedding model would be given the same passage, apart from the
// article's title.
func PassageHash(section, text string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(section))
	h.Write([]byte{'\n'})
	h.Write([]byte(text))
	return h.Sum64()
}

// Add records one passage of the current article from its vector.
func (w *Writer) Add(position int, hash uint64, vec []float32) {
	w.AddCode(position, hash, Quantize(vec, w.meta.Bits))
}

// AddCode records one passage of the current article from a code made
// earlier, for the same text, by the same model.
func (w *Writer) AddCode(position int, hash uint64, code []uint64) {
	var rec [recSize]byte
	binary.LittleEndian.PutUint32(rec[:], uint32(len(w.docs)-1))
	binary.LittleEndian.PutUint16(rec[4:], uint16(min(position, 0xFFFF)))
	binary.LittleEndian.PutUint64(rec[6:], hash)
	w.recs = append(w.recs, rec[:]...)
	w.codes = append(w.codes, code...)
}

func (w *Writer) docCount() int { return len(w.docs) }

// rewind forgets everything added after the first passages passages and
// the first docs documents.
func (w *Writer) rewind(passages, docs int) {
	w.recs = w.recs[:passages*recSize]
	w.codes = w.codes[:passages*w.meta.Bits/64]
	w.docs = w.docs[:docs]
}

// Passages is the number added so far.
func (w *Writer) Passages() int { return len(w.recs) / recSize }

// Close writes the file, replacing any earlier one only once it is complete.
func (w *Writer) Close() error {
	w.meta.Docs, w.meta.Passages = len(w.docs), w.Passages()
	f, err := os.Create(w.path + ".part")
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 1<<20)
	head, _ := json.Marshal(w.meta)
	bw.WriteString(storeMagic)
	binary.Write(bw, binary.LittleEndian, uint32(len(head)))
	bw.Write(head)
	var tmp [binary.MaxVarintLen64]byte
	for _, d := range w.docs {
		bw.Write(tmp[:binary.PutUvarint(tmp[:], uint64(len(d)))])
		bw.WriteString(d)
	}
	bw.Write(w.recs)
	size := len(storeMagic) + 4 + len(head) + len(w.recs)
	for _, d := range w.docs {
		size += binary.PutUvarint(tmp[:], uint64(len(d))) + len(d)
	}
	bw.Write(make([]byte, (8-size%8)%8))
	binary.Write(bw, binary.LittleEndian, w.codes)
	err = bw.Flush()
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(w.path + ".part")
		return err
	}
	return os.Rename(w.path+".part", w.path)
}

// Index is an open passage index.
type Index struct {
	Meta   Meta
	docs   []string
	recs   []byte
	codes  []uint64
	words  int    // uint64s a code
	mapped []byte // the whole file, when it could be mapped
}

// Close releases the index. It must not be searched afterwards.
func (x *Index) Close() {
	if x.mapped != nil {
		syscall.Munmap(x.mapped)
		x.mapped, x.codes = nil, nil
	}
}

// ReadMeta reads only the header of an index file.
func ReadMeta(path string) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()
	m, _, err := readHeader(bufio.NewReader(f))
	return m, err
}

func readHeader(r *bufio.Reader) (Meta, int, error) {
	var m Meta
	magic := make([]byte, len(storeMagic))
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != storeMagic {
		return m, 0, errors.New("not a passage index")
	}
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil || n > 1<<20 {
		return m, 0, errors.New("passage index header is damaged")
	}
	head := make([]byte, n)
	if _, err := io.ReadFull(r, head); err != nil {
		return m, 0, err
	}
	if err := json.Unmarshal(head, &m); err != nil {
		return m, 0, err
	}
	if m.Schema != StoreSchema || m.Bits <= 0 || m.Bits%64 != 0 {
		return m, 0, fmt.Errorf("passage index has schema %d, want %d", m.Schema, StoreSchema)
	}
	return m, len(storeMagic) + 4 + int(n), nil
}

// OpenIndex loads an index file.
func OpenIndex(path string) (*Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	m, at, err := readHeader(r)
	if err != nil {
		return nil, err
	}
	x := &Index{Meta: m, words: m.Bits / 64, docs: make([]string, m.Docs)}
	for i := range x.docs {
		n, err := binary.ReadUvarint(r)
		if err != nil || n > 1<<16 {
			return nil, errors.New("passage index is damaged")
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		x.docs[i] = string(b)
		at += uvarintLen(n) + int(n)
	}
	x.recs = make([]byte, recSize*m.Passages)
	if _, err := io.ReadFull(r, x.recs); err != nil {
		return nil, err
	}
	at += len(x.recs)
	at += (8 - at%8) % 8
	need := 8 * x.words * m.Passages
	st, err := f.Stat()
	if err != nil || st.Size() < int64(at+need) {
		return nil, errors.New("passage index is cut short")
	}
	if need == 0 {
		return x, nil
	}
	if b, err := syscall.Mmap(int(f.Fd()), 0, at+need, syscall.PROT_READ, syscall.MAP_SHARED); err == nil && littleEndian {
		x.mapped = b
		x.codes = unsafe.Slice((*uint64)(unsafe.Pointer(&b[at])), x.words*m.Passages)
		return x, nil
	}
	x.codes = make([]uint64, x.words*m.Passages)
	if _, err := f.Seek(int64(at), io.SeekStart); err != nil {
		return nil, err
	}
	if err := binary.Read(bufio.NewReaderSize(f, 1<<20), binary.LittleEndian, x.codes); err != nil {
		return nil, err
	}
	return x, nil
}

// littleEndian is whether this computer stores numbers as the file does.
var littleEndian = func() bool {
	v := uint16(1)
	return *(*byte)(unsafe.Pointer(&v)) == 1
}()

func uvarintLen(n uint64) int {
	var tmp [binary.MaxVarintLen64]byte
	return binary.PutUvarint(tmp[:], n)
}

// Each calls fn with the text hash and code of every passage. The code must
// not be kept after the index is closed.
func (x *Index) Each(fn func(hash uint64, code []uint64)) {
	for i := 0; i < x.Meta.Passages; i++ {
		fn(binary.LittleEndian.Uint64(x.recs[i*recSize+6:]), x.codes[i*x.words:(i+1)*x.words])
	}
}

// Match is a passage found by Search.
type Match struct {
	Doc      string // article path within the archive
	Position int    // which passage of the article's Split
	Hash     uint64 // of the passage's text when it was indexed
	Score    float32
}

type scored struct {
	i     int32
	score float32
}
type worst []scored // min-heap on score

func (h worst) Len() int           { return len(h) }
func (h worst) Less(a, b int) bool { return h[a].score < h[b].score }
func (h worst) Swap(a, b int)      { h[a], h[b] = h[b], h[a] }
func (h *worst) Push(x any)        { *h = append(*h, x.(scored)) }
func (h *worst) Pop() any          { o := *h; x := o[len(o)-1]; *h = o[:len(o)-1]; return x }

// Search returns the k passages whose codes are nearest the query vector,
// best first. The scan compares bits; the best few thousand are then scored
// against the query's actual values, which recovers most of what the codes
// lose.
func (x *Index) Search(q []float32, k int) []Match {
	n := x.Meta.Passages
	if n == 0 || k <= 0 {
		return nil
	}
	qc := Quantize(q, x.Meta.Bits)
	keep := min(n, max(4*k, 400))
	workers := max(1, min(runtime.NumCPU(), n/50000+1))
	tops := make([]worst, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			lo, hi := n*w/workers, n*(w+1)/workers
			top := make(worst, 0, keep+1)
			floor := float32(-1 << 30)
			for i := lo; i < hi; i++ {
				c := x.codes[i*x.words : (i+1)*x.words]
				d := 0
				for j, v := range c {
					d += bits.OnesCount64(v ^ qc[j])
				}
				s := float32(-d)
				if len(top) < keep {
					heap.Push(&top, scored{int32(i), s})
					if len(top) == keep {
						floor = top[0].score
					}
				} else if s > floor {
					top[0] = scored{int32(i), s}
					heap.Fix(&top, 0)
					floor = top[0].score
				}
			}
			tops[w] = top
		}(w)
	}
	wg.Wait()
	var all worst
	for _, t := range tops {
		all = append(all, t...)
	}
	// Rescore: the query's own values against each code's signs.
	for a := range all {
		c := x.codes[int(all[a].i)*x.words:]
		var s float32
		for i := 0; i < x.Meta.Bits && i < len(q); i++ {
			if c[i/64]>>(i%64)&1 == 1 {
				s += q[i]
			} else {
				s -= q[i]
			}
		}
		all[a].score = s
	}
	heap.Init(&all)
	for len(all) > k {
		heap.Pop(&all)
	}
	out := make([]Match, len(all))
	for i := len(all) - 1; i >= 0; i-- {
		m := heap.Pop(&all).(scored)
		rec := x.recs[int(m.i)*recSize:]
		out[i] = Match{Doc: x.docs[binary.LittleEndian.Uint32(rec)], Position: int(binary.LittleEndian.Uint16(rec[4:])), Hash: binary.LittleEndian.Uint64(rec[6:]), Score: m.score}
	}
	return out
}
