// Tests of the pure half of the system adapter, ported from the Python `tests/test_plateforme.py` (the
// pure parts): system recognition, the paths of each system, the POSIX mode alert, and the reading of an
// `icacls` output.
package core

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseSystem(t *testing.T) {
	cases := map[string]System{
		"linux": SystemLinux, "darwin": SystemMacOS, "macos": SystemMacOS,
		"win32": SystemWindows, "windows": SystemWindows, "freebsd13": SystemLinux,
	}
	for in, want := range cases {
		if got := ParseSystem(in); got != want {
			t.Errorf("ParseSystem(%q) = %v, want %v", in, got, want)
		}
	}
	if got, want := SystemWindows.String(), "windows"; got != want {
		t.Errorf("String: %q", got)
	}
}

func TestLinuxAndMacPathsUnchanged(t *testing.T) {
	for _, s := range []System{SystemLinux, SystemMacOS} {
		d := Dirs(s, nil, "/home/u")
		if d.Conf != "/home/u/.config/assistant" || d.Etat != "/home/u/.local/state/assistant" ||
			d.ConfM365 != "/home/u/.config/m365" || d.EtatM365 != "/home/u/.local/state/m365" {
			t.Errorf("%v: %+v", s, d)
		}
		if got := ConfigPath(s, nil, "/home/u"); got != "/home/u/.config/assistant/assistant.ini" {
			t.Errorf("config path: %q", got)
		}
		if got := DatabasePath(s, nil, "/home/u"); got != "/home/u/.local/state/assistant/assistant.db" {
			t.Errorf("database path: %q", got)
		}
		if got := WritesLogPath(s, nil, "/home/u"); got != "/home/u/.local/state/m365/ecritures.log" {
			t.Errorf("writes log: %q", got)
		}
		if got := AttachmentsDir(s, nil, "/home/u"); got != "/home/u/.local/state/assistant/pieces" {
			t.Errorf("attachments: %q", got)
		}
		if got := BaseINIDefault(s, nil, ""); got != "~/.local/state/assistant/assistant.db" {
			t.Errorf("base ini default: %q", got)
		}
	}
}

func TestWindowsPaths(t *testing.T) {
	env := map[string]string{
		"APPDATA":      `C:\Users\dana\AppData\Roaming`,
		"LOCALAPPDATA": `C:\Users\dana\AppData\Local`,
		"USERPROFILE":  `C:\Users\dana`,
		"USERNAME":     "dana",
	}
	d := Dirs(SystemWindows, env, "")
	if d.Conf != `C:\Users\dana\AppData\Roaming\assistant` ||
		d.ConfM365 != `C:\Users\dana\AppData\Roaming\m365` ||
		d.Etat != `C:\Users\dana\AppData\Local\assistant` ||
		d.EtatM365 != `C:\Users\dana\AppData\Local\m365` {
		t.Errorf("windows dirs: %+v", d)
	}
	fallback := Dirs(SystemWindows, map[string]string{"USERPROFILE": `D:\u`}, "")
	if fallback.Conf != `D:\u\AppData\Roaming\assistant` || fallback.EtatM365 != `D:\u\AppData\Local\m365` {
		t.Errorf("without APPDATA variables: %+v", fallback)
	}
	if got := ConfigPath(SystemWindows, env, ""); got != `C:\Users\dana\AppData\Roaming\assistant\assistant.ini` {
		t.Errorf("config path: %q", got)
	}
	if got := DatabasePath(SystemWindows, env, ""); got != `C:\Users\dana\AppData\Local\assistant\assistant.db` {
		t.Errorf("database path: %q", got)
	}
	if got := BaseINIDefault(SystemWindows, env, ""); got != `C:\Users\dana\AppData\Local\assistant\assistant.db` {
		t.Errorf("base ini default: %q", got)
	}
	if got := BaseINIDefault(SystemWindows,
		map[string]string{"LOCALAPPDATA": `C:\Users\100%\AppData\Local`}, ""); got != `C:\Users\100%%\AppData\Local\assistant\assistant.db` {
		t.Errorf("a bare %% is doubled: %q", got)
	}
}

func TestPOSIXPermissionAlert(t *testing.T) {
	if got := POSIXPermissionAlert(0o100600, false); got != "" {
		t.Errorf("600 is quiet: %q", got)
	}
	if got := POSIXPermissionAlert(0o100644, false); got != "permissions 644, expected 600" {
		t.Errorf("644 alerts: %q", got)
	}
	if got := POSIXPermissionAlert(0o40755, true); got != "permissions 755, expected 700" {
		t.Errorf("755 alerts: %q", got)
	}
}

const icaclsOK = "C:\\Users\\dana\\AppData\\Local\\assistant DESKTOP-1\\dana:(OI)(CI)(F)\n\n" +
	"Successfully processed 1 files; Failed processing 0 files\n"

