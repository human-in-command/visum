package ipc

import (
	"errors"
	"io/fs"
	"testing"
)

func TestSocketPermissionDecisions(t *testing.T) {
	const self, other = 1000, 1001
	dir, sock := fs.ModeDir, fs.ModeSocket
	cases := []struct {
		name  string
		check func(fs.FileMode, int, int) error
		mode  fs.FileMode
		owner int
		want  error
	}{
		{"private dir", CheckSocketDir, dir | 0o700, self, nil},
		{"group dir", CheckSocketDir, dir | 0o750, self, nil},
		{"group-writable dir", CheckSocketDir, dir | 0o770, self, ErrGroupWritable},
		{"group-writable setgid dir", CheckSocketDir, dir | fs.ModeSetgid | 0o730, self, ErrGroupWritable},
		{"world-searchable dir", CheckSocketDir, dir | 0o751, self, ErrWorldAccessible},
		{"world-writable sticky dir", CheckSocketDir, dir | fs.ModeSticky | 0o777, self, ErrWorldAccessible},
		{"foreign dir", CheckSocketDir, dir | 0o700, other, ErrForeignOwner},
		{"file as parent", CheckSocketDir, 0o600, self, ErrNotDirectory},
		{"link as parent", CheckSocketDir, fs.ModeSymlink | 0o700, self, ErrNotDirectory},
		{"own socket", CheckStaleSocket, sock | 0o660, self, nil},
		{"world socket", CheckStaleSocket, sock | 0o666, self, ErrWorldAccessible},
		{"foreign socket", CheckStaleSocket, sock | 0o660, other, ErrForeignOwner},
		{"regular file", CheckStaleSocket, 0o600, self, ErrNotSocket},
		{"link", CheckStaleSocket, fs.ModeSymlink | 0o660, self, ErrNotSocket},
		{"directory", CheckStaleSocket, dir | 0o700, self, ErrNotSocket},
	}
	for _, c := range cases {
		if err := c.check(c.mode, c.owner, self); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
	var refusal error = &SocketError{Path: "p", Err: ErrForeignOwner}
	if !errors.Is(refusal, ErrForeignOwner) {
		t.Error("SocketError does not unwrap")
	}
}
