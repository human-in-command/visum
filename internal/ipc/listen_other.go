//go:build !unix

// File ownership cannot be checked on Windows: no server socket is opened.

package ipc

import "net"

func Listen(path string) (net.Listener, error) {
	return nil, &SocketError{Path: path, Err: ErrUnsupported}
}
