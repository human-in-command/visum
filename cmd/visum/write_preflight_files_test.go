package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestExtraForbiddenFolders(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, data := filepath.Join(dir, "home"), filepath.Join(dir, "data")
	for _, folder := range []string{filepath.Join(home, ".local"), filepath.Join(data, "assistant"), filepath.Join(data, "m365-work")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(data, filepath.Join(home, ".local", "state")); err != nil {
		t.Skip(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("ASSISTANT_CONF", filepath.Join(dir, "conf", "visum.ini"))
	t.Setenv("ASSISTANT_DB", filepath.Join(dir, "base", "custom.db"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "xdg"))
	t.Setenv("XDG_CONFIG_HOME", "relative")
	t.Setenv("ASSISTANT_ECRITURES_LOG", filepath.Join(dir, "logs", "writes.log"))
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	got := extraForbiddenFolders(home, nil, "", tr)
	for _, want := range []string{"base", "conf", "xdg", "logs", "data/assistant", "data/m365-work"} {
		if !slices.Contains(got, filepath.Join(dir, filepath.FromSlash(want))) {
			t.Errorf("%s is missing from %q", want, got)
		}
	}
	if slices.Contains(got, data) {
		t.Errorf("the whole linked folder is listed: %q", got)
	}
}

func TestExtraForbiddenFoldersSkipHomeAndRoot(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.VolumeName(home) + string(filepath.Separator)
	t.Setenv("ASSISTANT_CONF", filepath.Join(home, "visum.ini"))
	t.Setenv("ASSISTANT_DB", filepath.Join(root, "custom.db"))
	t.Setenv("XDG_STATE_HOME", home)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("ASSISTANT_ECRITURES_LOG", filepath.Join(home, "writes.log"))
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	if got := extraForbiddenFolders(home, nil, filepath.Join(home, "custom.db"), tr); len(got) != 0 {
		t.Errorf("home or a root is listed: %q", got)
	}
}

func TestInspectLocalAttachmentDatabaseCopy(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	copied := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(copied, []byte("SQLite format 3\x00CREATE TABLE regle_urgence (id)"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, content, refusals := inspectLocalAttachment(copied, nil, false, attachScope{home: filepath.Join(dir, "home")}, tr)
	if content != nil || len(refusals) != 1 || refusals[0].Code != core.CodeAttachmentForbidden {
		t.Errorf("refusals %+v, %d bytes read back", refusals, len(content))
	}
}
