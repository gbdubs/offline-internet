package catalog

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// KiwixLibraryURL lists every book Kiwix publishes.
const KiwixLibraryURL = "https://library.kiwix.org/catalog/v2/entries?count=-1"

type opdsFeed struct {
	Entries []struct {
		Title    string `xml:"title"`
		Summary  string `xml:"summary"`
		Language string `xml:"language"`
		Name     string `xml:"name"`
		Flavour  string `xml:"flavour"`
		Category string `xml:"category"`
		Tags     string `xml:"tags"`
		Articles int64  `xml:"articleCount"`
		Updated  string `xml:"updated"`
		Links    []struct {
			Rel    string `xml:"rel,attr"`
			Type   string `xml:"type,attr"`
			Href   string `xml:"href,attr"`
			Length string `xml:"length,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

// ParseOPDS converts a Kiwix OPDS v2 acquisition feed into entries.
func ParseOPDS(r io.Reader) ([]*KiwixEntry, error) {
	var f opdsFeed
	if err := xml.NewDecoder(r).Decode(&f); err != nil {
		return nil, err
	}
	out := make([]*KiwixEntry, 0, len(f.Entries))
	for _, e := range f.Entries {
		ke := &KiwixEntry{
			Name: e.Name, Flavour: e.Flavour, Title: e.Title, Summary: e.Summary,
			Lang: e.Language, Category: e.Category, Tags: e.Tags, Articles: e.Articles,
		}
		if len(e.Updated) >= 7 {
			ke.Date = e.Updated[:7]
		}
		for _, l := range e.Links {
			if l.Type == "application/x-zim" {
				ke.URL = strings.TrimSuffix(l.Href, ".meta4")
				ke.Size, _ = strconv.ParseInt(l.Length, 10, 64)
			}
		}
		if ke.URL != "" && ke.Name != "" {
			out = append(out, ke)
		}
	}
	return out, nil
}

// FetchKiwixLibrary downloads the live Kiwix catalog.
func FetchKiwixLibrary(ctx context.Context) (*Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", KiwixLibraryURL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("kiwix library: HTTP %d", resp.StatusCode)
	}
	entries, err := ParseOPDS(resp.Body)
	if err != nil {
		return nil, err
	}
	s := &Snapshot{Generated: time.Now().UTC().Format(time.RFC3339), Entries: entries}
	s.index()
	return s, nil
}

func (s *Snapshot) Marshal() ([]byte, error) {
	return json.Marshal(s)
}
