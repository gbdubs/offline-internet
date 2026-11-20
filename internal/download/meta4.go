package download

import (
	"encoding/xml"
	"io"
	"sort"
	"strings"
)

// Meta4 is the subset of a Metalink (RFC 5854) file we use: size, hash and mirrors.
type Meta4 struct {
	Size   int64
	SHA256 string
	URLs   []string
	// Pieces are SHA-1 hashes of PieceSize-byte blocks, used to repair a file
	// without downloading all of it again.
	Pieces    []string
	PieceSize int64
}

type meta4Doc struct {
	Files []struct {
		Size   int64 `xml:"size"`
		Hashes []struct {
			Type  string `xml:"type,attr"`
			Value string `xml:",chardata"`
		} `xml:"hash"`
		Pieces []struct {
			Length int64    `xml:"length,attr"`
			Type   string   `xml:"type,attr"`
			Hashes []string `xml:"hash"`
		} `xml:"pieces"`
		URLs []struct {
			Priority int    `xml:"priority,attr"`
			Value    string `xml:",chardata"`
		} `xml:"url"`
	} `xml:"file"`
}

func ParseMeta4(r io.Reader) (*Meta4, error) {
	var d meta4Doc
	if err := xml.NewDecoder(r).Decode(&d); err != nil {
		return nil, err
	}
	m := &Meta4{}
	if len(d.Files) == 0 {
		return m, nil
	}
	f := d.Files[0]
	m.Size = f.Size
	for _, h := range f.Hashes {
		if h.Type == "sha-256" {
			m.SHA256 = strings.TrimSpace(h.Value)
		}
	}
	for _, p := range f.Pieces {
		if p.Type == "sha-1" && p.Length > 0 {
			m.PieceSize = p.Length
			for _, h := range p.Hashes {
				m.Pieces = append(m.Pieces, strings.TrimSpace(h))
			}
		}
	}
	urls := f.URLs
	sort.SliceStable(urls, func(i, j int) bool { return urls[i].Priority < urls[j].Priority })
	for _, u := range urls {
		v := strings.TrimSpace(u.Value)
		if strings.HasPrefix(v, "http") {
			m.URLs = append(m.URLs, v)
		}
	}
	return m, nil
}
