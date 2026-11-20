package clone

import (
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
)

func byID(items []*LandItem) map[string]*LandItem {
	m := map[string]*LandItem{}
	for _, it := range items {
		m[it.ID] = it
	}
	return m
}

func TestSuggestPrioritisesAndRespectsLimits(t *testing.T) {
	items := []*LandItem{
		{ID: "big", Status: StatusNew, Remaining: 90},
		{ID: "small", Status: StatusNew, Remaining: 5},
		{ID: "med", Category: "medical", Essential: true, Status: StatusNew, Remaining: 40},
		{ID: "half", Status: StatusPartial, Remaining: 10},
		{ID: "wiki-text", Group: "wiki", Essential: true, Status: StatusNew, Remaining: 20},
		{ID: "wiki-pics", Group: "wiki", Essential: true, Status: StatusNew, Remaining: 60},
		{ID: "ai-xl", isModel: true, minRAM: 64, Status: StatusNew, Remaining: 1},
		{ID: "ai-m", isModel: true, minRAM: 16, Status: StatusNew, Remaining: 8},
		{ID: "ai-s", isModel: true, minRAM: 8, Status: StatusNew, Remaining: 3},
		{ID: "done", Status: StatusLanded},
	}
	suggest(items, 90, LandOptions{RAMGB: 32})
	m := byID(items)
	for _, id := range []string{"half", "med", "wiki-text", "ai-m", "small"} {
		if !m[id].Suggested {
			t.Errorf("%s should be suggested (%s)", id, m[id].Reason)
		}
	}
	for _, id := range []string{"big", "wiki-pics", "ai-xl", "ai-s", "done"} {
		if m[id].Suggested {
			t.Errorf("%s should not be suggested", id)
		}
	}
	if !strings.Contains(m["ai-xl"].Reason, "64 GB") || !strings.Contains(m["wiki-pics"].Reason, "instead") {
		t.Errorf("reasons: %q / %q", m["ai-xl"].Reason, m["wiki-pics"].Reason)
	}
}

func TestSuggestSkipsAIOnUnsupportedMacAndCoveredItems(t *testing.T) {
	items := []*LandItem{
		{ID: "all", Covers: []string{"shelf"}, Status: StatusNew, Remaining: 10},
		{ID: "shelf", Status: StatusNew, Remaining: 1},
		{ID: "ai", isModel: true, Status: StatusNew, Remaining: 1},
	}
	suggest(items, 100, LandOptions{AIUnsupported: true})
	m := byID(items)
	if !m["all"].Suggested || m["shelf"].Suggested || m["ai"].Suggested {
		t.Errorf("all=%v shelf=%v ai=%v", m["all"].Suggested, m["shelf"].Suggested, m["ai"].Suggested)
	}
}

