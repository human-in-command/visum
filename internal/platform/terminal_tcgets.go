// Termios ioctl numbers on Linux for disabling terminal echo during secret input.

//go:build linux

package platform

import "golang.org/x/sys/unix"

const (
	ioctlReadTermios  = unix.TCGETS
	ioctlWriteTermios = unix.TCSETS
)
