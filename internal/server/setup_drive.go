package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/gbdubs/offline-internet/internal/clone"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

// New libraries go in their own folder. Also recognize copies made with
// Copy to Drive, which puts the app at the root of a volume.
func setupDriveApp(volume string) string {
	for _, root := range []string{volume, filepath.Join(volume, "Ark")} {
		app := filepath.Join(root, clone.AppName)
		if real, err := filepath.EvalSymlinks(app); err != nil || real != app {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(app, "Contents", "Resources", "ark-server")); err == nil && fi.Mode().IsRegular() {
			return app
		}
	}
	return ""
}

func (s *Server) apiSetupDrive(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Dest   string `json:"dest"`
		Action string `json:"action"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Action != "prepare" && req.Action != "open" {
		return nil, errors.New("choose whether to set up or open Ark on the drive")
	}
	if filepath.Dir(req.Dest) != "/Volumes" || filepath.Clean(req.Dest) != req.Dest {
		return nil, errors.New("choose a connected removable drive")
	}
	real, err := filepath.EvalSymlinks(req.Dest)
	if err != nil || real != req.Dest {
		return nil, errors.New("connect the drive, then refresh the list")
	}
	if mount, internal, _ := sysinfo.VolumeAt(req.Dest); mount != req.Dest || internal {
		return nil, errors.New("choose a mounted removable drive")
	}
	app := setupDriveApp(req.Dest)
	if req.Action == "open" {
		if app == "" {
			return nil, errors.New("Ark.app isn't ready on that drive")
		}
		for _, j := range s.Jobs.List() {
			if j.Key == "clone:"+filepath.Dir(app) && (j.State == jobs.Queued || j.State == jobs.Running) {
				return nil, errors.New("wait until Ark finishes copying to the drive")
			}
		}
		if out, err := exec.CommandContext(r.Context(), "/usr/bin/open", "-n", app).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("couldn't open Ark on the drive: %s", out)
		}
		return map[string]bool{"opened": true}, nil
	}
	if app != "" {
		return nil, errors.New("Ark is already on that drive. Refresh the list to open it.")
	}
	if library.AppBundle() == "" {
		return nil, errors.New("open Ark.app to set up a new copy on a drive")
	}
	disk, err := sysinfo.DiskAt(req.Dest)
	if err != nil {
		return nil, err
	}
	if disk.ReadOnly {
		return nil, errors.New("that drive is read-only")
	}
	volume, err := os.Stat(req.Dest)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(req.Dest, "Ark")
	if _, err := os.Lstat(root); err == nil {
		return nil, errors.New("the drive already has a folder named Ark. Choose another drive or rename that folder in Finder.")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var created os.FileInfo
	j := s.Jobs.Submit("clone", "clone:"+root, "Set up Ark on "+filepath.Base(req.Dest), func(ctx context.Context, j *jobs.Job) error {
		if now, err := os.Stat(req.Dest); err != nil || !os.SameFile(volume, now) {
			return errors.New("reconnect the original drive before trying again")
		}
		if created == nil {
			if err := os.Mkdir(root, 0o755); err != nil {
				return err
			}
			fi, err := os.Lstat(root)
			if err != nil {
				return err
			}
			created = fi
		} else if now, err := os.Lstat(root); err != nil || !os.SameFile(created, now) {
			return errors.New("the new Ark folder has changed. Refresh the drive list to set up again.")
		}
		return clone.Run(ctx, s.Lib, root, nil, "Ark", false, j)
	})
	return map[string]string{"job": j.ID}, nil
}
