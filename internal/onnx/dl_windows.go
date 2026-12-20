// Windows dynamic library loader and wide-character path helper for ONNX Runtime (issue #486):
// loads `onnxruntime.dll` via Win32 `LoadLibrary`/`GetProcAddress` with `CGO_ENABLED=0` and converts
// model paths to UTF-16 (`const wchar_t*`, as `ORTCHAR_T` requires on Windows).

//go:build windows

package onnx

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

func openLibrary(path string) (uintptr, error) {
	handle, err := syscall.LoadLibrary(path)
	if err != nil {
		return 0, fmt.Errorf("LoadLibrary %s: %w", path, err)
	}
	return uintptr(handle), nil
}

func lookupSymbol(handle uintptr, name string) (uintptr, error) {
	sym, err := syscall.GetProcAddress(syscall.Handle(handle), name)
	if err != nil {
		return 0, fmt.Errorf("GetProcAddress %s: %w", name, err)
	}
	return sym, nil
}

func closeLibrary(handle uintptr) {
	if handle != 0 {
		_ = syscall.FreeLibrary(syscall.Handle(handle))
	}
}

// ortPathPtr returns a NUL-terminated UTF-16 path pointer (`const wchar_t*` on Windows) and a
// keep-alive closure the caller invokes after the C call returns.
func ortPathPtr(path string) (unsafe.Pointer, func()) {
	buf, err := syscall.UTF16FromString(path)
	if err != nil || len(buf) == 0 {
		buf = []uint16{0}
	}
	return unsafe.Pointer(&buf[0]), func() { runtime.KeepAlive(buf) }
}

// applyNice is a no-op on Windows.
func applyNice(_ int) {}
