// Package install turns catalog items into files on the drive.
package install

import (
	"archive/tar"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/moby"
	"github.com/gbdubs/offline-internet/internal/regions"
	"github.com/gbdubs/offline-internet/internal/shelf"
	"github.com/gbdubs/offline-internet/internal/terrain"
)

type Installer struct {
	Lib *library.Library
	// Internet binds downloads (including retries and CLI jobs) to the library's network setting.
	Internet func(context.Context) (context.Context, context.CancelFunc, error)
	// Snapshot returns the freshest known Kiwix library listing.
	Snapshot func(ctx context.Context) *catalog.Snapshot
}

type resolved struct {
	src       catalog.Source
	urls      []string
	dest      string // absolute path
	size      int64
	sha256    string
	version   string
	platform  string
	pieces    []string
	pieceSize int64
	shelf     *catalog.Shelf
}

// Bundled reports whether every source can be copied from Ark.app.
func Bundled(it *catalog.Item) bool {
	if it == nil || len(it.Sources) == 0 {
		return false
	}
	for _, src := range it.Sources {
		if src.Bundled == "" || src.Kiwix != "" || src.Terrain != "" || src.Moby || src.Shelf != "" {
			return false
		}
	}
	return true
}

// Local reports whether an install can start without resolving a remote
// catalog or fetching missing files. A partial cache hit still needs a slot.
func Local(it *catalog.Item) bool {
	if it == nil || len(it.Sources) == 0 {
		return false
	}
	for _, src := range it.Sources {
		if src.Kiwix != "" || src.Terrain != "" || src.Shelf != "" || src.Moby {
			return false
		}
		if src.Bundled != "" {
			continue
		}
		if src.URL == "" || !download.Cached(src.URL, src.SHA256, src.Size) {
			return false
		}
	}
	return true
}

// Install downloads every file of an item and records it as installed.
func (in *Installer) Install(ctx context.Context, it *catalog.Item, job *jobs.Job) error {
	// Ordinary updates and repairs keep the scope of the installed copy.
	return in.InstallSelection(ctx, it, job, nil)
}

func (in *Installer) InstallSelection(ctx context.Context, it *catalog.Item, job *jobs.Job, zones []regions.Zone) error {
	return in.installSelection(ctx, it, job, zones, nil)
}

