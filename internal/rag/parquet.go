package rag

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress/zstd"
)

// A passage index is published as a Parquet file, the common format for
// shared datasets, with one row for each passage. Ark turns a downloaded
// file into its own format, which it can search without loading.

// CodeBytes is the length of a published code. Published indexes all use
// 768-bit codes.
const CodeBytes = 96

// Row is one passage of a published index.
type Row struct {
	Article  string          `parquet:"article,dict"` // path within the archive
	Position uint16          `parquet:"position"`     // which passage of the article
	TextHash uint64          `parquet:"text_hash"`    // PassageHash of its headings and text
	Code     [CodeBytes]byte `parquet:"code"`         // signs of its embedding, bit i of byte i/8 for value i
}

// metaKey is the Parquet file metadata key holding the index's Meta as JSON.
const metaKey = "ark.passages"

// Each calls fn with every passage of the book in order.
func (b *BookIndex) rows(fn func(doc string, position int, hash uint64, code []uint64) error) error {
	for _, x := range b.parts {
		for i := 0; i < x.Meta.Passages; i++ {
			rec := x.recs[i*recSize:]
			err := fn(x.docs[binary.LittleEndian.Uint32(rec)], int(binary.LittleEndian.Uint16(rec[4:])), binary.LittleEndian.Uint64(rec[6:]), x.codes[i*x.words:(i+1)*x.words])
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// Export writes a finished book index as a Parquet file.
func Export(b *BookIndex, path string) error {
	meta := b.Manifest.Meta
	if meta.Bits != CodeBytes*8 {
		return fmt.Errorf("only %d-bit indexes are published, not %d", CodeBytes*8, meta.Bits)
	}
	if !b.Manifest.Complete {
		return errors.New("the index is not finished")
	}
	f, err := os.Create(path + ".part")
	if err != nil {
		return err
	}
	head, _ := json.Marshal(meta)
	w := parquet.NewGenericWriter[Row](f, parquet.Compression(&zstd.Codec{}), parquet.KeyValueMetadata(metaKey, string(head)), parquet.MaxRowsPerRowGroup(100000))
	buf := make([]Row, 0, 4096)
	flush := func() error {
		_, err := w.Write(buf)
		buf = buf[:0]
		return err
	}
	err = b.rows(func(doc string, position int, hash uint64, code []uint64) error {
		r := Row{Article: doc, Position: uint16(position), TextHash: hash}
		for i, v := range code {
			binary.LittleEndian.PutUint64(r.Code[8*i:], v)
		}
		buf = append(buf, r)
		if len(buf) == cap(buf) {
			return flush()
		}
		return nil
	})
	if err == nil {
		err = flush()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path + ".part")
		return err
	}
	return os.Rename(path+".part", path)
}

// PublishedMeta reads the description of the index a Parquet file holds.
func PublishedMeta(path string) (Meta, error) {
	var m Meta
	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return m, err
	}
	pf, err := parquet.OpenFile(f, st.Size())
	if err != nil {
		return m, err
	}
	v, ok := pf.Lookup(metaKey)
	if !ok {
		return m, errors.New("not a published passage index")
	}
	return m, json.Unmarshal([]byte(v), &m)
}

// Import turns a published Parquet file into the index of a book in dir,
// replacing any index the book had. Want is what the index must have been
// built from and with; a file made for anything else is refused.
func Import(path, dir, book string, want Meta) error {
	want.Schema = StoreSchema
	if want.Split.Target == 0 {
		want.Split = DefaultSplit
	}
	got, err := PublishedMeta(path)
	if err != nil {
		return err
	}
	if !same(got, want) {
		return fmt.Errorf("the index was made for %s with %s, not for %s with %s", got.Archive, got.Model, want.Archive, want.Model)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	RemoveBook(dir, book)
	r := parquet.NewGenericReader[Row](f)
	defer r.Close()
	man := Manifest{Meta: want}
	const partPassages = 500000
	var w *Writer
	last, started := "", false
	finish := func() error {
		if w == nil || w.Passages() == 0 {
			return nil
		}
		if err := w.Close(); err != nil {
			return err
		}
		man.Parts++
		man.Passages += w.Passages()
		man.Docs += w.docCount()
		w = nil
		return nil
	}
	rows := make([]Row, 4096)
	code := make([]uint64, CodeBytes/8)
	for {
		n, rerr := r.Read(rows)
		for _, row := range rows[:n] {
			if w != nil && w.Passages() >= partPassages && row.Article != last {
				if err := finish(); err != nil {
					return err
				}
			}
			if w == nil {
				if w, err = NewWriter(partPath(dir, book, man.Parts), want); err != nil {
					return err
				}
				started = false
			}
			if !started || row.Article != last {
				w.AddDoc(row.Article)
				last, started = row.Article, true
			}
			for i := range code {
				code[i] = binary.LittleEndian.Uint64(row.Code[8*i:])
			}
			w.AddCode(int(row.Position), row.TextHash, code)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			RemoveBook(dir, book)
			return rerr
		}
	}
	if err := finish(); err != nil {
		return err
	}
	man.Complete = true
	return writeManifest(dir, book, man)
}
