package clone

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
)

func fakeItem(t *testing.T, lib *library.Library, id, kind string, required bool, files map[string]string) {
	t.Helper()
	in := &library.Installed{ID: id, Item: &catalog.Item{ID: id, Title: id, Kind: kind, Required: required}}
	for rel, content := range files {
		p := lib.Path(rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		in.Files = append(in.Files, library.File{Path: rel, Size: int64(len(content))})
	}
	if err := lib.Put(in); err != nil {
		t.Fatal(err)
	}
}

func runJob(t *testing.T, fn func(ctx context.Context, j *jobs.Job) error) jobs.Info {
	t.Helper()
	m := jobs.NewManager(1)
	j := m.Submit("clone", "k", "t", fn)
	for i := 0; i < 500; i++ {
		info, _ := m.Get(j.ID)
		if info.State == jobs.Done || info.State == jobs.Failed {
			return info
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not finish")
	return jobs.Info{}
}

func TestCloneSubset(t *testing.T) {
	src, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeItem(t, src, "tool-kiwix", catalog.KindTool, true, map[string]string{"bin/darwin-arm64/kiwix-serve": "binary"})
	fakeItem(t, src, "wiki", catalog.KindZIM, false, map[string]string{"content/zim/wiki.zim": "wikipedia!"})
	fakeItem(t, src, "maps", catalog.KindZIM, false, map[string]string{"content/zim/maps.zim": "maps!!"})

	private := "user/profiles/p1/manuals.json"
	if err := library.WriteFileAtomic(src.Path(private), []byte("personal notes")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "Ark")
	os.MkdirAll(dest, 0o755)
	plan, err := MakePlan(src, dest, []string{"wiki"})
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(len("binary") + len("wikipedia!")); plan.Bytes != want || !plan.Fits || len(plan.Blockers) != 0 {
		t.Fatalf("plan %+v, want %d bytes and no blockers", plan, want)
	}
	info := runJob(t, func(ctx context.Context, j *jobs.Job) error {
		return Run(ctx, src, dest, []string{"wiki"}, "Friend's Ark", false, j)
	})
	if info.State != jobs.Done {
		t.Fatalf("clone failed: %s", info.Error)
	}
	dst, err := library.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst.Path(private)); !os.IsNotExist(err) {
		t.Fatal("personal manuals copied to another person")
	}
	if dst.Get("wiki") == nil || dst.Get("tool-kiwix") == nil || dst.Get("maps") != nil {
		t.Fatalf("wrong items cloned: %+v", dst.List())
	}
	if dst.Name() != "Friend's Ark" {
		t.Errorf("name %q", dst.Name())
	}
	if b, _ := os.ReadFile(dst.Path("content/zim/wiki.zim")); string(b) != "wikipedia!" {
		t.Errorf("content %q", b)
	}
	if fi, _ := os.Stat(dst.Path("bin/darwin-arm64/kiwix-serve")); fi == nil || fi.Mode()&0o111 == 0 {
		t.Error("tool should be executable")
	}
	start, err := os.ReadFile(filepath.Join(dest, "Start Here.txt"))
	if err != nil || !strings.Contains(string(start), "Ark.app") || strings.Contains(strings.ToLower(string(start)), "phone") {
		t.Errorf("unexpected drive instructions: %q, %v", start, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "For Android")); !os.IsNotExist(err) {
		t.Errorf("unexpected Android installer folder: %v", err)
	}
	// A second plan to the same destination has nothing left to copy.
	plan2, _ := MakePlan(src, dest, []string{"wiki"})
	if plan2.Bytes != 0 {
		t.Errorf("re-plan should skip copied files, got %d bytes", plan2.Bytes)
	}
}

func TestOldDriveSkipsInstallers(t *testing.T) {
	src, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const file = "content/apps/old.apk"
	fakeItem(t, src, "old", "app", false, map[string]string{file: "installer"})
	fakeItem(t, src, "wiki", catalog.KindZIM, false, map[string]string{"content/zim/wiki.zim": "book"})
	override := `{"version":1,"items":[{"id":"old","kind":"app"},{"id":"wiki","kind":"zim"}],
		"presets":[{"id":"all","items":["old","wiki"]}]}`
	if err := os.WriteFile(src.Path("catalog.json"), []byte(override), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(src.Path("catalog.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if cat.Item("old") != nil || cat.Item("wiki") == nil || len(cat.Items) != 1 {
		t.Fatal("expected only the book in the catalog")
	}
	if p := cat.Preset("all"); p == nil || len(p.Items) != 1 || p.Items[0] != "wiki" {
		t.Fatalf("unexpected preset: %+v", p)
	}
	if items := src.List(); len(items) != 1 || items[0].ID != "wiki" {
		t.Fatalf("unexpected inventory: %v", items)
	}
	if _, _, err := ops(src, t.TempDir(), []string{"old"}); err == nil {
		t.Fatal("old installer was selectable for copying")
	}
	if b, err := os.ReadFile(src.Path(file)); err != nil || string(b) != "installer" {
		t.Fatal("original installer changed")
	}
}

func TestCloneRefusesSelf(t *testing.T) {
	root := t.TempDir()
	src, _ := library.Open(root)
	fakeItem(t, src, "wiki", catalog.KindZIM, false, map[string]string{"content/zim/wiki.zim": "x"})
	plan, err := MakePlan(src, root, []string{"wiki"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) == 0 {
		t.Error("cloning onto the source drive should be blocked")
	}
}

func TestInstallIncomingAppReplacesWholeBundle(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Ark.app/Contents/old-only", "stale")
	write("Ark.app/Contents/shared", "old")
	write(incomingApp+"/Contents/shared", "new")
	if err := installIncomingApp(root); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "Ark.app/Contents/shared")); string(b) != "new" {
		t.Errorf("shared file = %q", b)
	}
	if _, err := os.Stat(filepath.Join(root, "Ark.app/Contents/old-only")); !os.IsNotExist(err) {
		t.Error("file from the old build survived")
	}
	for _, leftover := range []string{incomingApp, ".Ark.app.old"} {
		if _, err := os.Stat(filepath.Join(root, leftover)); !os.IsNotExist(err) {
			t.Errorf("%s left behind", leftover)
		}
	}
}

func TestFilesystemJunk(t *testing.T) {
	for name, want := range map[string]bool{"._Info.plist": true, ".__CodeSignature": true, ".DS_Store": true, "Info.plist": false, "_CodeSignature": false, "ark-server": false} {
		if got := isFilesystemJunk(name); got != want {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
}

func TestGiftCopy(t *testing.T) {
	src, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeItem(t, src, "book", catalog.KindZIM, false, map[string]string{"content/zim/book.zim": "a book"})
	const personal = "user/profiles.json"
	if err := library.WriteFileAtomic(src.Path(personal), []byte("source")); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := os.MkdirAll(TargetRoot(dest), 0755); err != nil {
		t.Fatal(err)
	}
	copyGift := func(ids ...string) error {
		return RunCopy(context.Background(), src, dest, ids, "Gift", false, true, &jobs.Job{})
	}
	if err := copyGift(); err == nil {
		t.Fatal("empty gift accepted")
	}
	if err := copyGift("book"); err != nil {
		t.Fatal(err)
	}
	dst, err := library.Open(TargetRoot(dest))
	if err != nil {
		t.Fatal(err)
	}
	if dst.Settings().Gift == "" || dst.Get("book") == nil || src.Settings().Gift != "" {
		t.Fatal("expected gift only on destination")
	}
	if _, err := os.Stat(dst.Path(personal)); !os.IsNotExist(err) {
		t.Fatal("personal data copied")
	}
	if err := library.WriteFileAtomic(dst.Path(personal), []byte("destination")); err != nil {
		t.Fatal(err)
	}
	if err := copyGift("book"); err == nil {
		t.Fatal("gift silently merged with existing profiles")
	}
	for lib, want := range map[*library.Library]string{src: "source", dst: "destination"} {
		if b, err := os.ReadFile(lib.Path(personal)); err != nil || string(b) != want {
			t.Fatalf("expected %s data to survive: %q, %v", want, b, err)
		}
	}
}
