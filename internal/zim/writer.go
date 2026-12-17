package zim

import (
	"bytes"
	"cmp"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/klauspost/compress/zstd"
)

// Item is one entry to write into a new archive.
type Item struct {
	Path  string // within the C namespace, such as "index" or "style.css"
	Title string // "" uses the path
	Mime  string
	Data  []byte
	Front bool // an article, listed and searched as one
}

// Book describes a new archive.
type Book struct {
	Main     string            // path of the main page
	Metadata map[string]string // Name, Title, Language, Creator, Publisher, Date, Description...
	Items    []Item
}

// Write writes a small archive in the format Kiwix reads (version 6.1, with
// every item in the C namespace), compressed with zstd.
func Write(path string, b Book) error {
	return WriteStream(path, b, nil)
}

// WriteStream also accepts items as they arrive. Only the directory and one
// cluster need to stay in memory, even for a many-gigabyte collection.
func WriteStream(path string, b Book, produce func(add func(Item) error) error) error {
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer func() { f.Close(); os.Remove(tmp) }()

	// Leave room for the header and MIME list, then write clusters directly.
	const prefix = 1024
	if _, err = f.Seek(prefix, io.SeekStart); err != nil {
		return err
	}
	pos := uint64(prefix)
	hash := md5.New()
	dst := io.MultiWriter(f, hash)
	level := zstd.SpeedBestCompression
	if produce != nil {
		level = zstd.SpeedDefault
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(level))
	if err != nil {
		return err
	}
	defer enc.Close()

	type entry struct {
		ns       byte
		path     string
		title    string
		mime     uint16
		redirect string // path in C, for a redirect
		front    bool
		cluster  uint32
		blob     uint32
	}
	mimes := []string{}
	mimeOf := func(m string) uint16 {
		if i := slices.Index(mimes, m); i >= 0 {
			return uint16(i)
		}
		mimes = append(mimes, m)
		return uint16(len(mimes) - 1)
	}
	// Pack content into clusters of about a megabyte.
	var clusters []uint64
	var cur [][]byte
	size := 0
	flush := func(compress bool) error {
		if len(cur) == 0 {
			return nil
		}
		var raw bytes.Buffer
		off := uint32(4 * (len(cur) + 1))
		for _, d := range cur {
			binary.Write(&raw, binary.LittleEndian, off)
			off += uint32(len(d))
		}
		binary.Write(&raw, binary.LittleEndian, off)
		for _, d := range cur {
			raw.Write(d)
		}
		data := raw.Bytes()
		method := byte(1)
		if compress {
			method = 5
			data = enc.EncodeAll(data, nil)
		}
		clusters = append(clusters, pos)
		if _, err := dst.Write([]byte{method}); err != nil {
			return err
		}
		if _, err := dst.Write(data); err != nil {
			return err
		}
		pos += uint64(1 + len(data))
		cur, size = nil, 0
		return nil
	}
	pack := func(e *entry, data []byte) error {
		e.cluster, e.blob = uint32(len(clusters)), uint32(len(cur))
		cur = append(cur, data)
		if size += len(data); size > 1<<20 {
			return flush(true)
		}
		return nil
	}

	var entries []*entry
	seen := map[string]bool{}
	add := func(it Item) error {
		if it.Path == "" || seen[it.Path] {
			return fmt.Errorf("zim: empty or repeated path %q", it.Path)
		}
		seen[it.Path] = true
		e := &entry{ns: 'C', path: it.Path, title: it.Title, mime: mimeOf(it.Mime), front: it.Front}
		entries = append(entries, e)
		return pack(e, it.Data)
	}
	for _, it := range b.Items {
		if err := add(it); err != nil {
			return err
		}
	}
	if produce != nil {
		if err := produce(add); err != nil {
			return err
		}
	}
	if !seen[b.Main] {
		return fmt.Errorf("zim: main page %q is not in the archive", b.Main)
	}
	keys := make([]string, 0, len(b.Metadata))
	for k := range b.Metadata {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		e := &entry{ns: 'M', path: k, mime: mimeOf("text/plain")}
		entries = append(entries, e)
		if err := pack(e, []byte(b.Metadata[k])); err != nil {
			return err
		}
	}
	entries = append(entries, &entry{ns: 'W', path: "mainPage", mime: 0xffff, redirect: b.Main})
	listing := &entry{ns: 'X', path: "listing/titleOrdered/v1", mime: mimeOf("application/octet-stream+zimlisting")}
	entries = append(entries, listing)

	slices.SortFunc(entries, func(a, b *entry) int { return cmp.Or(cmp.Compare(a.ns, b.ns), cmp.Compare(a.path, b.path)) })
	index := map[string]uint32{}
	for i, e := range entries {
		index[string(e.ns)+e.path] = uint32(i)
	}
	titleOf := func(e *entry) string {
		if e.title != "" {
			return e.title
		}
		return e.path
	}
	byTitle := make([]uint32, len(entries))
	for i := range byTitle {
		byTitle[i] = uint32(i)
	}
	slices.SortStableFunc(byTitle, func(a, b uint32) int {
		x, y := entries[a], entries[b]
		return cmp.Or(cmp.Compare(x.ns, y.ns), cmp.Compare(titleOf(x), titleOf(y)))
	})
	var front bytes.Buffer
	for _, i := range byTitle {
		if entries[i].front {
			binary.Write(&front, binary.LittleEndian, i)
		}
	}

	// Keep the title listing directly readable, as in Kiwix archives.
	if err := flush(true); err != nil {
		return err
	}
	listing.cluster = uint32(len(clusters))
	cur = [][]byte{front.Bytes()}
	if err := flush(false); err != nil {
		return err
	}

	le := binary.LittleEndian
	h := make([]byte, prefix)
	mimePos := 80
	at := mimePos
	for _, m := range mimes {
		if at+len(m)+2 > prefix {
			return errors.New("zim: MIME list too long")
		}
		copy(h[at:], m)
		at += len(m) + 1
	}
	var out bytes.Buffer
	direntPos := make([]uint64, len(entries))
	for i, e := range entries {
		direntPos[i] = pos + uint64(out.Len())
		binary.Write(&out, le, e.mime)
		out.WriteByte(0) // no parameters
		out.WriteByte(e.ns)
		binary.Write(&out, le, uint32(0)) // revision
		if e.mime == 0xffff {
			target, ok := index["C"+e.redirect]
			if !ok {
				return errors.New("zim: redirect to a missing page")
			}
			binary.Write(&out, le, target)
		} else {
			binary.Write(&out, le, e.cluster)
			binary.Write(&out, le, e.blob)
		}
		out.WriteString(e.path + "\x00")
		if e.title != e.path {
			out.WriteString(e.title)
		}
		out.WriteByte(0)
	}
	pathPtrPos := pos + uint64(out.Len())
	for _, p := range direntPos {
		binary.Write(&out, le, p)
	}
	titlePtrPos := pos + uint64(out.Len())
	for _, i := range byTitle {
		binary.Write(&out, le, i)
	}
	clusterPtrPos := pos + uint64(out.Len())
	for _, offset := range clusters {
		binary.Write(&out, le, offset)
	}
	if _, err := dst.Write(out.Bytes()); err != nil {
		return err
	}
	checksumPos := pos + uint64(out.Len())

	le.PutUint32(h[0:], 0x044D495A)
	le.PutUint16(h[4:], 6)
	le.PutUint16(h[6:], 1)
	id := hash.Sum(nil) // the same content gets the same identity
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	copy(h[8:24], id)
	le.PutUint32(h[24:], uint32(len(entries)))
	le.PutUint32(h[28:], uint32(len(clusters)))
	le.PutUint64(h[32:], uint64(pathPtrPos))
	le.PutUint64(h[40:], uint64(titlePtrPos))
	le.PutUint64(h[48:], uint64(clusterPtrPos))
	le.PutUint64(h[56:], uint64(mimePos))
	le.PutUint32(h[64:], index["WmainPage"])
	le.PutUint32(h[68:], 0xffffffff) // no layout page
	le.PutUint64(h[72:], uint64(checksumPos))
	if _, err := f.WriteAt(h, 0); err != nil {
		return err
	}
	hash.Reset()
	if _, err := io.Copy(hash, io.NewSectionReader(f, 0, int64(checksumPos))); err != nil {
		return err
	}
	if _, err := f.Write(hash.Sum(nil)); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