func (in *Installer) installSelection(ctx context.Context, it *catalog.Item, job *jobs.Job, zones []regions.Zone, shared *mapSource) error {
	major := it.MajorOf != ""
	prev := in.Lib.Get(it.ID)
	if prev != nil {
		zones, major = prev.Regions, prev.MajorStreets
	}
	if major && !StreetMap(it) {
		return errors.New("major streets requires a street map")
	}
	var area *regions.Filter
	if len(zones) > 0 {
		if !Regional(it) {
			return errors.New("this collection does not support regional installation")
		}
		var err error
		if area, err = regions.New(zones); err != nil {
			return err
		}
	}
	if !Bundled(it) && in.Internet != nil && (shared == nil || shared.path == "") {
		var cancel context.CancelFunc
		var err error
		ctx, cancel, err = in.Internet(ctx)
		if err != nil {
			return err
		}
		defer cancel()
	}
	job.SetMessage("Finding the latest version…")
	var rs []*resolved
	for _, s := range it.Sources {
		if shared != nil && shared.path != "" {
			r := shared.original
			rs = append(rs, &r)
			continue
		}
		r, err := in.resolve(ctx, it, s)
		if err != nil {
			return fmt.Errorf("%s: %w", it.Title, err)
		}
		if shared != nil {
			shared.original = *r
		}
		rs = append(rs, r)
	}
	var total int64
	for _, r := range rs {
		total += r.size
	}
	job.SetMessage("")
	rec := &library.Installed{ID: it.ID, Item: it, InstalledAt: time.Now(), Regions: zones, MajorStreets: major}
	var base int64
	for i, r := range rs {
		if len(rs) > 1 {
			job.SetMessage(fmt.Sprintf("File %d of %d: %s", i+1, len(rs), filepath.Base(r.dest)))
		}
		b := base
		var sum string
		var err error
		if area != nil || major {
			sum, err = in.buildSelection(ctx, r, area, major, job, shared)
			if major {
				rec.MapSourceSHA256 = r.sha256
			}
		} else if r.src.Bundled != "" {
			sum, err = copyBundled(r.urls[0], r.dest, func(done int64) { job.Update(b+done, total, "copying") })
		} else if r.src.Terrain != "" {
			size := r.size
			err = terrain.Build(ctx, r.dest, terrain.Sets[r.src.Terrain], func(done, n int) {
				job.Update(b+size*int64(done)/int64(max(n, 1)), total, "downloading")
			})
		} else if r.src.Moby {
			size := r.size
			err = moby.Build(ctx, r.dest, time.Now(), func(done, n int) {
				job.Update(b+size*int64(done)/int64(max(n, 1)), total, "downloading")
			})
		} else if r.src.Shelf != "" {
			size := r.size
			err = shelf.Build(ctx, r.dest, r.shelf, time.Now(), func(p shelf.Progress) {
				job.UpdateTransfer(b+int64(float64(size)*p.Fraction), total, p.Received, "downloading")
				job.SetMessage(fmt.Sprintf("%d of %d books processed · %.2f MB received", p.Books, p.Total, float64(p.Received)/1e6))
			})
		} else {
			sum, err = download.Fetch(ctx, download.Request{
				CacheOnly: job.Local, URLs: r.urls, Dest: r.dest, Size: r.size, Version: r.version, SHA256: r.sha256, Pieces: r.pieces, PieceSize: r.pieceSize,
				Progress: func(p download.Progress) {
					job.Update(b+p.Done, total, p.Phase)
				},
			})
		}
		if errors.Is(err, download.ErrCacheMiss) {
			return jobs.ErrNeedsNetwork
		}
		if err != nil {
			return err
		}
		if shared != nil && shared.path == "" {
			shared.path = r.dest // untrimmed full map, kept on the drive
		}
		base += r.size
		if r.src.Unpack != "" {
			job.SetMessage("Unpacking " + filepath.Base(r.dest) + "…")
			entry := ""
			if it.Kind == catalog.KindWeb {
				entry = "index.html"
			}
			files, err := in.unpackArchive(r, entry, func(done int64) { job.Update(b+done, total, "unpacking") })
			if err != nil {
				return err
			}
			rec.Files = append(rec.Files, files...)
			continue
		}
		if it.Kind == catalog.KindTool {
			files, err := in.unpackTool(it, r)
			if err != nil {
				return err
			}
			rec.Files = append(rec.Files, files...)
			continue
		}
		fi, err := os.Stat(r.dest)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(in.Lib.Dir, r.dest)
		rec.Files = append(rec.Files, library.File{Path: rel, Size: fi.Size(), SHA256: sum, Role: r.src.Role})
		if r.version > rec.Version {
			rec.Version = r.version
		}
	}
	if strings.HasPrefix(it.Updated, "sha-") {
		rec.Version = it.Updated
	}
	// Remove files from a previous version that are no longer part of the item.
	if prev != nil {
		keep := map[string]bool{}
		for _, f := range rec.Files {
			keep[f.Path] = true
		}
		for _, f := range prev.Files {
			if !keep[f.Path] {
				os.Remove(in.Lib.Path(f.Path))
				in.Lib.ReclaimSpace()
			}
		}
	}
	job.Update(total, total, "done")
	return in.Lib.Put(rec)
}

