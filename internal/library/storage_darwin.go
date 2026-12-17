package library

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

func imageCommand(args ...string) error {
	out, err := exec.Command("/usr/bin/hdiutil", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Publish only after copying and flushing an existing plain library. Never
// replace or remove that folder, even if the conversion is interrupted.
func (l *Library) createBundle(path string, size int64) error {
	stage, err := os.MkdirTemp(l.Root, ".ark-setup-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(stage)
		}
	}()
	tmp := filepath.Join(stage, bundleName)
	// 8 MiB bands for USB sticks. Scale up to keep the bands directory
	// below FAT32's 65,534 entries even on multi-terabyte volumes.
	bandMiB := max(int64(8), (size>>20)/32768+1)
	sectors := bandMiB * 2048
	if err := imageCommand("create", "-quiet", "-size", fmt.Sprintf("%dm", size>>20),
		"-layout", "NONE", "-type", "SPARSEBUNDLE", "-fs", "HFS+J",
		"-imagekey", fmt.Sprintf("sparse-band-size=%d", sectors), "-volname", "Ark Library", tmp); err != nil {
		return err
	}
	if _, err := os.Stat(l.Dir); err == nil {
		staging := &Library{}
		if err := staging.mountBundle(tmp, false); err != nil {
			return err
		}
		err = os.CopyFS(staging.Dir, os.DirFS(l.Dir))
		if closeErr := staging.Close(); closeErr != nil {
			// Do not remove a backing image that macOS is still using.
			cleanup = false
			return closeErr
		}
		if err != nil {
			return err
		}
		l.notice = "Ark copied your library into Ark Library.sparsebundle for large files. The original ark folder remains on the drive as a backup."
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(tmp, path)
}

// A detached helper holds the read end of a pipe. EOF also arrives on a
// crash, CLI error exit, or interrupt, after the OS releases open files.
// Never force a busy image off a drive.
func (l *Library) mountBundle(path string, readOnly bool) error {
	mount, err := os.MkdirTemp("", "ark-volume-")
	if err != nil {
		return err
	}
	// If the image disappears, writes must not go into the Mac's temp folder.
	if err := os.Chmod(mount, 0500); err != nil {
		os.Remove(mount)
		return err
	}
	before, err := os.Stat(mount)
	if err != nil {
		os.Remove(mount)
		return err
	}
	if !readOnly && l.Root != "" {
		marker := filepath.Join(l.Root, compactMarker)
		if _, err := os.Stat(marker); err == nil && imageCommand("compact", "-quiet", path) == nil {
			os.Remove(marker)
		}
	}
	args := []string{"attach", "-quiet", "-nobrowse", "-noautoopen", "-owners", "off", "-mountpoint", mount}
	if readOnly {
		args = append(args, "-readonly")
	}
	if err := imageCommand(append(args, path)...); err != nil {
		os.Remove(mount)
		return fmt.Errorf("couldn't open %s. Close any other copy of Ark using this drive and try again: %w", path, err)
	}
	volume, err := os.Stat(mount)
	if err != nil || os.SameFile(before, volume) {
		os.Remove(mount)
		return errors.New("macOS didn't mount the Ark library")
	}
	cmd := exec.Command("/bin/sh", "-c", `
		read -r line
		for delay in 0 1 2 4; do
			/bin/sleep "$delay"
			if /usr/bin/hdiutil detach -quiet "$1"; then
				/bin/rmdir "$1" 2>/dev/null || :
				exit 0
			fi
		done
		exit 1`, "ark-detach", mount)
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	pipe, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		imageCommand("detach", mount)
		os.Remove(mount)
		return err
	}
	l.Dir = filepath.Join(mount, DataDirName)
	l.volume = volume
	l.unmount = sync.OnceValue(func() error {
		pipe.Close()
		if cmd.Wait() != nil {
			return fmt.Errorf("couldn't unmount %s. Close files on this drive and eject Ark Library in Disk Utility before unplugging", path)
		}
		return nil
	})
	return nil
}
