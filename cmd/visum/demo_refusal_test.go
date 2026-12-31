package main

import (
	"path/filepath"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestDemoRefusesTheConfiguredDatabasePath(t *testing.T) {
	configured := absolutePath(filepath.Join("trial", demoFileName))
	conf, err := core.ParseINI([]byte("[database]\npath = " + configured + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	rt := runtimeConfig{conf: conf}
	if !refusedRealDatabase(rt, configured) {
		t.Error("the configured database must be refused as a trial target")
	}
	if refusedRealDatabase(rt, absolutePath(filepath.Join("other", demoFileName))) {
		t.Error("another path must be accepted")
	}
}
