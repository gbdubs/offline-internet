//go:build !darwin && !linux

package gps

import (
	"errors"
	"io"
)

var errTimeout = errors.New("timed out")

func openSerial(string) (io.ReadCloser, error) {
	return nil, errors.New("GPS receivers aren't supported on this system")
}
