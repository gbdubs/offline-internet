package library

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
)

func addFile(t *testing.T, l *Library, id, rel, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(l.Path(rel)), 0o755)
	if err := os.WriteFile(l.Path(rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.Put(&Installed{ID: id, Item: &catalog.Item{ID: id, Title: id, Kind: catalog.KindZIM}, Files: []File{{Path: rel, Size: int64(len(content))}}}); err != nil {
		t.Fatal(err)
	}
}

func TestCorruptStateFallsBackToBackup(t *testing.T) {
	root := t.TempDir()
	l, _ := Open(root)
	addFile(t, l, "a", "content/zim/a_2026-01.zim", "aaa")
	addFile(t, l, "b", "content/zim/b_2026-01.zim", "bbb") // backup now holds "a"
	for _, junk := range [][]byte{{}, []byte("{\"items\":"), make([]byte, 64)} {
		os.WriteFile(l.statePath(), junk, 0o644)
		got, err := Open(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Get("a") == nil || got.Notice() == "" || !got.NeedsReconcile() {
			t.Errorf("junk %q: item=%v notice=%q", junk, got.Get("a"), got.Notice())
		}
	}
}

func TestBothStatesCorruptRebuildsFromFiles(t *testing.T) {
	root := t.TempDir()
	l, _ := Open(root)
	addFile(t, l, "x", "content/zim/wikipedia_en_all_nopic_2026-06.zim", "wiki")
	addFile(t, l, "y", "content/zim/mystery_2025-02.zim", "m")
	os.WriteFile(l.Path("content/zim/._mystery_2025-02.zim"), []byte("sidecar"), 0o644)
	os.WriteFile(l.statePath(), []byte("garbage"), 0o644)
	os.WriteFile(l.statePath()+".bak", []byte("garbage"), 0o644)
	got, _ := Open(root)
	if !got.NeedsRebuild() || len(got.List()) != 0 {
		t.Fatalf("rebuild=%v items=%d", got.NeedsRebuild(), len(got.List()))
	}
	cat := &catalogForTest
	c, s := cat.load(t)
	n, err := got.Reconcile(c, s)
	if err != nil || n != 2 {
		t.Fatalf("added %d err %v", n, err)
	}
	if in := got.Get("wikipedia-nopic"); in == nil || in.Version != "2026-06" {
		t.Errorf("wikipedia not recognised: %+v", in)
	}
	if got.Get("file:mystery") == nil {
		t.Errorf("unknown archive should be kept: %v", got.List())
	}
	again, _ := Open(root)
	if len(again.List()) != 2 || again.NeedsRebuild() {
		t.Errorf("rebuilt state wasn't saved")
	}
}

type catalogLoader struct{}

var catalogForTest catalogLoader

func (catalogLoader) load(t *testing.T) (*catalog.Catalog, *catalog.Snapshot) {
	t.Helper()
	snap, err := catalog.LoadSnapshot(nil)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load("", snap)
	if err != nil {
		t.Fatal(err)
	}
	return cat, snap
}

func TestNewerSchemaIsNotOverwritten(t *testing.T) {
	root := t.TempDir()
	l, _ := Open(root)
	os.MkdirAll(l.Dir, 0o755)
	want := []byte(`{"version":1,"schema":99,"items":{}}`)
	os.WriteFile(l.statePath(), want, 0o644)
	got, _ := Open(root)
	if err := got.SetName("x"); err == nil {
		t.Error("should refuse to write")
	}
	if b, _ := os.ReadFile(l.statePath()); string(b) != string(want) {
		t.Error("state was changed")
	}
}

func TestHealthChecksFindDamageAndRecordChecksums(t *testing.T) {
	l, _ := Open(t.TempDir())
	addFile(t, l, "good", "content/zim/good.zim", "good data")
	addFile(t, l, "flip", "content/zim/flip.zim", "flip data")
	addFile(t, l, "gone", "content/zim/gone.zim", "gone data")
	noop := func(int64, int64, string) {}
	first, err := l.FullCheck(context.Background(), time.Time{}, noop)
	if err != nil || len(first.Problems) != 0 {
		t.Fatalf("%v %+v", err, first.Problems)
	}
	if l.Get("good").Files[0].SHA256 == "" {
		t.Fatal("checksum not recorded")
	}
	os.WriteFile(l.Path("content/zim/flip.zim"), []byte("flip dat4"), 0o644)
	os.Remove(l.Path("content/zim/gone.zim"))
	if q := l.QuickCheck(); len(q.Problems) != 1 || q.Problems[0].Kind != ProblemMissing {
		t.Errorf("quick %+v", q.Problems)
	}
	full, err := l.FullCheck(context.Background(), time.Now(), noop)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, p := range full.Problems {
		kinds[p.ItemID] = p.Kind
	}
	if kinds["flip"] != ProblemChecksum || kinds["gone"] != ProblemMissing || len(kinds) != 2 {
		t.Errorf("full %+v", kinds)
	}
}

func TestZimSelfChecksumCatchesDamageWithoutARecord(t *testing.T) {
	l, _ := Open(t.TempDir())
	body := bytes.Repeat([]byte("archive "), 2000)
	binary.LittleEndian.PutUint32(body, zimMagic)
	binary.LittleEndian.PutUint64(body[72:], uint64(len(body)))
	sum := md5.Sum(body)
	addFile(t, l, "z", "content/zim/z.zim", string(append(body, sum[:]...)))
	noop := func(int64, int64, string) {}
	if r, err := l.FullCheck(context.Background(), time.Now(), noop); err != nil || len(r.Problems) != 0 {
		t.Fatalf("%v %+v", err, r.Problems)
	}
	in := *l.Get("z")
	in.Files = []File{{Path: in.Files[0].Path, Size: in.Files[0].Size}} // no recorded checksum
	in.VerifiedAt = time.Time{}
	l.Put(&in)
	body[500] ^= 1
	os.WriteFile(l.Path("content/zim/z.zim"), append(body, sum[:]...), 0o644)
	r, err := l.FullCheck(context.Background(), time.Now(), noop)
	if err != nil || len(r.Problems) != 1 || r.Problems[0].Kind != ProblemChecksum {
		t.Fatalf("%v %+v", err, r.Problems)
	}
}

func TestPartialBytesCountsOnlyUnfinishedDownloads(t *testing.T) {
	l, _ := Open(t.TempDir())
	os.MkdirAll(l.Path("content", "zim"), 0o755)
	data := make([]byte, 1<<20)
	for i := range data {
		data[i] = byte(i)
	}
	os.WriteFile(l.Path("content", "zim", "a.zim.part"), data, 0o644)
	os.WriteFile(l.Path("content", "zim", "._a.zim.part"), data, 0o644)
	os.WriteFile(l.Path("content", "zim", "done.zim"), data, 0o644)
	if got := l.PartialBytes(); got < 1<<20 || got >= 2<<20 {
		t.Errorf("got %d", got)
	}
}

func TestOrphanedChildAndUncleanDetection(t *testing.T) {
	l, _ := Open(t.TempDir())
	os.MkdirAll(l.Dir, 0o755)
	os.WriteFile(l.Path("run.pid"), []byte("999999 7878"), 0o644)
	if !l.WasUncleanlyClosed() || l.RunningElsewhere() {
		t.Errorf("unclean=%v elsewhere=%v", l.WasUncleanlyClosed(), l.RunningElsewhere())
	}
}

func TestRebuildGroupsMultiArchiveItems(t *testing.T) {
	root := t.TempDir()
	l, _ := Open(root)
	cat, snap := catalogForTest.load(t)
	os.MkdirAll(l.Path("content", "zim"), 0o755)
	it := cat.Item("devdocs")
	for _, s := range it.Sources {
		e := snap.Lookup(s.Kiwix, s.Flavour)
		if e == nil {
			t.Fatalf("no snapshot entry for %s", s.Kiwix)
		}
		os.WriteFile(l.Path("content", "zim", e.FileName()), []byte("x"), 0o644)
	}
	n, err := l.Reconcile(cat, snap)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || l.Get("devdocs") == nil || len(l.Get("devdocs").Files) != len(it.Sources) {
		ids := []string{}
		for _, in := range l.List() {
			ids = append(ids, in.ID)
		}
		t.Fatalf("added %d: %v", n, ids)
	}
}

// Places sets and articles copied from inside Ark.app are found again too,
// under their own names.
func TestRebuildFindsBundledItems(t *testing.T) {
	l, _ := Open(t.TempDir())
	cat, snap := catalogForTest.load(t)
	os.MkdirAll(l.ContentDir(catalog.KindPlaces), 0o755)
	os.MkdirAll(l.ContentDir(catalog.KindZIM), 0o755)
	os.WriteFile(filepath.Join(l.ContentDir(catalog.KindPlaces), "places-stores.places"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(l.ContentDir(catalog.KindZIM), "ark_en_without-power.zim"), []byte("x"), 0o644)
	if _, err := l.Reconcile(cat, snap); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"places-stores", "howto-without-power"} {
		if in := l.Get(id); in == nil || in.Item == nil || in.Item.ID != id {
			t.Errorf("%s not recovered", id)
		}
	}
	if n := len(l.List()); n != 2 {
		t.Errorf("the archive is kept once, not also as an ad-hoc item: %d items", n)
	}
}

// Speech models are unpacked into their folder, so the folder's files are
// recovered rather than the archive they came in.
func TestRebuildFindsUnpackedModels(t *testing.T) {
	l, _ := Open(t.TempDir())
	cat, snap := catalogForTest.load(t)
	dir := filepath.Join(l.ContentDir(catalog.KindModel), "voice-kitten")
	os.MkdirAll(filepath.Join(dir, "espeak-ng-data"), 0o755)
	os.WriteFile(filepath.Join(dir, "model.int8.onnx"), []byte("weights"), 0o644)
	os.WriteFile(filepath.Join(dir, "espeak-ng-data", "en_dict"), []byte("d"), 0o644)
	if _, err := l.Reconcile(cat, snap); err != nil {
		t.Fatal(err)
	}
	in := l.Get("voice-kitten")
	if in == nil || len(in.Files) != 2 {
		t.Fatalf("voice-kitten recovered as %+v", in)
	}
	if l.Get("voice-kokoro") != nil {
		t.Error("a model with no folder was recovered")
	}
}

func TestRebuildFindsCompletedWebCollection(t *testing.T) {
	lib, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cat, snap := catalogForTest.load(t)
	item := cat.Item("papergames")
	dir := filepath.Join(lib.ContentDir(catalog.KindWeb), item.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"game.js", "index.html", item.Sources[0].Name} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := lib.Reconcile(cat, snap); n != 0 || err != nil {
		t.Fatalf("recovered %d items during unpacking: %v", n, err)
	}
	if err := os.Remove(filepath.Join(dir, item.Sources[0].Name)); err != nil {
		t.Fatal(err)
	}
	if n, err := lib.Reconcile(cat, snap); n != 1 || err != nil {
		t.Fatalf("recovered %d completed items: %v", n, err)
	}
	if in := lib.Get(item.ID); in == nil || len(in.Files) != 2 {
		t.Fatalf("collection recovered as %+v", in)
	}
}

// Removing an unpacked model leaves no empty folders behind, but keeps the
// models folder itself.
func TestRemoveUnpackedModel(t *testing.T) {
	l, _ := Open(t.TempDir())
	var files []File
	for _, rel := range []string{"content/models/voice-x/model.onnx", "content/models/voice-x/espeak-ng-data/voices/en", "content/models/voice-x/espeak-ng-data/en_dict"} {
		os.MkdirAll(filepath.Dir(l.Path(rel)), 0o755)
		os.WriteFile(l.Path(rel), []byte("x"), 0o644)
		files = append(files, File{Path: rel, Size: 1})
	}
	os.WriteFile(l.Path("content", "models", "other.gguf"), []byte("x"), 0o644)
	l.Put(&Installed{ID: "voice-x", Item: &catalog.Item{ID: "voice-x", Kind: catalog.KindModel}, Files: files})
	if err := l.Remove("voice-x"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.Path("content", "models", "voice-x")); !os.IsNotExist(err) {
		t.Errorf("the model's folder is still there: %v", err)
	}
	if _, err := os.Stat(l.Path("content", "models", "other.gguf")); err != nil {
		t.Error("removing one model touched another")
	}
}
