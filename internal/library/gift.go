package library

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
)

// CheckGift leaves old FAT32 backups alone. They could still hold personal
// files even after clearing the mounted library.
func (l *Library) CheckGift(copying bool) error {
	if l.tooNew {
		return errors.New("update Ark before preparing a gift from this newer library")
	}
	if info, err := os.Lstat(l.Dir); err == nil {
		if !info.IsDir() {
			return errors.New("the ark data folder must be a directory on this drive, not a link")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if l.UsesImage() {
		if _, err := os.Lstat(filepath.Join(l.Root, DataDirName)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("this drive also contains a backup ark folder. Move it off the drive before making a gift")
		}
	}
	if copying {
		for _, dir := range []string{"user", "workshop", "logs"} {
			if _, err := os.Lstat(l.Path(dir)); !errors.Is(err, os.ErrNotExist) {
				return errors.New("this destination already has Ark data. Open that Ark and use Settings → Prepare as gift, or choose a new drive")
			}
		}
	}
	return nil
}

// MarkGift is called only after a successful copy or confirmed erasure.
// Keep installed content and its indexes, but start with fresh preferences.
func (l *Library) MarkGift() error {
	return l.UpdateSettings(func(st *Settings) {
		*st = Settings{Gift: rand.Text()}
	})
}
