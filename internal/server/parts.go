package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/findex"
)

func (s *Server) partsPath() string {
	in := s.Lib.Get("parts")
	if in == nil || in.Item == nil || in.Item.Kind != catalog.KindParts || len(in.Files) != 1 {
		return ""
	}
	return s.Lib.Path(in.Files[0].Path)
}

func (s *Server) readParts() ([]byte, error) {
	path := s.partsPath()
	if path == "" {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(path)
}

func (s *Server) apiParts(w http.ResponseWriter, r *http.Request) (any, error) {
	w.Header().Set("Cache-Control", "no-store")
	data, err := s.readParts()
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{"installed": false}, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, errors.New("Parts & materials could not be read")
	}
	return json.RawMessage(data), nil
}

// Index the same installed records the browser displays, including alternate markings.
func (s *Server) indexParts() []findex.Builtin {
	data, err := s.readParts()
	if err != nil {
		return nil
	}
	var parts struct {
		Families []struct {
			ID, Name, Aliases, Features string
			Records                     []struct{ ID, Name, Aliases, Features, Properties, Uses string }
		}
		Jobs []struct {
			Title, Advice string
			Items         []string
		}
	}
	if json.Unmarshal(data, &parts) != nil {
		return nil
	}
	var out []findex.Builtin
	add := func(title, link, snippet, extra string, boost uint8) {
		out = append(out, findex.Builtin{Kind: findex.KindPage, Extra: extra, Boost: boost, Part: true,
			Stored: findex.Stored{Title: title, Link: link, Snippet: snippet, Source: "Parts & materials", Item: "parts", Cat: "practical"}})
	}
	add("Parts & materials", "#/parts", "", "repair measurement sheet identify screws fittings compare dimensions", 0)
	for _, f := range parts.Families {
		add(f.Name, "#/parts?family="+url.QueryEscape(f.ID), f.Features, f.Aliases, 10)
		for _, r := range f.Records {
			snippet := cmp.Or(r.Properties, r.Features, f.Features)
			add(r.Name, "#/parts?id="+url.QueryEscape(r.ID), snippet, f.Name+" "+f.Aliases+" "+r.Aliases+" "+r.Uses, 0)
		}
	}
	for _, j := range parts.Jobs {
		add(j.Title, "#/parts?id="+strings.Join(j.Items, ","), j.Advice, "", 0)
	}
	return out
}
