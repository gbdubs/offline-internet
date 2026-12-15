package workshop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/library"
)

func testManager(t *testing.T) (*Manager, Project) {
	t.Helper()
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := New(lib, func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("main")) })
	}, func() []Model { return nil }, nil)
	m.Home = t.TempDir()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0o644)
	p, err := m.AddFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m, p
}

func TestPackRoundTripAndUnsafePaths(t *testing.T) {
	dir, out := t.TempDir(), filepath.Join(t.TempDir(), "x.tar.zst")
	os.MkdirAll(filepath.Join(dir, "s"), 0o755)
	os.WriteFile(filepath.Join(dir, "s", "f"), []byte("hi"), 0o755)
	os.WriteFile(filepath.Join(dir, "._junk"), []byte("x"), 0o644)
	os.Symlink("s/f", filepath.Join(dir, "l"))
	if err := Pack(dir, out); err != nil {
		t.Fatal(err)
	}
	to := t.TempDir()
	if err := Unpack(out, to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "l")); string(b) != "hi" {
		t.Errorf("link: %q", b)
	}
	if _, err := os.Stat(filepath.Join(to, "._junk")); err == nil {
		t.Error("macOS sidecar was packed")
	}
}

func TestCheckpointChangesAndRestore(t *testing.T) {
	m, p := testManager(t)
	cp, err := m.Checkpoint(p.ID, "Start")
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(p.Path, "a.txt")
	os.WriteFile(f, []byte("one\nTWO\n"), 0o644)
	os.WriteFile(filepath.Join(p.Path, "new.txt"), []byte("n"), 0o644)
	ch, _, err := m.Changes(p.ID, cp.ID)
	if err != nil || len(ch) != 2 || ch[0].State != "changed" || ch[1].State != "added" {
		t.Fatalf("%+v %v", ch, err)
	}
	d, err := m.Diff(p.ID, cp.ID, "a.txt")
	var s strings.Builder
	for _, l := range d {
		s.WriteString(l.Op + l.Text + "|")
	}
	if err != nil || s.String() != " one|-two|+TWO|" {
		t.Errorf("%q %v", s.String(), err)
	}
	if err := m.Restore(p.ID, cp.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f); string(b) != "one\ntwo\n" {
		t.Errorf("restored %q", b)
	}
	if _, err := os.Stat(filepath.Join(p.Path, "new.txt")); err == nil {
		t.Error("added file survived")
	}
	if len(m.Checkpoints(p.ID)) != 2 {
		t.Error("restoring should save the replaced state first")
	}
	if err := m.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); err != nil {
		t.Error("removing an outside folder must leave its files alone")
	}
}

func TestPreviewCannotChangeAnything(t *testing.T) {
	m, _ := testManager(t)
	web := t.TempDir()
	os.WriteFile(filepath.Join(web, "index.html"), []byte("mine"), 0o644)
	h := m.PreviewHandler(web)
	cases := []struct {
		method, path string
		code         int
		body         string
	}{{"GET", "/index.html", 301, ""}, {"GET", "/", 200, "mine"}, {"GET", "/api/status", 200, "main"}, {"POST", "/api/remove", 403, "can't change"}, {"POST", "/api/saved/bookmarks", 403, "can't"}, {"POST", "/api/chat", 200, "main"}, {"POST", "/api/translate", 200, "main"}}
	for _, c := range cases {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.body) {
			t.Errorf("%s %s: %d %q", c.method, c.path, w.Code, w.Body.String())
		}
	}
}

func TestSandboxProfile(t *testing.T) {
	m, p := testManager(t)
	s, err := m.sandboxProfile([]string{p.Path}, nil, false)
	if err != nil || !strings.Contains(s, "(deny network*)") || !strings.Contains(s, "(deny file-write*)") {
		t.Fatalf("%v\n%s", err, s)
	}
	if s, _ := m.sandboxProfile(nil, nil, true); strings.Contains(s, "deny network") {
		t.Error("internet was requested")
	}
	if _, err := m.sandboxProfile([]string{`/tmp/a"b`}, nil, false); err == nil {
		t.Error("unsafe folder name accepted")
	}
}

