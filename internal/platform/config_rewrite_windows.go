package platform

import (
	"io/fs"
	"os"
	"syscall"
	"unsafe"
)

var replaceFileW = syscall.NewLazyDLL("kernel32.dll").NewProc("ReplaceFileW")

func keepRights(*os.File, fs.FileInfo) error { return nil }

func replaceFile(staged, target string) error {
	to, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	from, err := syscall.UTF16PtrFromString(staged)
	if err != nil {
		return err
	}
	ok, _, callErr := replaceFileW.Call(uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(from)), 0, 0, 0, 0)
	if ok == 0 {
		return callErr
	}
	return nil
}

func syncDir(string) error { return nil }
