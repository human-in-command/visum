// Who may own and reach the socket: the pure decisions over a file mode and two user ids, and the typed
// errors of a refused socket.

package ipc

import (
	"errors"
	"io/fs"
)

// SocketMode is the permission of the listening socket: its owner and its group.
const SocketMode fs.FileMode = 0o660

// Reasons to refuse a socket path, matched with errors.Is.
var (
	ErrWorldAccessible = errors.New("ipc: accessible to every user")
	ErrGroupWritable   = errors.New("ipc: the parent directory is writable by its group")
	ErrForeignOwner    = errors.New("ipc: not owned by the current user")
	ErrNotDirectory    = errors.New("ipc: the parent is not a directory")
	ErrNotSocket       = errors.New("ipc: the path exists and is not a socket")
	ErrSocketInUse     = errors.New("ipc: a server already listens on this socket")
	ErrUnsupported     = errors.New("ipc: listening on a socket is not supported on this system")
)

// SocketError is a refusal of Listen: the path at fault and the reason.
type SocketError struct {
	Path string
	Err  error
}

// Error implements error.
func (e *SocketError) Error() string { return e.Err.Error() + ": " + e.Path }

// Unwrap gives the reason to errors.Is.
func (e *SocketError) Unwrap() error { return e.Err }

// CheckSocketDir decides whether the parent directory of the socket is safe. mode is the one of Lstat, so a
// symbolic link is not a directory. Its group may enter it but not write to it: a member could otherwise
// replace the socket and answer in the server's place.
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

// CheckStaleSocket decides whether what already stands at the socket path may be removed. mode is the one of
// Lstat, so a symbolic link is not a socket.
func CheckStaleSocket(mode fs.FileMode, ownerUID, selfUID int) error {
	if mode.Type() != fs.ModeSocket {
		return ErrNotSocket
	}
	return checkAccess(mode, ownerUID, selfUID)
}

// checkAccess refuses what every user can reach and what belongs to someone else.
func checkAccess(mode fs.FileMode, ownerUID, selfUID int) error {
	if mode.Perm()&0o007 != 0 {
		return ErrWorldAccessible
	}
	if ownerUID != selfUID {
		return ErrForeignOwner
	}
	return nil
}
