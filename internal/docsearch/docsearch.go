// Package docsearch finds standalone documents (PDFs etc.) by title and,
// on macOS, by content via Spotlight.
package docsearch

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
)

type Doc struct {
	ItemID   string `json:"itemId"`
	Title    string `json:"title"`
	Item     string `json:"item"`
	Category string `json:"category"`
	Link     string `json:"link"` // /files/...
	Size     int64  `json:"size"`
	path     string
}

// IsAudio reports whether a document is a recording, which Ark plays in its
// music player rather than opening in the reader.
func IsAudio(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp3", ".m4a", ".aac", ".ogg", ".oga", ".opus", ".wav", ".flac":
		return true
	}
	return false
}

// List returns all installed documents.
func List(lib *library.Library) []Doc {
	var out []Doc
	for _, in := range lib.List() {
		if in.Item == nil {
			continue
		}
		if in.Item.Kind == catalog.KindWeb {
			rel := filepath.Join("content", "web", in.ID, "index.html")
			for _, f := range in.Files {
				if f.Path == rel {
					out = append(out, Doc{
						ItemID: in.ID, Item: in.Item.Title, Category: in.Item.Category, Size: in.Size,
						Title: in.Item.Title, Link: "/files/web/" + in.ID + "/", path: lib.Path(rel),
					})
					break
				}
			}
			continue
		}
		if in.Item.Kind != catalog.KindFile {
			continue
		}
		for _, f := range in.Files {
			name := filepath.Base(f.Path)
			out = append(out, Doc{
				ItemID: in.ID, Item: in.Item.Title, Category: in.Item.Category, Size: f.Size,
				Title: strings.TrimSuffix(name, filepath.Ext(name)),
				Link:  "/files/" + filepath.ToSlash(strings.TrimPrefix(f.Path, "content/")),
				path:  lib.Path(f.Path),
			})
		}
	}
	return out
}

// Search matches query words against titles, then asks Spotlight for content matches.
func Search(ctx context.Context, lib *library.Library, q string, limit int) []Doc {
	docs := List(lib)
	if len(docs) == 0 || strings.TrimSpace(q) == "" {
		return nil
	}
	words := strings.Fields(strings.ToLower(q))
	var out []Doc
	seen := map[string]bool{}
	for _, d := range docs {
		hay := strings.ToLower(d.Title + " " + d.Item + " " + d.Category)
		all := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				all = false
				break
			}
		}
		if all {
			out = append(out, d)
			seen[d.path] = true
		}
	}
	if runtime.GOOS == "darwin" && len(out) < limit {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		dir := lib.ContentDir(catalog.KindFile)
		res, err := exec.CommandContext(ctx, "mdfind", "-onlyin", dir, q).Output()
		if err == nil {
			byPath := map[string]Doc{}
			for _, d := range docs {
				byPath[d.path] = d
			}
			for _, p := range strings.Split(strings.TrimSpace(string(res)), "\n") {
				if d, ok := byPath[p]; ok && !seen[p] {
					out = append(out, d)
					seen[p] = true
				}
			}
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
