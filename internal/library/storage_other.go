//go:build !darwin

package library

import "errors"

func (l *Library) mountBundle(string, bool) error {
	return errors.New("open this Ark library image on a Mac")
}
func (l *Library) createBundle(string, int64) error {
	return errors.New("creating an Ark library image requires macOS")
}
