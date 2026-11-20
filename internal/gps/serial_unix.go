//go:build darwin || linux

package gps

import (
	"errors"
	"io"
	"time"

	"golang.org/x/sys/unix"
)

var errTimeout = errors.New("timed out")

type serial struct{ fd int }

// openSerial opens a device in raw mode at 9600 baud, the NMEA standard. USB
// receivers that present themselves as modems ignore the speed.
func openSerial(path string) (*serial, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if t, err := unix.IoctlGetTermios(fd, getTermios); err == nil {
		t.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
		t.Oflag &^= unix.OPOST
		t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
		t.Cflag &^= unix.CSIZE | unix.PARENB
		t.Cflag |= unix.CS8 | unix.CREAD | unix.CLOCAL
		t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 0, 0
		setSpeed(t, 9600)
		_ = unix.IoctlSetTermios(fd, setTermios, t)
	}
	return &serial{fd}, nil
}

func (s *serial) Read(b []byte) (int, error) {
	if s.fd < 0 {
		return 0, io.EOF
	}
	var set unix.FdSet
	set.Set(s.fd)
	tv := unix.NsecToTimeval(int64(time.Second))
	n, err := unix.Select(s.fd+1, &set, nil, nil, &tv)
	if err != nil {
		if errors.Is(err, unix.EINTR) {
			return 0, errTimeout
		}
		return 0, err
	}
	if n == 0 {
		return 0, errTimeout
	}
	k, err := unix.Read(s.fd, b)
	if k == 0 && err == nil {
		return 0, io.EOF
	}
	if errors.Is(err, unix.EAGAIN) {
		return 0, errTimeout
	}
	return k, err
}

func (s *serial) Close() error {
	if s.fd < 0 {
		return nil
	}
	fd := s.fd
	s.fd = -1
	return unix.Close(fd)
}