func TestProjectsSurviveMovingTheLibrary(t *testing.T) {
	m, folder := testManager(t)
	id := "pcopy"
	files := m.Lib.Path("workshop", "projects", id)
	os.MkdirAll(filepath.Join(files, "scripts"), 0o755)
	os.WriteFile(filepath.Join(files, "scripts", "run.sh"), []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(files, "._junk"), []byte("x"), 0o644)
	if err := os.Symlink("scripts", filepath.Join(files, "link")); err != nil {
		t.Fatal(err)
	}
	if err := m.add(Project{ID: id, Name: "Copy", Path: "/Volumes/Gone/ark/workshop/projects/" + id, Kind: "ark"}); err != nil {
		t.Fatal(err)
	}

	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	to := lib.Path("workshop")
	if err := CopyData(m.Lib.Path("workshop"), to); err != nil {
		t.Fatal(err)
	}
	moved := New(lib, m.Main, m.Models, nil)
	p, err := moved.project(id)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(to, "projects", id); p.Path != want {
		t.Fatalf("path %s, want %s", p.Path, want)
	}
	fi, err := os.Stat(filepath.Join(p.Path, "scripts", "run.sh"))
	if err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("script lost its permissions: %v %v", fi, err)
	}
	if l, err := os.Readlink(filepath.Join(p.Path, "link")); err != nil || l != "scripts" {
		t.Fatalf("link %q %v", l, err)
	}
	if _, err := os.Stat(filepath.Join(p.Path, "._junk")); err == nil {
		t.Fatal("copied a Mac metadata file")
	}

	// A second copy must not overwrite work already on the destination.
	os.WriteFile(filepath.Join(p.Path, "mine.txt"), []byte("mine"), 0o644)
	if err := CopyData(m.Lib.Path("workshop"), to); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.Path, "mine.txt")); err != nil {
		t.Fatal("existing Workshop was replaced")
	}

	// A folder that has gone away stays listed and can still be removed.
	os.RemoveAll(folder.Path)
	if _, err := m.project(folder.ID); err == nil {
		t.Fatal("a missing folder was treated as usable")
	}
	if p, err := m.find(folder.ID); err != nil || !p.Missing {
		t.Fatalf("missing folder: %+v %v", p, err)
	}
	if err := m.Remove(folder.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEditorLauncherKeepsThePersonsSetup(t *testing.T) {
	m, p := testManager(t)
	file, err := m.editorLauncher(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "cd "+shellQuote(p.Path)) || !strings.Contains(string(b), "exec "+vimPath+" -u ") {
		t.Fatalf("launcher:\n%s", b)
	}
	vimrc := filepath.Join(m.Home, "editor", "vimrc")
	setup, err := os.ReadFile(vimrc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(setup), "nomodeline") {
		t.Fatal("files could run commands when opened")
	}
	os.WriteFile(vimrc, []byte("mine"), 0o644)
	if _, err := m.editorLauncher(p); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(vimrc); string(b) != "mine" {
		t.Fatal("the person's setup was replaced")
	}
}

func TestBundleIDIgnoresFileDates(t *testing.T) {
	f := filepath.Join(t.TempDir(), "b")
	os.WriteFile(f, []byte("bundle"), 0o644)
	a, err := bundleID("go", f)
	if err != nil {
		t.Fatal(err)
	}
	os.Chtimes(f, time.Unix(1, 0), time.Unix(1, 0))
	if b, _ := bundleID("go", f); b != a {
		t.Fatal("a copied bundle would be unpacked again")
	}
	os.WriteFile(f, []byte("bundle2"), 0o644)
	if b, _ := bundleID("go", f); b == a {
		t.Fatal("a new bundle would reuse the old tool")
	}
}

func TestStoppingARunLetsItCleanUp(t *testing.T) {
	done := filepath.Join(t.TempDir(), "cleaned")
	ready := done + ".ready"
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `trap 'echo ok > "$1"; exit 0' TERM; : > "$2"; while :; do sleep 0.05; done`, "sh", done, ready)
	stopGently(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	cmd.Wait()
	if _, err := os.Stat(done); err != nil {
		t.Fatal("the program was killed before it could clean up")
	}
}
