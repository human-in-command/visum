// A full disk and a newer database get their own code from the words of the error; a named code keeps its own.

package core

import "testing"

func TestStorageFailuresHaveTheirOwnCode(t *testing.T) {
	for _, c := range []struct {
		code, reason, want string
		exit               int
	}{
		{"usage", "create the database: write /x: no space left on device", "disk_full", ExitExternal},
		{"", "exec \"INSERT\": database or disk is full (13)", "disk_full", ExitExternal},
		{"usage", NewerSchemaReason + ": left untouched (version 99)", "database_newer", ExitConflict},
		{"usage", "missing argument", "usage", ExitUsage},
		{"write_uncertain", "database or disk is full", "write_uncertain", ExitExternal},
	} {
		failure := &AppError{Code: c.code, Reason: c.reason}
		if block := failure.Block(); block.Code != c.want || failure.Exit() != c.exit {
			t.Errorf("%q %q: %s exit %d, want %s exit %d", c.code, c.reason, block.Code, failure.Exit(), c.want, c.exit)
		}
	}
}
