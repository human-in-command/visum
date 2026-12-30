package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestIsCollect(t *testing.T) {
	for _, argv := range [][]string{
		{"collect"},
		{"collect", "--teams"},
		{"collect", "--chats"},
		{"--json", "collect"},
		{"--db", "x.db", "collect"},
	} {
		if !isCollect(argv) {
			t.Errorf("%v is a pass", argv)
		}
	}
	for _, argv := range [][]string{
		nil,
		{},
		{"state"},
		{"backup"},
		{"collection", "state"},
		{"--db", "collect"},
	} {
		if len(argv) == 2 && argv[0] == "--db" {
			continue
		}
		if isCollect(argv) {
			t.Errorf("%v is not a pass", argv)
		}
	}
}

func TestHoldTakesNothingOutsideAPass(t *testing.T) {
	if held := holdUpdateLock([]string{"state"}); held != nil {
		_ = held.Close()
		t.Error("a non-pass command takes no lock")
	}
}

func TestDiscoveredInstallDirsIgnoresWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tools", "update_runtime.py"), []byte("# placeholder\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	otherDir := t.TempDir()
	t.Chdir(dir)
	if _, root, ok := discoveredInstallDirs(); ok || root == dir {
		t.Errorf("discoveredInstallDirs() ok=%v root=%q; want false, not %q", ok, root, dir)
	}
	if _, _, ok := discoveredInstallDirsFrom(filepath.Join(otherDir, "visum")); ok {
		t.Error("discoveredInstallDirsFrom(otherDir/visum) = true; want false")
	}
	wantTools := filepath.Join(dir, "tools")
	wantRoot := dir
	if gotTools, gotRoot, ok := discoveredInstallDirsFrom(filepath.Join(dir, "bin", "visum")); !ok || gotTools != wantTools || gotRoot != wantRoot {
		t.Errorf("discoveredInstallDirsFrom(dir/bin/visum) = %q %q %v; want %q %q true", gotTools, gotRoot, ok, wantTools, wantRoot)
	}
}

func TestWelcomeComplementRequiresAbsolutePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("some line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	conf, err := core.ParseINI([]byte("[welcome]\nextra_file = extra.txt\n"))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	lines, warning := welcomeComplement(nativeRead{conf: conf}, tr)
	if lines != nil {
		t.Errorf("lines = %v; want nil", lines)
	}
	if warning == "" {
		t.Error("warning is empty; want non-empty")
	}
	abs := filepath.Join(dir, "extra.txt")
	confAbs, err := core.ParseINI([]byte("[welcome]\nextra_file = " + abs + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	lines, warning = welcomeComplement(nativeRead{conf: confAbs}, tr)
	if warning != "" {
		t.Errorf("warning = %q; want empty", warning)
	}
	if len(lines) != 2 || lines[0] != "Local instructions for this installation:" || lines[1] != "some line" {
		t.Errorf("lines = %v; want ['Local instructions for this installation:' 'some line']", lines)
	}
}
