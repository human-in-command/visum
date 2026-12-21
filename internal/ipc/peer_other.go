//go:build !linux

// Outside Linux the caller's identity is not read: it is unknown.

package ipc

import "net"

// peerOf answers an unknown identity on this system.
func peerOf(net.Conn) Peer { return Peer{} }
