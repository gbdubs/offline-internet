package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/llm"
)

func (s *Server) apiTranslate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
		From string `json:"from"`
		To   string `json:"to"`
		PDF  string `json:"pdf"`
		Page int    `json:"page"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	err := decode(r, &req)
	passage := strings.TrimSpace(req.Text) != "" && req.PDF == "" && req.Page == 0
	document := req.Text == "" && req.PDF != "" && req.Page > 0
	if err != nil || !(passage || document) {
		writeJSON(w, 400, map[string]string{"error": "Choose a passage of text or a PDF page to translate."})
		return
	}
	emit := modelStream(w)
	ctx := r.Context()
	if document {
		emit(llm.Event{Type: "status", Text: "Reading the PDF page…"})
		text, err := s.translationPage(ctx, req.PDF, req.Page)
		if err != nil {
			emit(llm.Event{Type: "error", Text: err.Error()})
			return
		}
		req.Text = text
	}
	done := s.track("assistant", "Translating text", "")
	defer done()
	if err := s.LLM.Translate(ctx, req.Text, req.From, req.To, emit); err != nil && ctx.Err() == nil {
		emit(llm.Event{Type: "error", Text: err.Error()})
	}
}

func (s *Server) translationPage(ctx context.Context, link string, page int) (string, error) {
	u, err := url.ParseRequestURI(link)
	if err == nil && !u.IsAbs() && u.Host == "" && path.Clean(u.Path) == u.Path && strings.EqualFold(path.Ext(u.Path), ".pdf") {
		switch {
		case strings.HasPrefix(u.Path, "/files/docs/"), strings.HasPrefix(u.Path, "/files/apps/"):
			return s.PDF.Page(ctx, s.filePath(u.EscapedPath()), nil, page)
		case strings.HasPrefix(u.EscapedPath(), kiwix.Root+"/content/"):
			body, _, err := s.Kiwix.OpenContent(ctx, u.EscapedPath())
			if err != nil {
				return "", errors.New("could not open this archived PDF")
			}
			defer body.Close()
			return s.PDF.Page(ctx, "", http.MaxBytesReader(nil, body, 512<<20), page)
		}
	}
	return "", errors.New("choose a PDF from the library")
}