func runJobLand(t *testing.T, src, landed *library.Library, id string) string {
	t.Helper()
	info := runJob(t, func(ctx context.Context, j *jobs.Job) error { return LandOne(ctx, src, landed, id, j) })
	return info.Error
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestLandPlanStatusesAndIncrementalLanding(t *testing.T) {
	src, _ := library.Open(t.TempDir())
	landed, _ := library.Open(filepath.Join(t.TempDir(), "Ark"))
	add := func(lib *library.Library, id, version string, files map[string]string) {
		in := &library.Installed{ID: id, Version: version, Item: &catalog.Item{ID: id, Title: id, Kind: catalog.KindZIM}}
		for rel, c := range files {
			os.MkdirAll(filepath.Dir(lib.Path(rel)), 0o755)
			os.WriteFile(lib.Path(rel), []byte(c), 0o644)
			in.Files = append(in.Files, library.File{Path: rel, Size: int64(len(c)), SHA256: sum(c)})
		}
		if err := lib.Put(in); err != nil {
			t.Fatal(err)
		}
	}
	add(src, "same", "1", map[string]string{"content/zim/same.zim": "same"})
	add(landed, "same", "1", map[string]string{"content/zim/same.zim": "same"})
	add(src, "fresh", "1", map[string]string{"content/zim/fresh.zim": "brand new"})
	add(src, "newer", "2", map[string]string{"content/zim/newer-2.zim": "version two"})
	add(landed, "newer", "1", map[string]string{"content/zim/newer-1.zim": "version one"})
	add(src, "stale", "1", map[string]string{"content/zim/stale-1.zim": "old"})
	add(landed, "stale", "2", map[string]string{"content/zim/stale-2.zim": "new"})
	add(landed, "mine", "1", map[string]string{"content/zim/mine.zim": "mine"})

	plan, err := MakeLandPlan(src, landed, LandOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m := byID(plan.Items)
	want := map[string]string{"same": StatusLanded, "fresh": StatusNew, "newer": StatusUpdate, "stale": StatusLandedNewer, "mine": StatusLandedOnly}
	for id, st := range want {
		if m[id].Status != st {
			t.Errorf("%s: status %s, want %s", id, m[id].Status, st)
		}
	}
	if len(plan.Cleanup) != 1 || plan.Cleanup[0].ID != "newer" || plan.Cleanup[0].Kind != "old-version" {
		t.Errorf("cleanup %+v", plan.Cleanup)
	}

	for _, id := range []string{"fresh", "newer"} {
		info := runJobLand(t, src, landed, id)
		if info != "" {
			t.Fatalf("%s: %s", id, info)
		}
	}
	if _, err := os.Stat(landed.Path("content/zim/newer-1.zim")); !os.IsNotExist(err) {
		t.Error("old version should be gone after updating")
	}
	plan, _ = MakeLandPlan(src, landed, LandOptions{})
	m = byID(plan.Items)
	if m["fresh"].Status != StatusLanded || m["newer"].Status != StatusLanded {
		t.Errorf("after landing: fresh=%s newer=%s", m["fresh"].Status, m["newer"].Status)
	}
}

func TestCopyVerifiedResumesAndDetectsDamage(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("ark", 12<<20) // 36 MB
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "out", "dst")
	os.WriteFile(src, []byte(content), 0o644)
	op := copyOp{src: src, dst: dst, size: int64(len(content)), sha256: sum(content)}

	ctx, cancel := context.WithCancel(context.Background())
	err := copyVerified(ctx, op, func(n int64) { cancel() })
	if !errors.Is(err, context.Canceled) && err != nil {
		t.Fatal(err)
	}
	if err == nil {
		t.Skip("finished before cancellation")
	}
	if partSize(dst) == 0 {
		t.Fatal("partial copy should be kept")
	}
	// Simulate an unplug: bytes after the checkpoint exist but are garbage.
	f, _ := os.OpenFile(dst+landingSuffix, os.O_WRONLY|os.O_APPEND, 0)
	f.Write(make([]byte, 1<<20))
	f.Close()
	if err := copyVerified(context.Background(), op, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != content {
		t.Error("resumed copy differs")
	}
	if partSize(dst) != 0 {
		t.Error("partial file left behind")
	}

	bad := op
	bad.dst, bad.sha256 = dst+"2", strings.Repeat("0", 64)
	if err := copyVerified(context.Background(), bad, func(int64) {}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("want checksum error, got %v", err)
	}
	if partSize(bad.dst) != 0 {
		t.Error("damaged copy should be discarded")
	}
}

func TestResumeRecoversFromALyingCheckpoint(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("data", 1<<20)
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	os.WriteFile(src, []byte(content), 0o644)
	// The checkpoint claims good bytes, but the file holds zeros.
	h := sha256.New()
	h.Write(make([]byte, 1000))
	state, _ := h.(encoding.BinaryMarshaler).MarshalBinary()
	b, _ := json.Marshal(checkpoint{Offset: 1000, Hash: state})
	os.WriteFile(dst+landingSuffix, make([]byte, 1000), 0o644)
	os.WriteFile(checkpointPath(dst), b, 0o644)
	if err := copyVerified(context.Background(), copyOp{src: src, dst: dst, size: int64(len(content)), sha256: sum(content)}, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); string(got) != content {
		t.Error("wrong content")
	}
}

func TestRemoveLandedPartialKeepsOtherFiles(t *testing.T) {
	src, _ := library.Open(t.TempDir())
	landed, _ := library.Open(filepath.Join(t.TempDir(), "Ark"))
	fakeItem(t, src, "a", catalog.KindZIM, false, map[string]string{"content/zim/a.zim": "aaaa"})
	fakeItem(t, src, "b", catalog.KindZIM, false, map[string]string{"content/zim/b.zim": "bbbb"})
	os.MkdirAll(landed.Path("content/zim"), 0o755)
	for _, n := range []string{"a.zim", "b.zim", "gone.zim"} {
		os.WriteFile(landed.Path("content/zim", n)+landingSuffix, []byte("x"), 0o644)
	}
	os.WriteFile(landed.Path("content/zim", "._a.zim")+landingSuffix, []byte("x"), 0o644)
	if err := RemoveLanded(src, landed, "a", "partial"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveLanded(src, landed, orphansID, "partial"); err != nil {
		t.Fatal(err)
	}
	left := landingFiles(landed)
	if len(left) != 1 || left["content/zim/b.zim"] == 0 {
		t.Errorf("left: %v", left)
	}
}
