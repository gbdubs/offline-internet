package gps

import "golang.org/x/sys/unix"

const getTermios, setTermios = unix.TCGETS, unix.TCSETS

func setSpeed(t *unix.Termios, _ uint64) {
	t.Cflag &^= unix.CBAUD
	t.Cflag |= unix.B9600
}