func (in *Installer) resolve(ctx context.Context, it *catalog.Item, s catalog.Source) (*resolved, error) {
	r := &resolved{src: s, size: s.Size, sha256: s.SHA256, platform: s.Platform}
	switch {
	case s.Kiwix != "":
		snap := in.Snapshot(ctx)
		e := snap.Lookup(s.Kiwix, s.Flavour)
		if e == nil {
			return nil, fmt.Errorf("%s (%s) is not in the Kiwix library", s.Kiwix, s.Flavour)
		}
		r.urls, r.size, r.version = []string{e.URL}, e.Size, e.Version()
		r.dest = filepath.Join(in.Lib.ContentDir(catalog.KindZIM), e.FileName())
		if b, err := download.GetSmall(ctx, e.URL+".meta4"); err == nil {
			if m, err := download.ParseMeta4(bytes.NewReader(b)); err == nil && len(m.URLs) > 0 {
				r.urls = append(m.URLs, e.URL)
				r.sha256 = m.SHA256
				r.pieces, r.pieceSize = m.Pieces, m.PieceSize
				if m.Size > 0 {
					r.size = m.Size
				}
			}
		}
		return r, nil
	case s.Terrain != "":
		if terrain.Sets[s.Terrain] == nil {
			return nil, fmt.Errorf("unknown elevation area %q", s.Terrain)
		}
		r.dest = filepath.Join(in.Lib.ContentDir(it.Kind), s.Name)
		r.version = time.Now().UTC().Format("2006-01-02")
		return r, nil
	case s.Moby:
		r.dest = filepath.Join(in.Lib.ContentDir(it.Kind), s.Name)
		r.version = time.Now().UTC().Format("2006-01-02")
		return r, nil
	case s.Shelf != "":
		shelves, err := catalog.LoadShelves()
		if err != nil {
			return nil, err
		}
		if r.shelf = shelves[s.Shelf]; r.shelf == nil {
			return nil, fmt.Errorf("unknown shelf %q", s.Shelf)
		}
		r.dest = filepath.Join(in.Lib.ContentDir(it.Kind), s.Name)
		r.version = time.Now().UTC().Format("2006-01-02")
		return r, nil
	case s.Bundled != "":
		p := library.BundledFile(strings.Split(s.Bundled, "/")...)
		if p == "" {
			return nil, fmt.Errorf("this copy of Ark doesn't include %s; it comes with Ark builds that have it", path.Base(s.Bundled))
		}
		fi, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		r.urls, r.size = []string{p}, fi.Size()
		r.version = fi.ModTime().UTC().Format("2006-01-02")
	case s.URL != "":
		r.urls = []string{s.URL}
	case s.GitHub != "":
		u, size, ver, err := githubAsset(ctx, s.GitHub, s.Asset)
		if err != nil {
			return nil, err
		}
		r.urls, r.size, r.version = []string{u}, size, ver
	case s.DirList != "":
		u, err := dirListLatest(ctx, s.DirList, s.Asset)
		if err != nil {
			return nil, err
		}
		r.urls = []string{u}
		r.version = path.Base(u)
	default:
		return nil, fmt.Errorf("source has no location")
	}
	name := s.Name
	if name == "" {
		name = path.Base(r.urls[0])
	}
	switch it.Kind {
	case catalog.KindModel, catalog.KindWeb:
		r.dest = filepath.Join(in.Lib.ContentDir(it.Kind), it.ID, name)
	case catalog.KindFile:
		r.dest = filepath.Join(in.Lib.ContentDir(it.Kind), it.Category, name)
	case catalog.KindTool:
		r.dest = filepath.Join(in.Lib.DownloadsDir(), s.Platform+"-"+name)
		if r.sha256 == "" && s.DirList != "" {
			r.size = 0 // unknown exact size; let the downloader discover it
		}
	default:
		r.dest = filepath.Join(in.Lib.ContentDir(it.Kind), name)
	}
	if s.SHA256 == "" && it.Kind != catalog.KindTool && s.Bundled == "" {
		r.size = 0 // estimate only
	}
	return r, nil
}

func githubAsset(ctx context.Context, repo, pattern string) (url string, size int64, version string, err error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", 0, "", err
	}
	// Not /releases/latest: some projects tag "latest" on a release that
	// lacks binaries, so take the newest release that has a matching asset.
	b, err := download.GetSmall(ctx, "https://api.github.com/repos/"+repo+"/releases?per_page=20")
	if err != nil {
		return "", 0, "", err
	}
	var rels []struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(b, &rels); err != nil {
		return "", 0, "", err
	}
	for _, rel := range rels {
		// llama.cpp publishes every build as a "prerelease", so only drafts are skipped.
		if rel.Draft {
			continue
		}
		for _, a := range rel.Assets {
			if re.MatchString(a.Name) {
				return a.URL, a.Size, rel.Tag, nil
			}
		}
	}
	return "", 0, "", fmt.Errorf("no release asset matching %s in %s", pattern, repo)
}

