package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSheetRoutesAreMacOnly(t *testing.T) {
	h := newTestServer(t)
	call := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Host = "localhost"
		req.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	var saved struct{ ID, Title string }
	if err := json.Unmarshal([]byte(call("POST", "/api/saved/sheets", `{"title":"Pantry","text":"rice = 1 kg"}`, 200)), &saved); err != nil || saved.ID == "" {
		t.Fatal(saved, err)
	}
	var list struct{ Sheets []struct{ ID, Text string } }
	json.Unmarshal([]byte(call("GET", "/api/saved/sheets", "", 200)), &list)
	if len(list.Sheets) != 1 || list.Sheets[0].Text != "rice = 1 kg" {
		t.Fatalf("%+v", list)
	}
	call("POST", "/api/saved/sheets", `{"id":"sheet-nope","text":"x"}`, 400)
	if code := do(h, "GET", "/api/saved/sheets", "192.168.1.2:3333", "192.168.1.1", false); code != 403 {
		t.Errorf("remote client read sheets: %d", code)
	}
	if code := do(h, "POST", "/api/saved/sheets", "192.168.1.2:3333", "192.168.1.1", true); code != 403 {
		t.Errorf("remote client saved a sheet: %d", code)
	}
	var folder struct{ ID string }
	json.Unmarshal([]byte(call("POST", "/api/saved/sheets/folders", `{"name":"Trip"}`, 200)), &folder)
	call("POST", "/api/saved/sheets/move", `{"id":"`+saved.ID+`","folder":"`+folder.ID+`"}`, 200)
	call("POST", "/api/saved/sheets/rename", `{"id":"`+saved.ID+`","title":"Food"}`, 200)
	call("POST", "/api/saved/sheets/copy", `{"id":"`+saved.ID+`"}`, 200)
	var all struct {
		Sheets  []struct{ Title, Folder string }
		Folders []struct{ ID, Name string }
	}
	json.Unmarshal([]byte(call("GET", "/api/saved/sheets", "", 200)), &all)
	if len(all.Sheets) != 2 || all.Sheets[0].Folder != folder.ID || len(all.Folders) != 1 || all.Folders[0].Name != "Trip" {
		t.Fatalf("%+v", all)
	}
	if code := do(h, "POST", "/api/saved/sheets/folders", "192.168.1.2:3333", "192.168.1.1", true); code != 403 {
		t.Errorf("remote client made a folder: %d", code)
	}
	call("POST", "/api/saved/sheets/folders/remove", `{"id":"`+folder.ID+`"}`, 200)
	call("POST", "/api/saved/sheets/remove", `{"id":"`+saved.ID+`"}`, 200)
	call("POST", "/api/saved/sheets/remove", `{"id":"`+saved.ID+`"}`, 400)
}
