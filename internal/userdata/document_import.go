package userdata

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// IncomingDocument has a path relative to a selection in Finder. A nil
// Open represents a directory, including one that was dropped empty.
type IncomingDocument struct {
	Path string
	Open func() (io.ReadCloser, error)
}

// AddDocuments copies one selection. Never merge a dropped folder into an
// existing folder. Only descend into directories created for this batch.
// The next scan discovers these items just as it would after a Finder copy.
func (s *Store) AddDocuments(folder string, entries []IncomingDocument) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return 0, err
	}
	defer d.Close()
	base, err := d.folder(folder)
	if err != nil {
		return 0, err
	}
	for _, entry := range entries {
		for _, name := range strings.Split(entry.Path, "/") {
			if !usableName(name) {
				return 0, errors.New("choose files with valid names, or copy them in Finder")
			}
		}
		if strings.Count(filepath.Join(base, entry.Path), "/") > 64 {
			return 0, errors.New("too many nested folders")
		}
	}
	s.mapsLoaded = false
	dirs := map[string]string{".": base}
	var makeDir func(string) (string, error)
	makeDir = func(path string) (string, error) {
		if to, ok := dirs[path]; ok {
			return to, nil
		}
		parent, err := makeDir(filepath.Dir(path))
		if err != nil {
			return "", err
		}
		to, err := d.copyDestination(parent, filepath.Base(path), true)
		if err != nil {
			return "", err
		}
		if err := d.Mkdir(to, 0700); err != nil {
			return "", err
		}
		dirs[path] = to
		return to, nil
	}
	for i, entry := range entries {
		if entry.Open == nil {
			_, err = makeDir(entry.Path)
		} else {
			var parent string
			if parent, err = makeDir(filepath.Dir(entry.Path)); err == nil {
				err = d.copyIncoming(parent, entry)
			}
		}
		if err != nil {
			return i, fmt.Errorf("copied %d items before stopping at %s: %w", i, entry.Path, err)
		}
	}
	return len(entries), nil
}

func (d *documents) copyDestination(parent, name string, dir bool) (string, error) {
	stem, ext := name, ""
	if !dir {
		stem, ext = documentName(name)
		if ext == "file" {
			ext = filepath.Ext(name)
			stem = strings.TrimSuffix(name, ext)
		}
	}
	for n := 2; n <= 10001; n++ {
		path := filepath.Join(parent, name)
		if _, err := d.Lstat(path); os.IsNotExist(err) {
			return path, nil
		} else if err != nil {
			return "", err
		}
		name = fmt.Sprintf("%s %d%s", cut(stem, 200), n, ext)
	}
	return "", errors.New("too many copies")
}

func (d *documents) copyIncoming(parent string, entry IncomingDocument) error {
	to, err := d.copyDestination(parent, filepath.Base(entry.Path), false)
	if err != nil {
		return err
	}
	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := d.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, src)
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		d.Remove(to)
	}
	return err
}
