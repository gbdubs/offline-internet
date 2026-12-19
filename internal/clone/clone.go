// Package clone copies the app and a chosen subset of the library to another drive.
package clone

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

const AppName = "Ark.app"

// safety margin kept free on the destination
const margin = 256 << 20

// comfortableFree is the space a computer should keep after landing an Ark.
const comfortableFree = 20e9

type Plan struct {
	Target    string   `json:"target"` // destination root
	Items     []string `json:"items"`
	Bytes     int64    `json:"bytes"` // still to copy
	Total     int64    `json:"total"` // total size of the clone
	Free      int64    `json:"free"`  // free space on destination
	FSType    string   `json:"fsType"`
	Fits      bool     `json:"fits"`
	Blockers  []string `json:"blockers"`
	Warnings  []string `json:"warnings"`
	AppSource string   `json:"appSource"`
}

type copyOp struct {
	src, dst string
	size     int64
	sha256   string
	exec     bool
	app      bool // part of Ark.app: always copied fresh
}

// incomingApp is where the new app is assembled before it replaces the old one.
const incomingApp = ".Ark.app.incoming"

const oldApp = ".Ark.app.old"

// TargetRoot decides where the clone goes: the root of an external volume,
// or an "Ark" folder elsewhere (e.g. the home folder).
func TargetRoot(dest string) string {
	if filepath.Dir(dest) == "/Volumes" {
		// Setup puts Ark.app in Ark/. On case-insensitive drives this is
		// also the name of the plain data folder of a root-level copy.
		if _, err := os.Stat(filepath.Join(dest, AppName)); os.IsNotExist(err) {
			if _, err := os.Stat(filepath.Join(dest, "Ark", AppName)); err == nil {
				return filepath.Join(dest, "Ark")
			}
		}
		return dest
	}
	if filepath.Base(dest) == "Ark" {
		return dest
	}
	return filepath.Join(dest, "Ark")
}

func ops(lib *library.Library, root string, ids []string) ([]copyOp, []*library.Installed, error) {
	var out []copyOp
	var recs []*library.Installed
	seen := map[string]bool{}
	add := func(in *library.Installed) {
		if seen[in.ID] {
			return
		}
		seen[in.ID] = true
		recs = append(recs, in)
		out = append(out, itemOps(lib, "", in)...)
	}
	for _, in := range lib.List() {
		// When the app carries the helper programs, a library copy isn't needed.
		if in.Item != nil && in.Item.Required && !library.HasBundledRuntime() {
			add(in)
		}
	}
	for _, id := range ids {
		in := lib.Get(id)
		if in == nil {
			return nil, nil, fmt.Errorf("%s is not installed on this drive", id)
		}
		add(in)
	}
	return append(out, appOps(root)...), recs, nil
}

// isFilesystemJunk matches files macOS adds on its own. On exFAT every file
// gets a "._" sidecar holding its extended attributes; copying those into a
// bundle on another drive invalidates the app's code signature.
func isFilesystemJunk(name string) bool {
	return strings.HasPrefix(name, "._") || name == ".DS_Store"
}

func itemOps(lib *library.Library, dir string, in *library.Installed) []copyOp {
	var out []copyOp
	for _, f := range in.Files {
		out = append(out, copyOp{src: lib.Path(f.Path), dst: filepath.Join(dir, f.Path),
			size: f.Size, sha256: f.SHA256, exec: in.Item != nil && in.Item.Kind == catalog.KindTool})
	}
	return out
}

