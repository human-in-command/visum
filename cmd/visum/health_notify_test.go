package main

import (
	"path/filepath"
	"testing"
)

func TestWakeHostDirIsNeverTheCurrentFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, mark := range []string{"", filepath.Join(home, "x.db"+healthMarkSuffix), "x.db" + healthMarkSuffix} {
		if dir := wakeHostDir(mark); !filepath.IsAbs(dir) {
			t.Errorf("mark %q: folder %q", mark, dir)
		}
	}
}
