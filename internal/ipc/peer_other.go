//go:build !linux

package ipc

import "net"

func peerOf(net.Conn) Peer { return Peer{} }
