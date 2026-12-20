// Unix dynamic library loader and process scheduling priority helper for ONNX Runtime (issue #486):
// uses `github.com/ebitengine/purego` (`dlopen`/`dlsym`/`dlclose`) so the `visum` binary keeps
// `CGO_ENABLED=0` on Linux and macOS, and lowers scheduling priority (`nice -n 15`) via setpriority.

//go:build linux || darwin || freebsd || netbsd

package onnx

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

func openLibrary(path string) (uintptr, error) {
	handle, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return 0, fmt.Errorf("dlopen %s: %w", path, err)
	}
	return handle, nil
}

func lookupSymbol(handle uintptr, name string) (uintptr, error) {
	sym, err := purego.Dlsym(handle, name)
	if err != nil {
		return 0, fmt.Errorf("dlsym %s: %w", name, err)
	}
	return sym, nil
}

func closeLibrary(handle uintptr) {
	if handle != 0 {
		_ = purego.Dlclose(handle)
	}
}

// ortPathPtr returns a NUL-terminated UTF-8 path pointer (`const char*` on Unix) and a keep-alive
// closure the caller invokes after the C call returns.
func ortPathPtr(path string) (unsafe.Pointer, func()) {
	buf := append([]byte(path), 0)
	return unsafe.Pointer(&buf[0]), func() { runtime.KeepAlive(buf) }
}

// applyNice lowers process CPU priority to the configured nice value (best-effort on Unix).
func applyNice(nice int) {
	if nice <= 0 {
		return
	}
	if nice > 19 {
		nice = 19
	}
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, 0, nice)
}