var hrefRE = regexp.MustCompile(`href="([^"?/][^"]*)"`)

func dirListLatest(ctx context.Context, dir, pattern string) (string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	b, err := download.GetSmall(ctx, dir)
	if err != nil {
		return "", err
	}
	var names []string
	seen := map[string]bool{}
	for _, m := range hrefRE.FindAllSubmatch(b, -1) {
		n := path.Base(string(m[1]))
		if re.MatchString(n) && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return "", fmt.Errorf("nothing matching %s at %s", pattern, dir)
	}
	sort.Slice(names, func(i, j int) bool { return VersionLess(names[i], names[j]) })
	return strings.TrimSuffix(dir, "/") + "/" + names[len(names)-1], nil
}

var numRE = regexp.MustCompile(`\d+|\D+`)

// VersionLess compares strings with embedded numbers naturally (3.9 < 3.10).
func VersionLess(a, b string) bool {
	pa, pb := numRE.FindAllString(a, -1), numRE.FindAllString(b, -1)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil {
			return na < nb
		}
		return pa[i] < pb[i]
	}
	return len(pa) < len(pb)
}

// unpackTool extracts the binaries we need from a release archive into
// bin/<platform>/. Symlinks are materialised as copies because exFAT (the
// usual format for shareable USB drives) cannot store them.
func (in *Installer) unpackTool(it *catalog.Item, r *resolved) ([]library.File, error) {
	defer os.Remove(r.dest)
	var keep func(name string) (dest string, ok bool)
	switch it.ID {
	case "tool-kiwix":
		keep = func(name string) (string, bool) {
			if path.Base(name) == "kiwix-serve" {
				return "kiwix-serve", true
			}
			return "", false
		}
	case "tool-llama":
		keep = func(name string) (string, bool) {
			b := path.Base(name)
			if b == "llama-server" || strings.HasSuffix(b, ".dylib") || strings.HasSuffix(b, ".metal") || b == "LICENSE" {
				return filepath.Join("llama", b), true
			}
			return "", false
		}
	default:
		return nil, fmt.Errorf("don't know how to unpack %s", it.ID)
	}
	binDir := in.Lib.BinDir(r.platform)
	f, err := os.Open(r.dest)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	links := map[string]string{} // dest -> archive link target (dest-relative)
	var files []library.File
	written := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		rel, ok := keep(h.Name)
		if !ok {
			continue
		}
		dest := filepath.Join(binDir, rel)
		switch h.Typeflag {
		case tar.TypeSymlink:
			links[dest] = filepath.Join(filepath.Dir(dest), path.Base(h.Linkname))
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return nil, err
			}
			out, err := os.OpenFile(dest+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				return nil, err
			}
			n, err := io.Copy(out, tr)
			out.Close()
			if err != nil {
				return nil, err
			}
			if err := os.Rename(dest+".tmp", dest); err != nil {
				return nil, err
			}
			written[dest] = true
			files = append(files, in.fileRec(dest, n, r.platform))
		}
	}
	// Resolve symlink chains to real files and copy them.
	for dest, target := range links {
		for i := 0; i < 8; i++ {
			if t, ok := links[target]; ok {
				target = t
			}
		}
		if !written[target] {
			continue
		}
		b, err := os.ReadFile(target)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(dest, b, 0o755); err != nil {
			return nil, err
		}
		files = append(files, in.fileRec(dest, int64(len(b)), r.platform))
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("archive %s contained no usable files", filepath.Base(r.dest))
	}
	if runtime.GOOS == "darwin" {
		for _, f := range files {
			p := in.Lib.Path(f.Path)
			if filepath.Ext(p) == "" || strings.HasSuffix(p, ".dylib") {
				EnsureSigned(p)
			}
		}
	}
	return files, nil
}