func MakePlan(lib *library.Library, dest string, ids []string) (*Plan, error) {
	root := TargetRoot(dest)
	p := &Plan{Target: root, Items: ids, AppSource: library.AppBundle(), Blockers: []string{}, Warnings: []string{}}
	disk, err := sysinfo.DiskAt(dest)
	if err != nil {
		return nil, err
	}
	p.Free, p.FSType = disk.Free, disk.FSType
	if disk.ReadOnly {
		p.Blockers = append(p.Blockers, fmt.Sprintf("This drive is read-only (%s). Reformat it as exFAT or APFS in Disk Utility.", disk.FSType))
	}
	srcRoot, _ := filepath.EvalSymlinks(lib.Root)
	dstRoot, _ := filepath.EvalSymlinks(root)
	if srcRoot == dstRoot || (dstRoot != "" && strings.HasPrefix(dstRoot, srcRoot+"/")) {
		p.Blockers = append(p.Blockers, "That is the drive you're running from. Pick a different destination.")
	}
	list, recs, err := ops(lib, root, ids)
	if err != nil {
		return nil, err
	}
	dataLimit := disk.MaxFileSize
	dataDir := filepath.Join(root, library.DataDirName)
	if len(p.Blockers) == 0 && library.HasBundle(root) {
		target, err := library.OpenExisting(root)
		if err != nil {
			return nil, err
		}
		defer target.Close()
		dataDir = target.Dir
		space, err := target.Disk()
		if err != nil {
			return nil, err
		}
		p.Free, dataLimit = space.Free, space.MaxFileSize
	} else if len(p.Blockers) == 0 && library.CanBundle(disk) {
		reserve, err := library.BundleReserve(root, disk)
		if err != nil {
			return nil, err
		}
		if reserve > p.Free {
			p.Warnings = append(p.Warnings, "Free another "+humanBytes(reserve-p.Free)+" to set up large files. Smaller files can still use the existing folder.")
		} else {
			p.Free -= reserve
			dataLimit = 0
			if reserve > library.ImageOverhead(disk) {
				p.Warnings = append(p.Warnings, "Ark will copy the existing ark folder into a Mac disk image and keep the original folder as a backup.")
			}
		}
	}
	var tooBig string
	for _, op := range list {
		limit := disk.MaxFileSize
		if !op.app {
			limit = dataLimit
			op.dst = filepath.Join(dataDir, op.dst)
		}
		p.Total += op.size
		if alreadyCopied(op) {
			continue
		}
		p.Bytes += op.size
		if !op.app {
			p.Bytes -= readCheckpoint(op.dst, op.size).Offset
		}
		if limit > 0 && op.size > limit && tooBig == "" {
			tooBig = filepath.Base(op.src)
		}
	}
	if tooBig != "" {
		p.Blockers = append(p.Blockers, fmt.Sprintf("The drive's file size limit is too small for %s. Choose another drive.", tooBig))
	}
	_, internal, knownVolume := sysinfo.VolumeAt(dest)
	onComputer := knownVolume && internal
	if !onComputer && (disk.FSType == "APFS" || disk.FSType == "Mac OS Extended") {
		p.Warnings = append(p.Warnings, "This drive is Mac-only formatted. That's fine for Macs; choose exFAT if you also want to plug it into Windows or Linux computers.")
	}
	var restricted []string
	for _, r := range recs {
		if r.Item != nil && r.Item.NoRedistribute {
			restricted = append(restricted, r.Item.Title)
		}
	}
	if len(restricted) > 0 {
		p.Warnings = append(p.Warnings, "These items' licenses don't allow giving copies to other people: "+strings.Join(restricted, ", ")+". Only copy them for your own use.")
	}
	if p.AppSource == "" {
		p.Warnings = append(p.Warnings, "Running outside the app bundle (developer mode); Ark.app won't be copied.")
	}
	if onComputer && p.Free-p.Bytes < comfortableFree && p.Bytes+margin <= p.Free {
		p.Warnings = append(p.Warnings, fmt.Sprintf("This would leave only %s free on this computer. Consider bringing less.", humanBytes(p.Free-p.Bytes)))
	}
	p.Fits = p.Bytes+margin <= p.Free
	if !p.Fits {
		p.Blockers = append(p.Blockers, fmt.Sprintf("Not enough space: needs %s more than is free.", humanBytes(p.Bytes+margin-p.Free)))
	}
	return p, nil
}

