package gps

import "golang.org/x/sys/unix"

const getTermios, setTermios = unix.TIOCGETA, unix.TIOCSETA

func setSpeed(t *unix.Termios, baud uint64) { t.Ispeed, t.Ospeed = baud, baud }
