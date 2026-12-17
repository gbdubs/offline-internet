package clone

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

// Landing statuses.
const (
	StatusNew         = "new"         // on the drive only
	StatusPartial     = "partial"     // partly copied; landing resumes it
	StatusLanded      = "landed"      // identical copy on this computer
	StatusUpdate      = "update"      // the drive has a different, newer version
	StatusLandedNewer = "landedNewer" // this computer has a newer version
	StatusLandedOnly  = "landedOnly"  // on this computer but not on the drive
)

const (
	// LandReserve is the space suggestions leave free on the computer.
	LandReserve = int64(comfortableFree)
	// landingSuffix marks files still being copied; they survive interruptions.
	landingSuffix = ".landing"
	// checkpointEvery is how much can be lost to a sudden disconnect.
	checkpointEvery = 256 << 20
	orphansID       = "orphans"
)

type LandOptions struct {
	RAMGB         int
	AIUnsupported bool
}

type LandItem struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Category      string   `json:"category"`
	Description   string   `json:"description,omitempty"`
	Group         string   `json:"group,omitempty"`
	Covers        []string `json:"covers,omitempty"`
	Essential     bool     `json:"essential,omitempty"`
	Status        string   `json:"status"`
	Size          int64    `json:"size"`
	Remaining     int64    `json:"remaining"`
	LandedSize    int64    `json:"landedSize,omitempty"`
	DriveVersion  string   `json:"driveVersion,omitempty"`
	LandedVersion string   `json:"landedVersion,omitempty"`
	Suggested     bool     `json:"suggested"`
	Reason        string   `json:"reason,omitempty"`

	minRAM  int
	isModel bool
}

// Cleanup is space Ark can offer to reclaim. Nothing is removed without the
// user confirming it.
type Cleanup struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind"` // "partial" or "old-version"
	Size    int64  `json:"size"`
	Reason  string `json:"reason"`
	OnDrive bool   `json:"onDrive"`
}

type LandPlan struct {
	Root        string      `json:"root"`
	Total       int64       `json:"total"`
	Free        int64       `json:"free"`
	Reserve     int64       `json:"reserve"`
	Margin      int64       `json:"margin"`
	LandedBytes int64       `json:"landedBytes"`
	AppNeeded   bool        `json:"appNeeded"`
	AppBytes    int64       `json:"appBytes"`
	AppLanded   bool        `json:"appLanded"`
	Items       []*LandItem `json:"items"`
	Cleanup     []Cleanup   `json:"cleanup"`
}

func appOps(root string) []copyOp {
	app := library.AppBundle()
	if app == "" {
		return nil
	}
	var out []copyOp
	filepath.Walk(app, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || isFilesystemJunk(fi.Name()) {
			return nil
		}
		rel, _ := filepath.Rel(app, p)
		out = append(out, copyOp{src: p, dst: filepath.Join(root, incomingApp, rel), size: fi.Size(), exec: fi.Mode()&0o111 != 0, app: true})
		return nil
	})
	return out
}

