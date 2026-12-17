package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/gbdubs/offline-internet/internal/install"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
)

var errOffline = forbidden("Offline mode is on. Turn it off in More to use the internet.")

func (s *Server) offline() bool { return s.Lib.Settings().Offline }

// Internet operations are children of a single cancelable context. Closing
// it cancels active transfers synchronously, leaving local jobs untouched.
// Each new attempt (including a queued job) must acquire its own context.
func (s *Server) internetContext(parent context.Context) (context.Context, context.CancelFunc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.offline() {
		return nil, nil, errOffline
	}
	if err := parent.Err(); err != nil {
		return nil, nil, err
	}
	if s.internet == nil {
		s.internet, s.stopInternet = context.WithCancel(context.Background())
	}
	ctx, cancel := context.WithCancel(s.internet)
	stop := context.AfterFunc(parent, cancel)
	return ctx, func() { stop(); cancel() }, nil
}

func (s *Server) requiresInternet(j jobs.Info) bool {
	return j.Kind == "app-update" || j.Kind == "install" && !install.Bundled(s.catalog().Item(j.Key))
}

func (s *Server) apiOffline(w http.ResponseWriter, r *http.Request) (any, error) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost {
		var req struct {
			Offline *bool `json:"offline"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Offline == nil {
			return nil, errors.New("choose whether to use offline mode")
		}
		if err := s.setOffline(*req.Offline); err != nil {
			return nil, err
		}
	}
	return map[string]bool{"offline": s.offline()}, nil
}

func (s *Server) setOffline(offline bool) error {
	s.mu.Lock()
	err := s.Lib.UpdateSettings(func(st *library.Settings) { st.Offline = offline })
	if err == nil && offline && s.stopInternet != nil {
		s.stopInternet()
		s.internet, s.stopInternet = nil, nil
	}
	s.mu.Unlock()
	if err == nil && offline {
		for _, m := range []*jobs.Manager{s.Jobs, s.Land} {
			for _, j := range m.List() {
				if (j.State == jobs.Queued || j.State == jobs.Running) && s.requiresInternet(j) {
					m.Cancel(j.ID)
				}
			}
		}
	}
	return err
}
