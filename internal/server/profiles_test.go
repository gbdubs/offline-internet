package server

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

func TestProfilesAcrossUpgradeAndRestart(t *testing.T) {
	root := t.TempDir()
	lib, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	old := userdata.Open(lib.Path("user"))
	if _, err := old.SaveBookmark(userdata.Bookmark{Title: "Legacy", Link: "/files/docs/book.pdf"}); err != nil {
		t.Fatal(err)
	}
	if err := old.SaveConversation(userdata.Conversation{ConversationInfo: userdata.ConversationInfo{ID: "chat-before", Title: "Legacy"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := old.SaveMap(userdata.Map{MapInfo: userdata.MapInfo{Name: "Legacy"}}); err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	call := func(id, path, body string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Host = "localhost"
		req.Header.Set("X-Ark", "1")
		req.Header.Set("X-Ark-Profile", id)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d %s", id, path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	const profiles = "/api/saved/profiles"
	const editor = "/api/saved/documents/edit"
	var defaultStyle *profileWindow
	checkProfiles := func(name, color string, style *profileWindow) {
		t.Helper()
		var rows []profile
		if err := json.Unmarshal([]byte(call("", profiles, "", 200)), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0].Color != "" || rows[1].Name != name || rows[1].Color != color ||
			!reflect.DeepEqual(rows[0].Window, defaultStyle) || !reflect.DeepEqual(rows[1].Window, style) {
			t.Fatalf("unexpected profiles: %+v", rows)
		}
	}
	var p profile
	if err := json.Unmarshal([]byte(call("", profiles, `{"name":"Sam"}`, 200)), &p); err != nil || p.ID == "" {
		t.Fatal(p, err)
	}
	checkProfiles("Sam", "", nil)
	call(p.ID, profiles, `{"name":"Sam","color":"#CA7733","rename":true}`, 200)
	style := &profileWindow{Color: "#5fabcd", Shade: "bold", Pattern: "waves", HideOutline: new(true)}
	call(p.ID, profiles, `{"name":"Sam","window":{"color":"#5FABCD","shade":"bold","pattern":"waves","hideOutline":true},"rename":true}`, 200)
	call(p.ID, profiles, `{"name":"Sammy","rename":true}`, 200)
	call(p.ID, profiles, `{"name":"Other","window":{"color":"red","shade":"bold","pattern":"waves"},"rename":true}`, 400)
	call(p.ID, profiles, `{"name":"Other","window":{"color":"#123456","shade":"extra","pattern":"dots"},"rename":true}`, 400)
	call(p.ID, profiles, `{"name":"Other","window":{"color":"#123456","shade":"soft","pattern":"unknown"},"rename":true}`, 400)
	call(p.ID, profiles, `{"name":"Other","color":"red","rename":true}`, 400)
	checkProfiles("Sammy", "#ca7733", style)
	call("", profiles, `{"name":"sammy"}`, 400)
	call("", profiles, `{"name":"Default","window":{"hideOutline":false},"rename":true}`, 200)
	defaultStyle = &profileWindow{HideOutline: new(false)}
	call("missing", editor, "", 400)
	call(p.ID, "/api/saved/history/settings", `{"keep":false}`, 200)
	call("default", "/api/saved/history", `{"link":"/files/docs/book.pdf","title":"Legacy"}`, 200)
	call(p.ID, "/api/saved/history", `{"link":"/files/docs/book.pdf","title":"Hidden"}`, 200)
	var book struct{ ID string }
	if err := json.Unmarshal([]byte(call(p.ID, editor, `{"kind":"document","name":"Field book","blocks":[],"print":{"paper":"A4"}}`, 200)), &book); err != nil || book.ID == "" {
		t.Fatal(book, err)
	}
	call(p.ID, editor, `{"name":"Invalid"}`, 400)
	readBook := editor + "?id=" + book.ID
	call("", readBook, "", 400)
	var file struct{ Asset string }
	if err := json.Unmarshal([]byte(call(p.ID, "/api/saved/assets", "my spare parts", 200)), &file); err != nil {
		t.Fatal(err)
	}
	asset := "/api/saved/assets/" + file.Asset
	call("", asset, "", 404)
	for _, path := range []string{profiles, editor, asset + "?profile=" + p.ID, "/api/conversations/events", "/api/maps"} {
		if code := do(handler, "GET", path, "192.168.1.2:3333", "192.168.1.1", false); code != 403 {
			t.Errorf("remote client got %d for %s", code, path)
		}
	}
	s.flushProfiles()
	s, err = New(lib)
	if err != nil {
		t.Fatal(err)
	}
	handler = s.Handler()
	for _, path := range []string{"/api/saved/bookmarks", "/api/maps", "/api/conversations", "/api/saved/history"} {
		if !strings.Contains(call("", path, "", 200), "Legacy") || strings.Contains(call(p.ID, path, "", 200), "Legacy") {
			t.Errorf("profile mix-up at %s", path)
		}
	}
	if got := call(p.ID, "/api/saved/history", "", 200); strings.Contains(got, "Hidden") || !strings.Contains(got, `"keep":false`) {
		t.Error(got)
	}
	checkProfiles("Sammy", "#ca7733", style)
	call(p.ID, profiles, `{"name":"Sammy","color":"","rename":true}`, 200)
	checkProfiles("Sammy", "", style)
	call(p.ID, profiles, `{"name":"Sammy","window":{"hideOutline":true},"rename":true}`, 200)
	checkProfiles("Sammy", "", &profileWindow{HideOutline: new(true)})
	call(p.ID, profiles, `{"name":"Sammy","window":{},"rename":true}`, 200)
	checkProfiles("Sammy", "", nil)
	if got := call(p.ID, readBook, "", 200); !strings.Contains(got, "Field book") || !strings.Contains(got, "A4") {
		t.Error(got)
	}
	if got := call("", asset+"?profile="+p.ID, "", 200); got != "my spare parts" {
		t.Error(got)
	}
}
