package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
)

func speechRequest(h http.Handler, method, path, body, remote string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = remote
	req.Host = "127.0.0.1"
	if !strings.HasPrefix(remote, "127.") {
		req.Host = "192.168.1.5"
	}
	req.Header.Set("X-Ark", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestSpeechRoutes(t *testing.T) {
	h := newTestServer(t)
	local, phone := "127.0.0.1:5000", "192.168.1.20:5000"

	w := speechRequest(h, "GET", "/api/speech", "", local)
	var st struct {
		Rate float64 `json:"rate"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil || st.Rate != 1 {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}

	if w := speechRequest(h, "POST", "/api/speech/settings", `{"rate":1.5,"voice":"system:"}`, local); w.Code != 200 || !strings.Contains(w.Body.String(), `"rate":1.5`) {
		t.Errorf("settings: %d %s", w.Code, w.Body)
	}
	if w := speechRequest(h, "POST", "/api/speech/settings", `{"rate":9}`, local); w.Code != 400 {
		t.Errorf("a silly rate was accepted: %d", w.Code)
	}
	// Phones may listen and dictate, but not change the settings.
	if w := speechRequest(h, "POST", "/api/speech/settings", `{"rate":1}`, phone); w.Code != 403 {
		t.Errorf("phone changed speech settings: %d", w.Code)
	}
	if w := speechRequest(h, "POST", "/api/speech/say", `{"text":""}`, phone); w.Code != 400 || !strings.Contains(w.Body.String(), "nothing to read") {
		t.Errorf("phone say: %d %s", w.Code, w.Body)
	}
	if w := speechRequest(h, "POST", "/api/speech/transcribe", "not audio", phone); w.Code != 400 || !strings.Contains(w.Body.String(), "WAV") {
		t.Errorf("phone transcribe: %d %s", w.Code, w.Body)
	}
}

func TestSpeechSamplesServed(t *testing.T) {
	h := newTestServer(t)
	w := speechRequest(h, "GET", "/samples/samples.json", "", "127.0.0.1:5000")
	var sm struct {
		Voices map[string][]struct{ File string } `json:"voices"`
		Clips  []struct{ File string }            `json:"clips"`
		Wrote  map[string][]struct{ Text string } `json:"wrote"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &sm) != nil || len(sm.Voices) == 0 || len(sm.Clips) == 0 || len(sm.Wrote) == 0 {
		t.Fatalf("samples.json: %d", w.Code)
	}
	for _, v := range sm.Voices {
		for _, f := range v {
			if w := speechRequest(h, "GET", "/samples/"+f.File, "", "127.0.0.1:5000"); w.Code != 200 || w.Header().Get("Content-Type") != "audio/mp4" {
				t.Errorf("%s: %d %s", f.File, w.Code, w.Header().Get("Content-Type"))
			}
		}
	}
	// Every voice and dictation model in the catalog has samples; after adding
	// one, run `ark speech-samples LIBRARY web/samples` with it installed.
	snap, _ := catalog.LoadSnapshot(nil)
	cat, _ := catalog.Load("", snap)
	for _, it := range cat.Items {
		if it.Speech == nil {
			continue
		}
		if it.Speech.Task == "tts" && len(sm.Voices[it.ID]) != len(it.Speech.Voices) {
			t.Errorf("%s has %d voices but %d samples", it.ID, len(it.Speech.Voices), len(sm.Voices[it.ID]))
		}
		if it.Speech.Task == "stt" && sm.Wrote[it.ID] == nil {
			t.Errorf("%s has no dictation samples", it.ID)
		}
	}
	for id, wrote := range sm.Wrote {
		if len(wrote) != len(sm.Clips) {
			t.Errorf("%s wrote %d transcripts for %d clips", id, len(wrote), len(sm.Clips))
		}
	}
}