// Run performs the clone. The app goes first so the drive is usable straight
// away, and each item is recorded only once all its files are safely written,
// so an unplugged drive keeps everything finished so far. Run it again to
// continue.
func Run(ctx context.Context, lib *library.Library, dest string, ids []string, name string, verify bool, job *jobs.Job) error {
	return RunCopy(ctx, lib, dest, ids, name, verify, false, job)
}

func RunCopy(ctx context.Context, lib *library.Library, dest string, ids []string, name string, verify, gift bool, job *jobs.Job) (err error) {
	plan, err := MakePlan(lib, dest, ids)
	if err != nil {
		return err
	}
	if len(plan.Blockers) > 0 {
		return errors.New(plan.Blockers[0])
	}
	root := plan.Target
	_, recs, err := ops(lib, root, ids)
	if err != nil {
		return err
	}
	tl, err := library.Open(root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, tl.Close()) }()
	if gift {
		if err := tl.CheckGift(true); err != nil {
			return err
		}
		if tl.RunningElsewhere() {
			return errors.New("close the destination Ark before making a gift")
		}
		for _, in := range tl.List() {
			if in.Item != nil && !in.Item.Required && !slices.Contains(ids, in.ID) {
				return errors.New("this Ark has other content. Prepare it as a gift in Settings or choose another drive")
			}
		}
		if !slices.ContainsFunc(recs, func(in *library.Installed) bool { return in.Item != nil && !in.Item.Required }) {
			return errors.New("choose content to include with your gift")
		}
	}
	if tl.UsesImage() {
		disk, err := tl.Disk()
		if err != nil {
			return err
		}
		if disk.ReadOnly || disk.Free < plan.Bytes+margin {
			return errors.New("the Ark library image is read-only or doesn't have enough free space for this copy")
		}
	}
	var done int64
	total := plan.Bytes
	copyAll := func(list []copyOp) error {
		for _, op := range list {
			if alreadyCopied(op) {
				continue
			}
			job.SetMessage("Copying " + filepath.Base(op.src))
			resume := int64(0)
			if !op.app {
				resume = readCheckpoint(op.dst, op.size).Offset
			}
			base := done
			if err := copyVerified(ctx, op, func(n int64) { job.Update(base+max(0, n-resume), total, "copying") }); err != nil {
				return fmt.Errorf("%s: %w", filepath.Base(op.src), err)
			}
			done += op.size - resume
			if verify && op.sha256 != "" {
				job.SetMessage("Verifying " + filepath.Base(op.dst))
				sum, err := download.HashFile(ctx, op.dst, nil)
				if err != nil {
					return err
				}
				if !strings.EqualFold(sum, op.sha256) {
					os.Remove(op.dst)
					return fmt.Errorf("%s failed verification after copying; the destination drive may be faulty", filepath.Base(op.dst))
				}
			}
		}
		return nil
	}
	if err := os.RemoveAll(filepath.Join(root, incomingApp)); err != nil {
		return err
	}
	if err := copyAll(appOps(root)); err != nil {
		return err
	}
	if err := installIncomingApp(root); err != nil {
		return fmt.Errorf("installing Ark.app: %w", err)
	}
	if err := os.WriteFile(filepath.Join(root, "Start Here.txt"), []byte(StartHere), 0o644); err != nil {
		return err
	}
	if name == "" {
		name = lib.Name()
	}
	if err := tl.SetName(name); err != nil {
		return err
	}
	var failed []string
	copied := 0
	for _, r := range recs {
		if err := copyAll(itemOps(lib, tl.Dir, r)); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed = append(failed, err.Error())
			continue
		}
		if err := commitItem(tl, r); err != nil {
			return err
		}
		copied++
	}
	job.Update(total, total, "done")
	job.SetMessage(fmt.Sprintf("Copied %d items to %s", copied, root))
	if len(failed) > 0 {
		return fmt.Errorf("%d item(s) could not be copied: %s", len(failed), strings.Join(failed, "; "))
	}
	if gift {
		return tl.MarkGift()
	}
	return nil
}

