package zim

import (
	"bytes"
	"cmp"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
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
	type entry struct {
		ns       byte
		path     string
		title    string
		mime     uint16
		redirect string // path in C, for a redirect
		data     []byte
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
	var entries []*entry
	seen := map[string]bool{}
	for _, it := range b.Items {
		if it.Path == "" || seen[it.Path] {
			return fmt.Errorf("zim: empty or repeated path %q", it.Path)
		}
		seen[it.Path] = true
		entries = append(entries, &entry{ns: 'C', path: it.Path, title: it.Title, mime: mimeOf(it.Mime), data: it.Data, front: it.Front})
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
		entries = append(entries, &entry{ns: 'M', path: k, mime: mimeOf("text/plain"), data: []byte(b.Metadata[k])})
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
	listing.data = front.Bytes()

	// Pack content into clusters of about a megabyte.
	var clusters [][]byte
	var cur [][]byte
	size := 0
	flush := func() error {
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
		enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression))
		if err != nil {
			return err
		}
		clusters = append(clusters, append([]byte{5}, enc.EncodeAll(raw.Bytes(), nil)...))
		enc.Close()
		cur, size = nil, 0
		return nil
	}
	for _, e := range entries {
		if e.mime == 0xffff {
			continue
		}
		e.cluster, e.blob = uint32(len(clusters)), uint32(len(cur))
		cur = append(cur, e.data)
		if size += len(e.data); size > 1<<20 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}

	le := binary.LittleEndian
	var out bytes.Buffer
	out.Write(make([]byte, 80))
	mimePos := out.Len()
	for _, m := range mimes {
		out.WriteString(m + "\x00")
	}
	out.WriteByte(0)
	direntPos := make([]uint64, len(entries))
	for i, e := range entries {
		direntPos[i] = uint64(out.Len())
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
	pathPtrPos := out.Len()
	for _, p := range direntPos {
		binary.Write(&out, le, p)
	}
	titlePtrPos := out.Len()
	for _, i := range byTitle {
		binary.Write(&out, le, i)
	}
	clusterPtrPos := out.Len()
	at := uint64(clusterPtrPos + 8*len(clusters))
	for _, c := range clusters {
		binary.Write(&out, le, at)
		at += uint64(len(c))
	}
	for _, c := range clusters {
		out.Write(c)
	}
	checksumPos := out.Len()

	h := out.Bytes()
	le.PutUint32(h[0:], 0x044D495A)
	le.PutUint16(h[4:], 6)
	le.PutUint16(h[6:], 1)
	id := md5.Sum(h[80:]) // the same content gets the same identity
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	copy(h[8:24], id[:])
	le.PutUint32(h[24:], uint32(len(entries)))
	le.PutUint32(h[28:], uint32(len(clusters)))
	le.PutUint64(h[32:], uint64(pathPtrPos))
	le.PutUint64(h[40:], uint64(titlePtrPos))
	le.PutUint64(h[48:], uint64(clusterPtrPos))
	le.PutUint64(h[56:], uint64(mimePos))
	le.PutUint32(h[64:], index["WmainPage"])
	le.PutUint32(h[68:], 0xffffffff) // no layout page
	le.PutUint64(h[72:], uint64(checksumPos))
	sum := md5.Sum(h)
	out.Write(sum[:])

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
