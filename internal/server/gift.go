package server

import (
	"errors"
	"net/http"
	"os"
	"slices"

	"github.com/gbdubs/offline-internet/internal/library"
)

// The request guard excludes writes and flushes until the old server quits.
// In particular, no open tab can put a previous profile's history back.
func (s *Server) apiPrepareGift(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Confirm bool
		Root    string
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if !req.Confirm || req.Root != s.Lib.Root || s.Lib.Settings().Gift != "" {
		return nil, errors.New("confirm erasing personal data on this Ark")
	}
	if !slices.ContainsFunc(s.Lib.List(), func(in *library.Installed) bool { return in.Item != nil && !in.Item.Required }) {
		return nil, errors.New("add content before preparing a gift")
	}
	if disk, err := s.Lib.Disk(); err != nil || disk.ReadOnly || s.isDriveMissing() {
		return nil, errors.New("reconnect the drive and make sure it is writable")
	}
	if err := s.Lib.CheckGift(false); err != nil {
		return nil, err
	}
	if s.Jobs.Active() || s.Land.Active() {
		return nil, errors.New("wait for downloads and copies to finish")
	}
	for _, project := range s.Workshop.Projects() {
		if task := s.Workshop.TaskFor(project.ID); task != nil && task.State == "running" {
			return nil, errors.New("wait for Workshop tasks to finish")
		}
	}
	s.house.mu.Lock()
	defer s.house.mu.Unlock()
	for _, p := range s.house.open {
		p.chats.mu.Lock()
		busy := p.chats.current != "" || len(p.chats.queue) != 0
		p.chats.mu.Unlock()
		if busy {
			return nil, errors.New("wait for the assistant to finish answering")
		}
	}
	s.Workshop.StopAll()
	for _, dir := range []string{"logs", "workshop", "user"} {
		if err := os.RemoveAll(s.Lib.Path(dir)); err != nil {
			return nil, err
		}
	}
	s.Lib.ReclaimSpace()
	s.handedOff = true
	if err := s.Lib.MarkGift(); err != nil {
		return nil, errors.New("personal data erased but gift setup could not be saved. Quit and reopen Ark before trying again")
	}
	s.quitSoon()
	return true, nil
}

func (s *Server) apiFinishGift(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Gift string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	s.house.mu.Lock()
	defer s.house.mu.Unlock()
	if req.Gift == "" || s.Lib.Settings().Gift != req.Gift {
		return nil, errors.New("this gift is no longer pending. Reopen Ark")
	}
	if s.house.list[0].Color == "" {
		return nil, errors.New("choose a profile color first")
	}
	return true, s.Lib.UpdateSettings(func(st *library.Settings) { st.Gift = "" })
}
