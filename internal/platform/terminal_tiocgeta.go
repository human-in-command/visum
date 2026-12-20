// Termios ioctl numbers on BSD and macOS for disabling terminal echo during secret input.

//go:build darwin || freebsd || openbsd || netbsd

package platform

import "golang.org/x/sys/unix"

const (
	ioctlReadTermios  = unix.TIOCGETA
	ioctlWriteTermios = unix.TIOCSETA
)