// sameApp compares code-signature seals, which cover every file in a bundle.
func sameApp(a, b string) bool {
	seal := filepath.Join("Contents", "_CodeSignature", "CodeResources")
	x, err1 := os.ReadFile(filepath.Join(a, seal))
	y, err2 := os.ReadFile(filepath.Join(b, seal))
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// partSize is how much of a partial copy can actually be kept.
func partSize(path string) int64 { return readCheckpoint(path, 1<<62).Offset }

// remaining is how many bytes still have to be copied for rec.
func remaining(rec *library.Installed, landed *library.Library) int64 {
	var n int64
	for _, f := range rec.Files {
		dst := landed.Path(f.Path)
		if fi, err := os.Stat(dst); err == nil && fi.Size() == f.Size {
			continue
		}
		n += f.Size - min(partSize(dst), f.Size)
	}
	return n
}

func landingDisk(dst *library.Library) (sysinfo.Disk, error) {
	disk, err := dst.Disk()
	if os.IsNotExist(err) && !dst.UsesImage() {
		return sysinfo.DiskAt(filepath.Dir(dst.Root))
	}
	return disk, err
}

// MakeLandPlan compares the drive with the computer's Ark and suggests what to land.
func MakeLandPlan(src, landed *library.Library, opts LandOptions) (*LandPlan, error) {
	disk, err := landingDisk(landed)
	if err != nil {
		return nil, err
	}
	p := &LandPlan{Root: landed.Root, Total: disk.Total, Free: disk.Free, Reserve: LandReserve, Margin: margin,
		LandedBytes: landed.InstalledSize(), Items: []*LandItem{}, Cleanup: []Cleanup{}}
	if app := library.AppBundle(); app != "" {
		dst := filepath.Join(landed.Root, AppName)
		_, statErr := os.Stat(dst)
		p.AppLanded = statErr == nil
		if !sameApp(app, dst) {
			p.AppNeeded = true
			for _, op := range appOps(landed.Root) {
				p.AppBytes += op.size
			}
		}
	}
	onDrive := map[string]bool{}
	owner := map[string]string{}
	for _, rec := range src.List() {
		if rec.Item == nil || rec.Item.Required {
			continue
		}
		onDrive[rec.ID] = true
		for _, f := range rec.Files {
			owner[f.Path] = rec.ID
		}
		it := newLandItem(rec)
		it.Size, it.DriveVersion = rec.Size, rec.Version
		it.Remaining = remaining(rec, landed)
		have := landed.Get(rec.ID)
		switch {
		case have == nil && it.Remaining < rec.Size:
			it.Status = StatusPartial
		case have == nil:
			it.Status = StatusNew
		case it.Remaining == 0:
			it.Status = StatusLanded
		case catalog.DatedNewer(have.Version, rec.Version):
			it.Status, it.Remaining = StatusLandedNewer, 0
		default:
			it.Status = StatusUpdate
		}
		if have != nil {
			it.LandedSize, it.LandedVersion = have.Size, have.Version
		}
		p.Items = append(p.Items, it)
	}
	for _, rec := range landed.List() {
		if rec.Item == nil || rec.Item.Required || onDrive[rec.ID] {
			continue
		}
		it := newLandItem(rec)
		it.Status, it.Size, it.LandedSize, it.LandedVersion = StatusLandedOnly, rec.Size, rec.Size, rec.Version
		it.Reason = "Only on this computer"
		p.Items = append(p.Items, it)
	}
	budget := disk.Free - LandReserve - p.AppBytes
	suggest(p.Items, budget, opts)

	byID := map[string]*LandItem{}
	for _, it := range p.Items {
		byID[it.ID] = it
		if it.Status == StatusUpdate {
			p.Cleanup = append(p.Cleanup, Cleanup{ID: it.ID, Title: it.Title, Kind: "old-version", Size: it.LandedSize, OnDrive: true,
				Reason: "A newer version is on this drive. It replaces this one automatically after copying; removing it first needs less free space."})
		}
	}
	partials := map[string]int64{}
	for path, size := range landingFiles(landed) {
		id := owner[path]
		if id == "" {
			id = orphansID
		}
		partials[id] += size
	}
	for id, size := range partials {
		if it := byID[id]; it != nil {
			if !it.Suggested {
				p.Cleanup = append(p.Cleanup, Cleanup{ID: id, Title: it.Title, Kind: "partial", Size: size, OnDrive: true, Reason: "An unfinished copy."})
			}
			continue
		}
		p.Cleanup = append(p.Cleanup, Cleanup{ID: id, Title: "Leftover unfinished copies", Kind: "partial", Size: size, Reason: "These no longer match anything on this drive."})
	}
	sort.Slice(p.Cleanup, func(i, j int) bool { return p.Cleanup[i].Size > p.Cleanup[j].Size })
	return p, nil
}

func newLandItem(rec *library.Installed) *LandItem {
	i := rec.Item
	it := &LandItem{ID: rec.ID, Title: i.Title, Category: i.Category, Description: i.Description, Group: i.Group, Covers: i.Covers, isModel: i.IsAssistant()}
	for _, t := range i.Tags {
		it.Essential = it.Essential || t == "essential"
	}
	if i.Model != nil {
		it.minRAM = i.Model.MinRAMGB
	}
	return it
}

var landCategoryOrder = map[string]int{"medical": 0, "survival": 1, "maps": 2, "reference": 3, "practical": 4, "books": 5, "learning": 6, "computing": 7, "qa": 8}

func landTier(it *LandItem) int {
	switch {
	case it.Status == StatusPartial:
		return 0
	case it.Essential:
		return 1
	case it.isModel:
		return 2
	case len(it.Covers) > 0:
		return 3
	}
	return 4
}

// suggest marks what should land, spending budget bytes: unfinished copies,
// then essentials, one AI model suited to this computer, then the rest,
// smallest first so as many sources as possible come along.
func suggest(items []*LandItem, budget int64, opts LandOptions) {
	present := func(it *LandItem) bool {
		return it.Status == StatusLanded || it.Status == StatusLandedNewer || it.Status == StatusLandedOnly
	}
	groupOwner, covered := map[string]string{}, map[string]string{}
	haveModel := false
	claim := func(it *LandItem) {
		if it.Group != "" {
			groupOwner[it.Group] = it.Title
		}
		for _, c := range it.Covers {
			covered[c] = it.Title
		}
		haveModel = haveModel || it.isModel
	}
	var todo []*LandItem
	for _, it := range items {
		switch {
		case it.Status == StatusLanded:
			it.Reason = "Already on this computer"
			claim(it)
		case it.Status == StatusLandedNewer:
			it.Reason = "This computer already has a newer version"
			claim(it)
		case present(it):
			claim(it)
		default:
			if it.Status == StatusUpdate {
				claim(it) // the update replaces itself, not its alternatives
			}
			todo = append(todo, it)
		}
	}
	sort.SliceStable(todo, func(i, j int) bool {
		a, b := todo[i], todo[j]
		if ta, tb := landTier(a), landTier(b); ta != tb {
			return ta < tb
		}
		if a.isModel && b.isModel {
			return a.minRAM > b.minRAM // most capable first
		}
		if ca, cb := landCategoryRank(a), landCategoryRank(b); a.Essential && ca != cb {
			return ca < cb
		}
		return a.Remaining < b.Remaining
	})
	for _, it := range todo {
		if it.Status != StatusUpdate {
			if owner, taken := groupOwner[it.Group]; it.Group != "" && taken {
				it.Reason = "You're getting “" + owner + "” instead"
				continue
			}
		}
		if owner, isCovered := covered[it.ID]; isCovered {
			it.Reason = "Included in “" + owner + "”"
			continue
		}
		if it.isModel {
			switch {
			case opts.AIUnsupported:
				it.Reason = "Won't run on this version of macOS"
				continue
			case opts.RAMGB > 0 && it.minRAM > opts.RAMGB:
				it.Reason = fmt.Sprintf("Needs %d GB of memory; this computer has %d GB", it.minRAM, opts.RAMGB)
				continue
			case haveModel && it.Status != StatusUpdate:
				it.Reason = "You're already getting a model suited to this computer"
				continue
			}
		}
		if it.Remaining > budget {
			it.Reason = "Doesn't fit while keeping space free on this computer"
			continue
		}
		budget -= it.Remaining
		it.Suggested = true
		switch {
		case it.Status == StatusPartial:
			it.Reason = "Finish this unfinished copy"
		case it.Status == StatusUpdate:
			it.Reason = "Newer version on this drive"
		case it.isModel:
			it.Reason = "Best model for this computer"
		case it.Essential:
			it.Reason = "Essential"
		default:
			it.Reason = "Fits"
		}
		claim(it)
	}
}

func landCategoryRank(it *LandItem) int {
	if r, ok := landCategoryOrder[it.Category]; ok {
		return r
	}
	return len(landCategoryOrder)
}

// landingFiles maps library-relative final paths to bytes of unfinished copies.
func landingFiles(landed *library.Library) map[string]int64 {
	out := map[string]int64{}
	filepath.Walk(landed.Path("content"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && strings.HasSuffix(p, landingSuffix) && !isFilesystemJunk(fi.Name()) {
			rel, _ := filepath.Rel(landed.Dir, strings.TrimSuffix(p, landingSuffix))
			out[rel] = fi.Size()
		}
		return nil
	})
	return out
}

// LandApp copies Ark.app and prepares the landed library.
func LandApp(ctx context.Context, landed *library.Library, job *jobs.Job) error {
	ops := appOps(landed.Root)
	if len(ops) == 0 {
		return errors.New("Ark.app can only be landed from the packaged app")
	}
	if err := os.RemoveAll(filepath.Join(landed.Root, incomingApp)); err != nil {
		return err
	}
	var total, done int64
	for _, op := range ops {
		total += op.size
	}
	for _, op := range ops {
		base := done
		if err := copyVerified(ctx, op, func(n int64) { job.Update(base+n, total, "landing") }); err != nil {
			return err
		}
		done += op.size
	}
	if err := installIncomingApp(landed.Root); err != nil {
		return fmt.Errorf("installing Ark.app: %w", err)
	}
	if err := os.WriteFile(filepath.Join(landed.Root, "Start Here.txt"), []byte(StartHere), 0o644); err != nil {
		return err
	}
	job.Update(total, total, "done")
	return landed.SetNameIfEmpty("My Ark")
}

// LandOne copies one item from src into dst. Interrupted copies continue where
// they stopped, and the item only counts as present once every file is complete
// and verified. It also brings newer versions in from another connected Ark.
func LandOne(ctx context.Context, src, dst *library.Library, id string, job *jobs.Job) error {
	return landItem(ctx, src, dst, id, nil, job)
}

// RepairFrom replaces damaged files in dst with good copies from src.
func RepairFrom(ctx context.Context, src, dst *library.Library, id string, damaged []string, job *jobs.Job) error {
	force := map[string]bool{}
	for _, p := range damaged {
		force[p] = true
	}
	return landItem(ctx, src, dst, id, force, job)
}

func landItem(ctx context.Context, src, dst *library.Library, id string, force map[string]bool, job *jobs.Job) error {
	rec := src.Get(id)
	if rec == nil {
		return fmt.Errorf("%s is not on that drive", id)
	}
	need := remaining(rec, dst)
	for _, f := range rec.Files {
		if force[f.Path] {
			need += f.Size
		}
	}
	disk, err := landingDisk(dst)
	if err != nil {
		return err
	}
	if need+margin > disk.Free {
		return fmt.Errorf("not enough space: this needs %s more", humanBytes(need+margin-disk.Free))
	}
	var done int64
	for i, f := range rec.Files {
		path := dst.Path(f.Path)
		if fi, err := os.Stat(path); err == nil && fi.Size() == f.Size && !force[f.Path] {
			done += f.Size
			job.Update(done, rec.Size, "landing")
			continue
		}
		if len(rec.Files) > 1 {
			job.SetMessage(fmt.Sprintf("File %d of %d: %s", i+1, len(rec.Files), filepath.Base(path)))
		}
		base := done
		op := copyOp{src: src.Path(f.Path), dst: path, size: f.Size, sha256: f.SHA256}
		if err := copyVerified(ctx, op, func(n int64) { job.Update(base+n, rec.Size, "landing") }); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		done += f.Size
	}
	job.SetMessage("")
	cp := *rec
	cp.InstalledAt = time.Now()
	if err := commitItem(dst, &cp); err != nil {
		return err
	}
	if err := dst.SetNameIfEmpty("My Ark"); err != nil {
		return err
	}
	job.Update(rec.Size, rec.Size, "done")
	return nil
}

// RemoveLanded deletes an item (or just its unfinished copy) from the computer.
func RemoveLanded(src, landed *library.Library, id, kind string) error {
	if kind != "partial" {
		return landed.Remove(id)
	}
	owner := map[string]string{}
	for _, rec := range src.List() {
		for _, f := range rec.Files {
			owner[f.Path] = rec.ID
		}
	}
	for path := range landingFiles(landed) {
		o := owner[path]
		if o == id || (id == orphansID && o == "") {
			clearPartial(landed.Path(path))
		}
	}
	return nil
}

// copyVerified copies one file and checks its SHA-256 as the bytes pass through,
// so a failing drive is caught without reading everything twice.
//
// Progress is checkpointed only after the data is flushed to disk. An unplugged
// drive can leave a file that looks long enough but holds garbage, so resuming
// trusts the checkpoint, never the file's length.
func copyVerified(ctx context.Context, op copyOp, progress func(int64)) error {
	err := copyAttempt(ctx, op, progress)
	if errors.Is(err, errResumeMismatch) { // a checkpoint lied: start this file over once
		clearPartial(op.dst)
		err = copyAttempt(ctx, op, progress)
	}
	if errors.Is(err, errResumeMismatch) || errors.Is(err, errChecksum) {
		clearPartial(op.dst)
		return errChecksum
	}
	return err
}

var (
	errChecksum       = errors.New("failed its checksum, so the source copy may be damaged. Try again; if it keeps failing, that drive may be failing")
	errResumeMismatch = errors.New("resumed copy failed its checksum")
)

type checkpoint struct {
	Offset int64  `json:"offset"`
	Hash   []byte `json:"hash,omitempty"`
}

func checkpointPath(dst string) string { return dst + landingSuffix + ".ckpt" }

func clearPartial(dst string) {
	os.Remove(dst + landingSuffix)
	os.Remove(checkpointPath(dst))
}

func readCheckpoint(dst string, size int64) checkpoint {
	var c checkpoint
	b, err := os.ReadFile(checkpointPath(dst))
	if err != nil || json.Unmarshal(b, &c) != nil || c.Offset < 0 || c.Offset > size || c.Offset > partSizeRaw(dst) {
		return checkpoint{}
	}
	return c
}

func partSizeRaw(dst string) int64 {
	if fi, err := os.Stat(dst + landingSuffix); err == nil {
		return fi.Size()
	}
	return 0
}

func copyAttempt(ctx context.Context, op copyOp, progress func(int64)) error {
	if err := os.MkdirAll(filepath.Dir(op.dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(op.src)
	if err != nil {
		return err
	}
	defer in.Close()
	if fi, err := in.Stat(); err != nil {
		return err
	} else if fi.Size() != op.size {
		return fmt.Errorf("the source copy is the wrong size (%d bytes, expected %d)", fi.Size(), op.size)
	}
	mode := os.FileMode(0o644)
	if op.exec {
		mode = 0o755
	}
	var h hash.Hash
	if op.sha256 != "" {
		h = sha256.New()
	}
	ck := readCheckpoint(op.dst, op.size)
	if h != nil && ck.Offset > 0 {
		if u, ok := h.(encoding.BinaryUnmarshaler); !ok || u.UnmarshalBinary(ck.Hash) != nil {
			ck = checkpoint{}
			h = sha256.New()
		}
	}
	resumed := ck.Offset > 0
	part := op.dst + landingSuffix
	out, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	if err := out.Truncate(ck.Offset); err != nil {
		return err
	}
	if _, err := out.Seek(ck.Offset, io.SeekStart); err != nil {
		return err
	}
	if _, err := in.Seek(ck.Offset, io.SeekStart); err != nil {
		return err
	}
	n, saved := ck.Offset, ck.Offset
	save := func() error {
		if err := out.Sync(); err != nil {
			return err
		}
		c := checkpoint{Offset: n}
		if m, ok := h.(encoding.BinaryMarshaler); ok && h != nil {
			c.Hash, _ = m.MarshalBinary()
		}
		b, _ := json.Marshal(c)
		saved = n
		return library.WriteFileAtomic(checkpointPath(op.dst), b)
	}
	buf := make([]byte, 4<<20)
	last := time.Time{}
	for {
		if ctx.Err() != nil {
			_ = save() // keep everything copied so far
			return ctx.Err()
		}
		k, rerr := in.Read(buf)
		if k > 0 {
			if _, err := out.Write(buf[:k]); err != nil {
				return err
			}
			if h != nil {
				h.Write(buf[:k])
			}
			n += int64(k)
			if n-saved >= checkpointEvery {
				if err := save(); err != nil {
					return err
				}
			}
			if time.Since(last) > 300*time.Millisecond {
				progress(n)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("reading the source failed: %w", rerr)
		}
	}
	if n != op.size {
		return fmt.Errorf("copied %d bytes, expected %d", n, op.size)
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if h != nil && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), op.sha256) {
		if resumed {
			return errResumeMismatch
		}
		return errChecksum
	}
	progress(n)
	if err := os.Rename(part, op.dst); err != nil {
		return err
	}
	os.Remove(checkpointPath(op.dst))
	return nil
}
