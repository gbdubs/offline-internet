package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/lands"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/places"
	"github.com/gbdubs/offline-internet/internal/regions"
	"github.com/gbdubs/offline-internet/internal/terrain"
	"github.com/gbdubs/offline-internet/internal/zim"
)

func StreetMap(it *catalog.Item) bool {
	return Regional(it) && it.Kind == catalog.KindZIM
}

func Regional(it *catalog.Item) bool {
	if it == nil || it.Category != "maps" || len(it.Sources) != 1 {
		return false
	}
	s := it.Sources[0]
	switch it.Kind {
	case catalog.KindZIM:
		return strings.HasPrefix(s.Kiwix, "maps_")
	case catalog.KindPlaces:
		return s.Bundled != "" && (filepath.Ext(s.Name) == places.Ext || filepath.Ext(s.Name) == lands.Ext)
	case catalog.KindTerrain:
		return s.Terrain != ""
	}
	return false
}

func trimPlaces(src, dest string, f *regions.Filter) error {
	if filepath.Ext(src) == lands.Ext {
		set, err := lands.Open(src)
		if err != nil {
			return err
		}
		return set.WriteSubset(dest, f.Bounds, f.Intersects)
	}
	var pts []places.Point
	title, err := places.Read(src, func(p places.Point) {
		if f.Contains(p.Lat, p.Lon) {
			pts = append(pts, p)
		}
	})
	if err != nil {
		return err
	}
	return places.Write(dest, title, pts)
}

type mapSource struct {
	original  resolved
	path      string
	temporary bool
}

// CachedDetail returns the installed overview whose full source can be
// filtered in place, including on drives too small for the original archive.
func (in *Installer) CachedDetail(it *catalog.Item) *library.Installed {
	if StreetMap(it) && it.MajorOf == "" {
		overview := in.Lib.Get("major-" + it.ID)
		if overview != nil && len(overview.Files) == 1 && overview.MajorStreets && StreetMap(overview.Item) &&
			overview.Item.Sources[0].Kiwix == it.Sources[0].Kiwix && download.CachedFile(overview.MapSourceSHA256) != "" {
			return overview
		}
	}
	return nil
}

func (in *Installer) InstallCachedDetail(ctx context.Context, j *jobs.Job, it *catalog.Item, zones []regions.Zone) error {
	overview := in.CachedDetail(it)
	if overview == nil || len(zones) == 0 || in.Lib.Get(it.ID) != nil {
		return errors.New("cached map or regions unavailable, reopen map choices")
	}
	source := download.CachedFile(overview.MapSourceSHA256)
	j.SetMessage("Checking the cached street map…")
	sum, err := download.HashFile(ctx, source, func(p download.Progress) { j.Update(p.Done, p.Total, p.Phase) })
	if err != nil {
		return err
	}
	if !strings.EqualFold(sum, overview.MapSourceSHA256) {
		return errors.New("cached map failed verification, reconnect a valid cache or download with the cache disconnected")
	}
	name := strings.Replace(filepath.Base(overview.Files[0].Path), "maps_major_", "maps_", 1)
	r := resolved{src: it.Sources[0], version: overview.Version, size: it.Size, sha256: sum,
		dest: filepath.Join(in.Lib.ContentDir(it.Kind), name)}
	j.SetMessage("")
	return in.installSelection(ctx, it, j, zones, &mapSource{original: r, path: source})
}

// InstallMapPair downloads one source for two independently managed maps.
func (in *Installer) InstallMapPair(ctx context.Context, j *jobs.Job, full, major *catalog.Item, fullZones, majorZones []regions.Zone) error {
	if !StreetMap(full) || !StreetMap(major) || major.MajorOf != full.ID || major.Sources[0].Kiwix != full.Sources[0].Kiwix {
		return errors.New("street maps must share one source")
	}
	var shared mapSource
	defer func() {
		if shared.temporary {
			os.Remove(shared.path)
		}
	}()
	if err := in.installSelection(ctx, full, j, fullZones, &shared); err != nil {
		return err
	}
	return in.installSelection(ctx, major, j, majorZones, &shared)
}

// Build beside the final file so a failed rebuild leaves the last copy intact.
// The full download is temporary and never appears as an installed archive.
func (in *Installer) buildSelection(ctx context.Context, r *resolved, area *regions.Filter, major bool, j *jobs.Job, shared *mapSource) (string, error) {
	dir := filepath.Join(filepath.Dir(r.dest), "regional")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	name := filepath.Base(r.dest)
	if major {
		// Kiwix, search and saved links identify books by file stem.
		name = "maps_major_" + strings.TrimPrefix(name, "maps_")
	}
	r.dest = filepath.Join(dir, name)
	tmp := r.dest + ".building"
	defer os.Remove(tmp)
	progress := func(p download.Progress) { j.Update(p.Done, p.Total, p.Phase) }
	var err error
	switch {
	case r.src.Kiwix != "":
		source := filepath.Join(in.Lib.DownloadsDir(), "regional-"+filepath.Base(r.dest))
		if shared != nil && shared.path != "" {
			source = shared.path
		} else {
			if _, err = download.Fetch(ctx, download.Request{URLs: r.urls, Dest: source, Size: r.size, Version: r.version, SHA256: r.sha256, Pieces: r.pieces, PieceSize: r.pieceSize, Progress: progress}); err != nil {
				return "", err
			}
			if shared == nil {
				defer os.Remove(source)
			} else {
				shared.path, shared.temporary = source, true
			}
		}
		if major {
			j.SetMessage("Building the major streets map…")
		} else {
			j.SetMessage("Keeping street tiles and places in your regions…")
		}
		err = zim.TrimMap(ctx, source, tmp, area, major, func(done, n int) { j.Update(r.size*int64(done)/int64(n), r.size, "filtering") })
	case r.src.Terrain != "":
		err = terrain.BuildSelected(ctx, tmp, terrain.Sets[r.src.Terrain], area.Tile, func(done, n int) { j.Update(r.size*int64(done)/int64(n), r.size, "downloading") })
	default:
		j.SetMessage("Keeping places in your regions…")
		err = trimPlaces(r.urls[0], tmp, area)
	}
	if err != nil {
		return "", err
	}
	j.SetMessage("")
	sum, err := download.HashFile(ctx, tmp, progress)
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return sum, os.Rename(tmp, r.dest)
}