// unpackArchive extracts a downloaded archive beside it, dropping the
// archive's top folder and the paths its source skips, then deletes it.
// The archive's checksum was verified when it was downloaded.
func (in *Installer) unpackArchive(r *resolved, entry string, progress func(done int64)) ([]library.File, error) {
	f, err := os.Open(r.dest)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	counted := &countingReader{r: f, progress: progress}
	var raw io.Reader
	switch r.src.Unpack {
	case "tar.bz2":
		raw = bzip2.NewReader(counted)
	case "tar.gz":
		gz, err := gzip.NewReader(counted)
		if err != nil {
			return nil, err
		}
		raw = gz
	default:
		return nil, fmt.Errorf("can't unpack %q archives", r.src.Unpack)
	}
	files, err := UnpackTar(raw, filepath.Dir(r.dest), r.src.Skip, in.Lib.Dir)
	if err != nil {
		return nil, fmt.Errorf("unpacking %s: %w", filepath.Base(r.dest), err)
	}
	if entry != "" {
		p, _ := filepath.Rel(in.Lib.Dir, filepath.Join(filepath.Dir(r.dest), entry))
		if !slices.ContainsFunc(files, func(file library.File) bool { return file.Path == p }) {
			return nil, fmt.Errorf("%s is missing %s", filepath.Base(r.dest), entry)
		}
	}
	f.Close()
	os.Remove(r.dest)
	return files, nil
}

// UnpackTar writes the regular files of a tar stream into dir, without the
// first path element, skipping the given paths (a trailing "/" skips a
// folder). Files are recorded relative to base.
func UnpackTar(raw io.Reader, dir string, skip []string, base string) ([]library.File, error) {
	tr := tar.NewReader(raw)
	var files []library.File
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		_, rel, ok := strings.Cut(name, "/")
		if !ok || rel == "" || name == ".." || strings.HasPrefix(name, "../") || path.IsAbs(name) || skipped(rel, skip) || strings.HasPrefix(path.Base(rel), "._") {
			continue
		}
		dest := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return nil, err
		}
		out, err := os.Create(dest + ".tmp")
		if err != nil {
			return nil, err
		}
		n, err := io.Copy(out, tr)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(dest+".tmp", dest)
		}
		if err != nil {
			os.Remove(dest + ".tmp")
			return nil, err
		}
		relBase, _ := filepath.Rel(base, dest)
		files = append(files, library.File{Path: relBase, Size: n})
	}
	if len(files) == 0 {
		return nil, errors.New("the archive held no files")
	}
	return files, nil
}

// countingReader reports how much of an archive has been read, now and then.
type countingReader struct {
	r        io.Reader
	n, last  int64
	progress func(int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.progress != nil && c.n-c.last > 4<<20 {
		c.last = c.n
		c.progress(c.n)
	}
	return n, err
}

func skipped(rel string, skip []string) bool {
	for _, s := range skip {
		if rel == s || (strings.HasSuffix(s, "/") && strings.HasPrefix(rel, s)) {
			return true
		}
	}
	return false
}

func (in *Installer) fileRec(abs string, size int64, platform string) library.File {
	rel, _ := filepath.Rel(in.Lib.Dir, abs)
	return library.File{Path: rel, Size: size, Platform: platform}
}

// EnsureSigned ad-hoc signs a Mach-O file if its signature is missing or
// invalid; Apple Silicon refuses to run unsigned code.
func EnsureSigned(p string) {
	if exec.Command("codesign", "-v", p).Run() == nil {
		return
	}
	_ = exec.Command("codesign", "--force", "-s", "-", p).Run()
}

// copyBundled copies a file shipped with Ark into the library, verifying it.
func copyBundled(from, to string, progress func(int64)) (string, error) {
	in, err := os.Open(from)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", err
	}
	tmp := to + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	buf := make([]byte, 1<<20)
	var done int64
	for {
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				os.Remove(tmp)
				return "", err
			}
			h.Write(buf[:n])
			done += int64(n)
			progress(done)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			os.Remove(tmp)
			return "", rerr
		}
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), os.Rename(tmp, to)
}
