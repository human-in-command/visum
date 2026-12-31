package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

func ReplaceWithBackup(path string, data []byte) (backup string, err error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	old, err := os.ReadFile(target)
	if err != nil {
		return "", err
	}
	staged, err := stageFile(filepath.Dir(target), old, info)
	if err != nil {
		return "", err
	}
	backup, err = linkBackup(staged, target+".bak")
	if err != nil {
		return "", err
	}
	staged, err = stageFile(filepath.Dir(target), data, info)
	if err != nil {
		return backup, err
	}
	if err := replaceFile(staged, target); err != nil {
		_ = os.Remove(staged)
		return backup, err
	}
	return backup, syncDir(filepath.Dir(target))
}

func stageFile(dir string, data []byte, like fs.FileInfo) (name string, err error) {
	f, err := os.CreateTemp(dir, ".visum-config-*.tmp")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	if err := keepRights(f, like); err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	return f.Name(), f.Close()
}

func linkBackup(staged, wanted string) (string, error) {
	defer func() { _ = os.Remove(staged) }()
	name := wanted
	for n := 1; ; n++ {
		_, err := os.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return name, os.Rename(staged, name)
		}
		if err != nil {
			return "", err
		}
		name = fmt.Sprintf("%s.%d", wanted, n)
	}
}
