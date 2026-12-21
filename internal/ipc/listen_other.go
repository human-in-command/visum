//go:build !unix

// Where file ownership cannot be checked (Windows), no server socket is opened.

package ipc

import "net"

// Listen always refuses with ErrUnsupported on this system.
func Listen(path string) (net.Listener, error) {
	return nil, &SocketError{Path: path, Err: ErrUnsupported}
}
