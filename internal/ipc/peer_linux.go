package ipc

import (
	"net"
	"syscall"
)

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
