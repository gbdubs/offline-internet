package library

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
)

var zimVersionRE = regexp.MustCompile(`_(\d{4}-\d{2}[a-z]?)\.zim$`)

// NeedsRebuild reports that no usable state file could be read even though
// the library has (or had) one.
func (l *Library) NeedsRebuild() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.needsRebuild
}

// Notice describes anything unusual found when opening the library.
func (l *Library) Notice() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.notice
}

// Reconcile adds content found on disk that the state file doesn't list. It
// never removes entries, so it is safe after any interruption. After a damaged
// state file it rebuilds the whole list from the files themselves.
func (l *Library) Reconcile(cat *catalog.Catalog, snap *catalog.Snapshot) (added int, err error) {
	known := map[string]bool{}
	for _, in := range l.List() {
		for _, f := range in.Files {
			known[f.Path] = true
		}
	}
	stat := func(rel string) (int64, bool) {
		fi, err := os.Stat(l.Path(rel))
		if err != nil || fi.IsDir() {
			return 0, false
		}
		return fi.Size(), true
	}
	var zims []string
	matches, _ := filepath.Glob(l.Path("content", "zim", "*.zim"))
	for _, z := range matches {
		// exFAT keeps macOS metadata in "._" sidecars next to each file.
		if !strings.HasPrefix(filepath.Base(z), "._") {
			zims = append(zims, z)
		}
	}
	claimed := map[string]bool{}
	adopt := func(it *catalog.Item, files []File, version string) error {
		rec := &Installed{ID: it.ID, Item: it, Files: files, Version: version, InstalledAt: time.Now()}
		added++
		return l.Put(rec)
	}
	for _, it := range cat.Items {
		if it.Required || l.Get(it.ID) != nil {
			continue
		}
		var files []File
		version, complete := it.Updated, len(it.Sources) > 0
		for _, s := range it.Sources {
			if s.Unpack != "" { // unpacked into the item's folder; the archive is gone
				dir, _ := filepath.Rel(l.Dir, filepath.Join(l.ContentDir(it.Kind), it.ID))
				if it.Kind == catalog.KindWeb {
					_, hasEntry := stat(filepath.Join(dir, "index.html"))
					// An archive left next to the files means unpacking did not finish.
					if _, err := os.Stat(l.Path(dir, s.Name)); !os.IsNotExist(err) || !hasEntry {
						complete = false
						break
					}
				}
				found := unpackedFiles(l, dir)
				if len(found) == 0 {
					complete = false
					break
				}
				files = append(files, found...)
				continue
			}
			var rel string
			switch {
			case s.Kiwix != "":
				name := s.Kiwix
				if s.Flavour != "" {
					name += "_" + s.Flavour
				}
				re := regexp.MustCompile("^" + regexp.QuoteMeta(name) + `_\d{4}-\d{2}[a-z]?\.zim$`)
				for _, z := range zims {
					if b := filepath.Base(z); re.MatchString(b) && (rel == "" || b > filepath.Base(rel)) {
						rel = filepath.Join("content", "zim", b)
					}
				}
				if m := zimVersionRE.FindStringSubmatch(rel); m != nil {
					version = m[1]
				}
			case s.Bundled != "" || s.Terrain != "" || s.Shelf != "" || s.Moby: // copied from inside Ark.app, such as places sets, or built here
				if r, err := filepath.Rel(l.Dir, filepath.Join(l.ContentDir(it.Kind), s.Name)); err == nil {
					rel = r
				}
			case it.Kind == catalog.KindModel:
				rel = filepath.Join("content", "models", it.ID, s.Name)
			case it.Kind == catalog.KindFile:
				rel = filepath.Join("content", "docs", it.Category, s.Name)
			case it.Kind == catalog.KindApp:
				rel = filepath.Join("content", "apps", s.Name)
			}
			size, ok := int64(0), false
			if rel != "" {
				size, ok = stat(rel)
			}
			if !ok || (s.SHA256 != "" && size != s.Size) {
				complete = false
				break
			}
			files = append(files, File{Path: rel, Size: size, SHA256: s.SHA256, Role: s.Role})
		}
		if !complete {
			continue
		}
		for _, f := range files {
			claimed[f.Path] = true
		}
		if err := adopt(it, files, version); err != nil {
			return added, err
		}
	}
	// Any other archive still works: keep it as an ad-hoc item.
	for _, z := range zims {
		rel := filepath.Join("content", "zim", filepath.Base(z))
		if known[rel] || claimed[rel] {
			continue
		}
		size, ok := stat(rel)
		if !ok {
			continue
		}
		it := adHocForFile(filepath.Base(z), snap)
		version := ""
		if m := zimVersionRE.FindStringSubmatch(rel); m != nil {
			version = m[1]
		}
		if err := adopt(it, []File{{Path: rel, Size: size}}, version); err != nil {
			return added, err
		}
	}
	l.mu.Lock()
	rebuilt := l.needsRebuild
	l.needsRebuild = false
	if rebuilt {
		l.notice = fmt.Sprintf("Ark's list of contents was damaged, so it was rebuilt from the files on this drive (%d items found).", len(l.state.Items))
	}
	l.mu.Unlock()
	if rebuilt {
		return added, l.save()
	}
	return added, nil
}

func adHocForFile(file string, snap *catalog.Snapshot) *catalog.Item {
	stem := zimVersionRE.ReplaceAllString(file, "")
	if snap != nil {
		for _, e := range snap.Entries {
			if zimVersionRE.ReplaceAllString(e.FileName(), "") == stem {
				return catalog.AdHocKiwixItem(e)
			}
		}
	}
	return &catalog.Item{ID: "file:" + stem, Title: strings.ReplaceAll(stem, "_", " "), Category: "extra", Kind: catalog.KindZIM, License: "See archive metadata"}
}

// unpackedFiles lists the files under a folder of the library.
func unpackedFiles(l *Library, rel string) []File {
	var out []File
	filepath.WalkDir(l.Path(rel), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), "._") || strings.HasSuffix(d.Name(), ".tmp") {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			r, _ := filepath.Rel(l.Dir, p)
			out = append(out, File{Path: r, Size: fi.Size()})
		}
		return nil
	})
	return out
}
