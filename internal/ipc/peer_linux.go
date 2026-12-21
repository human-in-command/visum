// The caller's identity on Linux, read from the kernel with SO_PEERCRED.

package ipc

import (
	"net"
	"syscall"
)

// peerOf is the identity of the other end of conn, unknown when conn is not a Unix socket.
func peerOf(conn net.Conn) Peer {
	unix, ok := conn.(*net.UnixConn)
	if !ok {
		return Peer{}
	}
	raw, err := unix.SyscallConn()
	if err != nil {
		return Peer{}
	}
	var cred *syscall.Ucred
	var credErr error
	err = raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil || credErr != nil {
		return Peer{}
	}
	return Peer{Known: true, UID: cred.Uid, GID: cred.Gid, PID: cred.Pid}
}
