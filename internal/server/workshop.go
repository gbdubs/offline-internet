package server

import (
	"errors"
	"net/http"
	"os/exec"
	"strings"

	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
	"github.com/gbdubs/offline-internet/internal/workshop"
)

func (s *Server) newWorkshop() *workshop.Manager {
	return workshop.New(s.Lib, s.Handler, s.workshopModels, s.LLM.Stop)
}

func workshopContext() int {
	ctx := 32768
	if ram := int(sysinfo.MemoryBytes() >> 30); ram > 0 && ram < 16 {
		ctx = 16384
	}
	return ctx
}

// workshopModels offers installed models, sized to leave this Mac usable.
func (s *Server) workshopModels() []workshop.Model {
	ctx := workshopContext()
	out := []workshop.Model{}
	for _, m := range s.LLM.Models() {
		if m.Weights != "" {
			out = append(out, workshop.Model{ID: m.ID, Title: m.Title, Path: m.Weights, Fits: m.Fits, Context: ctx})
		}
	}
	return out
}

func (s *Server) projectView(p workshop.Project) map[string]any {
	preview, run := s.Workshop.URLs(p.ID)
	return map[string]any{"project": p, "task": s.Workshop.TaskFor(p.ID), "preview": preview, "run": run}
}

func (s *Server) apiWorkshop(w http.ResponseWriter, r *http.Request) (any, error) {
	ok, why := s.Workshop.Available()
	list := []map[string]any{}
	for _, p := range s.Workshop.Projects() {
		list = append(list, s.projectView(p))
	}
	return map[string]any{"available": ok, "reason": why, "projects": list, "models": s.workshopModels()}, nil
}

func (s *Server) apiWorkshopCreate(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.Workshop.CreateCopy(req.Name)
}

// apiWorkshopFolder lets someone pick any folder to work on.
func (s *Server) apiWorkshopFolder(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Path == "" {
		out, err := exec.CommandContext(r.Context(), "/usr/bin/osascript", "-e", `POSIX path of (choose folder with prompt "Choose a project folder")`).Output()
		if err != nil {
			return map[string]bool{"cancelled": true}, nil
		}
		req.Path = strings.TrimSpace(string(out))
	}
	return s.Workshop.AddFolder(req.Path)
}

func (s *Server) apiWorkshopProject(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	for _, p := range s.Workshop.Projects() {
		if p.ID == id {
			v := s.projectView(p)
			v["checkpoints"] = s.Workshop.Checkpoints(id)
			if p.Missing { // still shown, so it can be removed
				v["changes"], v["base"] = []workshop.Change{}, ""
				return v, nil
			}
			changes, base, err := s.Workshop.Changes(id, r.URL.Query().Get("base"))
			if err != nil {
				return nil, err
			}
			v["changes"], v["base"] = changes, base
			return v, nil
		}
	}
	return nil, errors.New("that project no longer exists")
}

func (s *Server) apiWorkshopDiff(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	lines, err := s.Workshop.Diff(r.PathValue("id"), q.Get("base"), q.Get("file"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"lines": lines}, nil
}

func (s *Server) apiWorkshopAction(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		llm.ModelChoice
		Internet   bool   `json:"internet"`
		Label      string `json:"label"`
		Checkpoint string `json:"checkpoint"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	m := s.Workshop
	var err error
	switch r.PathValue("action") {
	case "editor":
		err = m.OpenEditor(id)
	case "pi":
		if req.Internet && s.offline() {
			return nil, errOffline
		}
		if req.Model != "" && !req.LoadAnyway {
			models := s.LLM.Models()
			for _, model := range models {
				if model.ID == req.Model && model.Weights != "" {
					if warning := llm.CheckMemory(model, models, workshopContext()); warning != nil {
						return map[string]any{"memory": warning}, nil
					}
				}
			}
		}
		err = m.OpenPi(id, req.Model, req.Internet)
	case "preview":
		url, e := m.Preview(id)
		return map[string]string{"url": url}, e
	case "check":
		err = m.Check(id)
	case "build":
		err = m.BuildAndRun(id)
	case "stop":
		m.Stop(id)
	case "checkpoint":
		_, err = m.Checkpoint(id, req.Label)
	case "restore":
		err = m.Restore(id, req.Checkpoint)
	case "remove":
		err = m.Remove(id)
	default:
		return nil, errors.New("unknown action")
	}
	return map[string]bool{"ok": err == nil}, err
}
