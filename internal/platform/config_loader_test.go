package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestLoadConfigMissingFileIsTheDefaults(t *testing.T) {
	t.Setenv(ConfEnvVar, filepath.Join(t.TempDir(), "absent.ini"))
	f, err := LoadConfig()
	if err != nil {
		t.Fatalf("a missing file is not an error: %v", err)
	}
	if v := f.Opt(core.CollectSection, "start_hour"); v != "8" {
		t.Errorf("the defaults hold: %q", v)
	}
	if v := f.Opt("general", "language"); v != "en" {
		t.Errorf("the language default: %q", v)
	}
}

func TestLoadConfigLaysTheFileOverTheDefaults(t *testing.T) {
	dir := t.TempDir()
	ini := filepath.Join(dir, "assistant.ini")
	if err := os.WriteFile(ini, []byte("["+core.CollectSection+"]\nstart_hour = 7\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Setenv(ConfEnvVar, ini)
	f, err := LoadConfig()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if v := f.Opt(core.CollectSection, "start_hour"); v != "7" {
		t.Errorf("the file wins: %q", v)
	}
	if v := f.Opt(core.CollectSection, "end_hour"); v != "20" {
		t.Errorf("the defaults fill the rest: %q", v)
	}
}

func TestLoadConfigRetiredSettingsAreRefused(t *testing.T) {
	dir := t.TempDir()
	ini := filepath.Join(dir, "assistant.ini")
	if err := os.WriteFile(ini, []byte("[general]\nlang = fr\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Setenv(ConfEnvVar, ini)
	if _, err := LoadConfig(); err == nil {
		t.Fatal("a retired setting was accepted")
	}
}

func TestLoadConfigUnreadableINIIsRefused(t *testing.T) {
	dir := t.TempDir()
	ini := filepath.Join(dir, "assistant.ini")
	if err := os.WriteFile(ini, []byte("not a section\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadConfigFrom(ini); err == nil {
		t.Fatal("an unparseable file was accepted")
	}
}

func TestConfigPathEnvHasPriority(t *testing.T) {
	t.Setenv(ConfEnvVar, "/x/assistant.ini")
	if got := ConfigPath(); got != "/x/assistant.ini" {
		t.Errorf("ASSISTANT_CONF wins: %q", got)
	}
}

func TestConfigPathNamesFileInRequiredSettingError(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(ConfEnvVar, filepath.Join(t.TempDir(), "myassistant.ini"))
	customPath := ConfigPath()
	_, errRequired := core.RequiredSetting("", "bridge", "owner_channel", customPath, tr)
	var app *core.AppError
	if !errors.As(errRequired, &app) {
		t.Fatalf("expected a configuration error, got %v", errRequired)
	}
	if !strings.Contains(app.Reason, customPath) {
		t.Errorf("error reason %q should contain path %q", app.Reason, customPath)
	}
}

func TestProtectDirectoryTree(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "assistant.ini")
	if err := os.WriteFile(file, []byte("[general]\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := ProtectDirectoryTree(dir); err != nil {
		t.Fatalf("protect: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the directory goes 700: %v", info.Mode().Perm())
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the files go 600: %v", info.Mode().Perm())
	}
}

func TestLoadConfigFromEmptyPathReturnsDefaults(t *testing.T) {
	f, err := LoadConfigFrom("")
	if err != nil {
		t.Fatalf("empty config path should return defaults: %v", err)
	}
	if v := f.Opt("general", "language"); v != "en" {
		t.Errorf("default language: %q", v)
	}
}

func TestLoadConfigRefusesAnUnmigratedFile(t *testing.T) {
	ini := filepath.Join(t.TempDir(), "assistant.ini")
	for _, content := range []string{
		"[collecte]\nheure_debut = 7\n", "[space.a]\nactive = non\n", "[account.a]\nsend_mode = brouillon\n", //nolint:misspell // former French names
	} {
		if err := os.WriteFile(ini, []byte(content), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		f, err := LoadConfigFrom(ini)
		var unmigrated *core.ConfigUnmigratedError
		if f != nil || !errors.As(err, &unmigrated) {
			t.Errorf("%q: %v", content, err)
		}
	}
}

func TestLoadConfigGivesTheReadersTheStoredWords(t *testing.T) {
	ini := filepath.Join(t.TempDir(), "assistant.ini")
	if err := os.WriteFile(ini, []byte("[account.a]\nsend_mode = draft\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	f, err := LoadConfigFrom(ini)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if v := f.Opt("account.a", core.KeySendMode); v != "brouillon" {
		t.Errorf("send mode: %q", v)
	}
}

func TestReplaceWithBackupKeepsBothFilesAndTheirRights(t *testing.T) {
	ini := filepath.Join(t.TempDir(), "assistant.ini")
	if err := os.WriteFile(ini, []byte("old"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Chmod(ini, 0o640); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	for i, want := range []string{ini + ".bak", ini + ".bak.1"} {
		backup, err := ReplaceWithBackup(ini, []byte("new"))
		if err != nil {
			t.Fatalf("replace %d: %v", i, err)
		}
		real, err := filepath.EvalSymlinks(want)
		if err != nil || backup != real {
			t.Errorf("backup %q, want %q (%v)", backup, want, err)
		}
	}
	for path, content := range map[string]string{ini: "new", ini + ".bak": "old", ini + ".bak.1": "new"} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != content {
			t.Errorf("%s: %q %v", path, data, err)
		}
		info, err := os.Stat(path)
		if err == nil && runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
			t.Errorf("%s: rights %v", path, info.Mode().Perm())
		}
	}
}
