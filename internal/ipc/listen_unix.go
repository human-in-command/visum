//go:build unix

package ipc

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

func Listen(path string) (net.Listener, error) {
	self := os.Geteuid()
	if err := checkPath(filepath.Dir(path), self, CheckSocketDir); err != nil {
		return nil, err
	}
	if err := removeStale(path, self); err != nil {
		return nil, err
	}
	// The umask gives the socket its mode until the chmod: the checked parent keeps others out.
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("ipc: listen on %s: %w", path, err)
	}
	if err := os.Chmod(path, SocketMode); err != nil {
		_ = l.Close()
		return nil, fmt.Errorf("ipc: restrict %s: %w", path, err)
	}
	return l, nil
}

func checkPath(path string, self int, check func(fs.FileMode, int, int) error) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("ipc: inspect %s: %w", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return &SocketError{Path: path, Err: ErrForeignOwner}
	}
	if err := check(info.Mode(), int(stat.Uid), self); err != nil {
		return &SocketError{Path: path, Err: err}
	}
	return nil
}

func removeStale(path string, self int) error {
	err := checkPath(path, self, CheckStaleSocket)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	conn, err := net.Dial("unix", path)
	if err == nil {
		_ = conn.Close()
		return &SocketError{Path: path, Err: ErrSocketInUse}
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("ipc: probe %s: %w", path, err)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("ipc: remove the stale socket %s: %w", path, err)
	}
	return nil
}