// commitItem records a fully copied item and removes the version it replaced.
func commitItem(dst *library.Library, rec *library.Installed) error {
	cp := *rec
	prev := dst.Get(rec.ID)
	if err := dst.Put(&cp); err != nil {
		return err
	}
	if prev != nil {
		keep := map[string]bool{}
		for _, f := range cp.Files {
			keep[f.Path] = true
		}
		for _, f := range prev.Files {
			if !keep[f.Path] {
				os.Remove(dst.Path(f.Path))
				dst.ReclaimSpace()
			}
		}
	}
	return nil
}

// alreadyCopied skips library files that are present at full size. The app is
// never skipped: two builds can have files of identical size.
// SwapApp makes the already-unpacked app at src the Ark.app in root. The old
// bundle stays as .Ark.app.old because it may still be running.
func SwapApp(root, src string) error {
	incoming := filepath.Join(root, incomingApp)
	if err := os.RemoveAll(incoming); err != nil {
		return err
	}
	if err := os.Rename(src, incoming); err != nil {
		return err
	}
	return swapApp(root, false)
}

// RemoveOldApp clears the bundle left behind by an app update.
func RemoveOldApp(root string) { os.RemoveAll(filepath.Join(root, oldApp)) }

func alreadyCopied(op copyOp) bool {
	if op.app {
		return false
	}
	fi, err := os.Stat(op.dst)
	return err == nil && fi.Size() == op.size
}

// installIncomingApp swaps the freshly copied app into place as a whole, so no
// files from an older build survive to invalidate its signature.
func installIncomingApp(root string) error {
	return swapApp(root, true)
}

func swapApp(root string, removeOld bool) error {
	incoming := filepath.Join(root, incomingApp)
	if _, err := os.Stat(incoming); os.IsNotExist(err) {
		return nil // developer mode: no app was copied
	}
	app, old := filepath.Join(root, AppName), filepath.Join(root, oldApp)
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if _, err := os.Stat(app); err == nil {
		if err := os.Rename(app, old); err != nil {
			return err
		}
	}
	if err := os.Rename(incoming, app); err != nil {
		if _, statErr := os.Stat(old); statErr == nil {
			_ = os.Rename(old, app) // put the working app back
		}
		return err
	}
	if removeOld {
		return os.RemoveAll(old)
	}
	return nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1e12:
		return fmt.Sprintf("%.1f TB", float64(n)/1e12)
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	default:
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	}
}

const StartHere = `ARK — AN OFFLINE LIBRARY
========================

This drive holds an offline copy of important parts of the internet:
encyclopedias, maps, medical references, survival guides, books, and a
private assistant called Ask. It uses an AI model that runs on the Mac.
Nothing here needs an internet connection.

ON A MAC
Ark needs a Mac with Apple Silicon (M1 or newer). It doesn't run on Intel Macs.

1. Double-click "Ark.app" on this drive.
2. If macOS says it can't verify the app, right-click (or Control-click)
   Ark.app, choose "Open", then "Open" again. On newer macOS versions you may
   need to go to System Settings → Privacy & Security and click "Open Anyway".
3. If macOS asks whether Ark can access files on a removable volume, click
   Allow.
4. Click "Land this Ark". Right now your Ark is FLOATING: it runs from this
   drive, and most USB drives are slow. LANDING copies it onto your computer,
   where searches run and models load much faster. You also get your own
   backup, and this drive stays free to pass on to someone else.

On FAT32, Ark opens Ark Library.sparsebundle automatically. Keep it beside
Ark.app and use Eject in Ark before unplugging the drive.

MAKING A COPY FOR SOMEONE ELSE
In Ark, choose "Copy to Another Drive". Pick a drive and what to include;
Ark shows what will fit.

Everything in this library is freely licensed or public domain. See
"About" in the app for sources and licenses.
`