const icaclsInherited = "C:\\Users\\dana\\AppData\\Local\\assistant NT AUTHORITY\\SYSTEM:(I)(OI)(CI)(F)\n" +
	"                                       BUILTIN\\Administrators:(I)(OI)(CI)(F)\n" +
	"                                       DESKTOP-1\\dana:(I)(OI)(CI)(F)\n\n" +
	"1 fichiers correctement traités ; échec du traitement de 0 fichiers\n"

func TestParseICACLS(t *testing.T) {
	path := `C:\Users\dana\AppData\Local\assistant`
	if got := ParseICACLS(icaclsOK, path, "dana"); len(got) != 0 {
		t.Errorf("a folder of the user only: %v", got)
	}
	if got := ParseICACLS(icaclsOK, path, "DANA"); len(got) != 0 {
		t.Errorf("the user matches whatever the case: %v", got)
	}
	got := ParseICACLS(icaclsInherited, path, "dana")
	want := []string{
		"other accounts allowed: BUILTIN\\Administrators, NT AUTHORITY\\SYSTEM",
		"inheritance not removed",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inherited ACL: %v", got)
	}
	if got := ParseICACLS("", path, "dana"); !reflect.DeepEqual(got, []string{"unreadable ACL (unexpected icacls output)"}) {
		t.Errorf("an empty output: %v", got)
	}
	if got := ParseICACLS(icaclsOK, path, ""); len(got) == 0 {
		t.Error("an unknown user is never quiet")
	}
	aad := "C:\\x AzureAD\\UlrichT:(OI)(CI)(F)\n"
	if got := ParseICACLS(aad, "C:\\x", "UlrichT"); len(got) != 0 {
		t.Errorf("an AzureAD principal: %v", got)
	}
}

func TestResolveJournalPath(t *testing.T) {
	home := "/home/u"
	// The default DB path keeps the historical default journal (env override not set).
	def := DatabaseDefaultDB(SystemLinux, nil, home)
	if def != "/home/u/.local/state/assistant/assistant.db" {
		t.Errorf("default db: %q", def)
	}
	if got := ResolveJournalPath(SystemLinux, nil, home, def); got != WritesLogPath(SystemLinux, nil, home) {
		t.Errorf("default db journal: %q, want %q", got, WritesLogPath(SystemLinux, nil, home))
	}
	// A non-default DB puts the journal next to the database.
	if got := ResolveJournalPath(SystemLinux, nil, home, "/tmp/work/assistant.db"); got != filepath.Join("/tmp/work", "ecritures.log") {
		t.Errorf("non-default db journal: %q", got)
	}
	if got := ResolveJournalPath(SystemLinux, nil, home, "~/tmp/work/assistant.db"); got != filepath.Join(home, "tmp", "work", "ecritures.log") {
		t.Errorf("tilde-expanded db journal: %q", got)
	}
	// The env override wins over everything else.
	env := map[string]string{"ASSISTANT_ECRITURES_LOG": "/tmp/custom/ecritures.log"}
	if got := ResolveJournalPath(SystemLinux, env, home, def); got != "/tmp/custom/ecritures.log" {
		t.Errorf("env override journal: %q", got)
	}

	// macOS follows the same rules with its home layout.
	macDef := DatabaseDefaultDB(SystemMacOS, nil, "/home/u")
	if got := ResolveJournalPath(SystemMacOS, nil, "/home/u", macDef); got != "/home/u/.local/state/m365/ecritures.log" {
		t.Errorf("macos default journal: %q", got)
	}
	if got := ResolveJournalPath(SystemMacOS, nil, "/home/u", "/Volumes/Data/assistant.db"); got != "/Volumes/Data/ecritures.log" {
		t.Errorf("macos non-default journal: %q", got)
	}

	// Windows keeps the m365 journal beside its default DB, else next to the DB.
	wenv := map[string]string{
		"APPDATA":      `C:\Users\dana\AppData\Roaming`,
		"LOCALAPPDATA": `C:\Users\dana\AppData\Local`,
		"USERPROFILE":  `C:\Users\dana`,
	}
	wdef := DatabaseDefaultDB(SystemWindows, wenv, "")
	if got := ResolveJournalPath(SystemWindows, wenv, "", wdef); got != `C:\Users\dana\AppData\Local\m365\ecritures.log` {
		t.Errorf("windows default journal: %q", got)
	}
	if got := ResolveJournalPath(SystemWindows, wenv, "", `D:\tmp\assistant.db`); got != `D:\tmp\ecritures.log` {
		t.Errorf("windows non-default journal: %q", got)
	}
	if got := ResolveJournalPath(SystemWindows, map[string]string{"ASSISTANT_ECRITURES_LOG": `D:\journ\ecritures.log`}, "", wdef); got != `D:\journ\ecritures.log` {
		t.Errorf("windows env override journal: %q", got)
	}
}
