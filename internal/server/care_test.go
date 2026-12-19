package server

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestUncleanShutdownFileCheck(t *testing.T) {
	for _, tc := range []struct {
		name, contents string
		wantProblems   int
	}{
		{name: "intact", contents: "abc"},
		{name: "damaged", contents: "xyz", wantProblems: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lib, err := library.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s, err := New(lib)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Shutdown()
			const path = "sample.txt"
			if err := os.MkdirAll(lib.Dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(lib.Path(path), []byte(tc.contents), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := lib.Put(&library.Installed{ID: "sample", Size: 3, Files: []library.File{{
				Path: path, Size: 3, SHA256: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
			}}}); err != nil {
				t.Fatal(err)
			}
			s.setUnclean(true)
			s.quickCheck()
			h := s.Handler()
			request := func(method, path, body string, dst any) {
				t.Helper()
				w := speechRequest(h, method, path, body, "127.0.0.1:5000")
				if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), dst) != nil {
					t.Fatalf("%s %s returned %d: %s", method, path, w.Code, w.Body)
				}
			}
			var status struct {
				Notices  []Notice `json:"notices"`
				Problems int      `json:"problems"`
			}
			request("GET", "/api/status", "", &status)
			if len(status.Notices) != 1 || status.Notices[0].Action != "check-files" {
				t.Fatalf("expected a file check action after startup, got %+v", status.Notices)
			}
			var started struct {
				OK    bool   `json:"ok"`
				JobID string `json:"jobId"`
			}
			request("POST", "/api/health/check", `{}`, &started)
			if !started.OK || started.JobID == "" {
				t.Fatalf("expected a verification job ID, got %+v", started)
			}
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
				job, ok := s.Land.Get(started.JobID)
				if ok && job.Kind == "verify" && job.State == jobs.Done {
					break
				}
				if !ok || job.State == jobs.Failed || time.Now().After(deadline) {
					t.Fatalf("verification job did not finish: %+v", job)
				}
			}
			request("GET", "/api/status", "", &status)
			if s.isUnclean() || status.Problems != tc.wantProblems || len(status.Notices) != tc.wantProblems {
				t.Fatalf("expected %d problems and the shutdown warning cleared, got %+v", tc.wantProblems, status)
			}
			if tc.wantProblems > 0 && (status.Notices[0].Label != "Review and repair" || status.Notices[0].Link != "#/care") {
				t.Fatalf("expected the repair notice, got %+v", status.Notices)
			}
		})
	}
}
