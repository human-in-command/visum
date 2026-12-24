package ipc

import (
	"errors"
	"io/fs"
)

const SocketMode fs.FileMode = 0o660

var (
	ErrWorldAccessible = errors.New("ipc: accessible to every user")
	ErrGroupWritable   = errors.New("ipc: the parent directory is writable by its group")
	ErrForeignOwner    = errors.New("ipc: not owned by the current user")
	ErrNotDirectory    = errors.New("ipc: the parent is not a directory")
	ErrNotSocket       = errors.New("ipc: the path exists and is not a socket")
	ErrSocketInUse     = errors.New("ipc: a server already listens on this socket")
	ErrUnsupported     = errors.New("ipc: listening on a socket is not supported on this system")
)

type SocketError struct {
	Path string
	Err  error
}

func (e *SocketError) Error() string { return e.Err.Error() + ": " + e.Path }

func (e *SocketError) Unwrap() error { return e.Err }

// The group may enter the directory but not write to it: a member could otherwise replace the socket and answer in its place.
// The mode comes from Lstat: a symbolic link is not a directory.
func CheckSocketDir(mode fs.FileMode, ownerUID, selfUID int) error {
	if !mode.IsDir() {
		return ErrNotDirectory
	}
	if mode.Perm()&0o007 != 0 {
		return ErrWorldAccessible // the broader refusal wins over the group one
	}
	if mode.Perm()&0o020 != 0 {
		return ErrGroupWritable
	}
	return checkAccess(mode, ownerUID, selfUID)
}

// The mode comes from Lstat: a symbolic link is not a socket.
func CheckStaleSocket(mode fs.FileMode, ownerUID, selfUID int) error {
	if mode.Type() != fs.ModeSocket {
		return ErrNotSocket
	}
	return checkAccess(mode, ownerUID, selfUID)
}

func checkAccess(mode fs.FileMode, ownerUID, selfUID int) error {
	if mode.Perm()&0o007 != 0 {
		return ErrWorldAccessible
	}
	if ownerUID != selfUID {
		return ErrForeignOwner
	}
	return nil
}
