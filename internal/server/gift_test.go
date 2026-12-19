package server

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/gbdubs/offline-internet/internal/library"
)

func TestGiftHandoff(t *testing.T) {
	root := t.TempDir()
	open := func() *Server {
		t.Helper()
		lib, err := library.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		s, err := New(lib)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	h := s.Handler()
	post := func(path string, data any, want int) {
		t.Helper()
		b, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		w := speechRequest(h, http.MethodPost, path, string(b), "127.0.0.1:5000")
		if w.Code != want {
			t.Fatalf("%s returned %d: %s", path, w.Code, w.Body)
		}
	}
	const prepare = "/api/setup/gift"
	const finish = "/api/setup/finish"
	const profiles = "/api/saved/profiles"
	confirmation := map[string]any{"confirm": true, "root": root}
	post(prepare, confirmation, 400) // empty
	const id = "ark-puzzles"
	if err := s.Lib.Put(&library.Installed{ID: id, Item: s.catalog().Item(id)}); err != nil {
		t.Fatal(err)
	}
	post(profiles, map[string]any{"name": "Reader", "color": "#aabbcc", "rename": true}, 200)
	post(profiles, map[string]any{"name": "Other"}, 200)
	if err := s.Saved.Visit("/files/help", "Help", ""); err != nil {
		t.Fatal(err)
	}
	private := []string{"user/profiles.json", "user/profiles/pa/notes.txt", "workshop/projects.json", "logs/test.log"}
	for _, path := range private[1:] {
		if err := library.WriteFileAtomic(s.Lib.Path(path), []byte("private")); err != nil {
			t.Fatal(err)
		}
	}
	post(prepare, map[string]string{"root": root}, 400)
	post(prepare, map[string]any{"root": "wrong", "confirm": true}, 400)
	s.giftMu.RLock()
	post(prepare, confirmation, 409)
	s.giftMu.RUnlock()
	if _, err := os.Stat(s.Lib.Path(private[0])); err != nil {
		t.Fatal(err)
	}
	post(prepare, confirmation, 200)
	post(profiles, map[string]any{"name": "Late write"}, 409)
	if w := speechRequest(h, http.MethodGet, profiles, "", "127.0.0.1:5000"); w.Code != 409 {
		t.Fatal("old profiles accessible during shutdown")
	}
	s.Shutdown()
	for _, path := range []string{"user", "workshop", "logs"} {
		if _, err := os.Stat(s.Lib.Path(path)); !os.IsNotExist(err) {
			t.Fatalf("%s survived or was restored on shutdown: %v", path, err)
		}
	}
	s = open()
	defer s.Shutdown()
	h = s.Handler()
	gift := s.Lib.Settings().Gift
	if gift == "" || s.Lib.Get(id) == nil || len(s.house.list) != 1 || s.house.list[0].Color != "" || s.house.list[0].Name != "Default" {
		t.Fatalf("bad handoff: %q %+v", gift, s.house.list)
	}
	done := map[string]string{"gift": gift}
	post(finish, done, 400)
	post(profiles, map[string]any{"name": "Default", "color": "#123456", "rename": true}, 200)
	post(finish, map[string]string{"gift": "old"}, 400)
	post(finish, done, 200)
	post(profiles, map[string]any{"name": "New reader"}, 200)
	again := open()
	defer again.Shutdown()
	if again.Lib.Settings().Gift != "" || len(again.house.list) != 2 || again.house.list[0].Color != "#123456" {
		t.Fatal("gift completion or profile changes did not persist")
	}
}
