package core

import (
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
	def := DatabasePath(SystemLinux, nil, home)
	if def != "/home/u/.local/state/assistant/assistant.db" {
		t.Errorf("default db: %q", def)
	}
	if got := ResolveJournalPath(SystemLinux, nil, home, def); got != WritesLogPath(SystemLinux, nil, home) {
		t.Errorf("default db journal: %q, want %q", got, WritesLogPath(SystemLinux, nil, home))
	}
	if got := ResolveJournalPath(SystemLinux, nil, home, "/tmp/work/assistant.db"); got != "/tmp/work/ecritures.log" {
		t.Errorf("non-default db journal: %q", got)
	}
	if got := ResolveJournalPath(SystemLinux, nil, home, "~/tmp/work/assistant.db"); got != "/home/u/tmp/work/ecritures.log" {
		t.Errorf("tilde-expanded db journal: %q", got)
	}
	if got := ResolveJournalPath(SystemLinux, nil, home, "/tmp/work/assistant.db/"); got != "/tmp/work/ecritures.log" {
		t.Errorf("trailing separator db journal: %q", got)
	}
	env := map[string]string{"ASSISTANT_ECRITURES_LOG": "/tmp/custom/ecritures.log"}
	if got := ResolveJournalPath(SystemLinux, env, home, def); got != "/tmp/custom/ecritures.log" {
		t.Errorf("env override journal: %q", got)
	}

	macDef := DatabasePath(SystemMacOS, nil, "/home/u")
	if got := ResolveJournalPath(SystemMacOS, nil, "/home/u", macDef); got != "/home/u/.local/state/m365/ecritures.log" {
		t.Errorf("macos default journal: %q", got)
	}
	if got := ResolveJournalPath(SystemMacOS, nil, "/home/u", "/Volumes/Data/assistant.db"); got != "/Volumes/Data/ecritures.log" {
		t.Errorf("macos non-default journal: %q", got)
	}

	wenv := map[string]string{
		"APPDATA":      `C:\Users\dana\AppData\Roaming`,
		"LOCALAPPDATA": `C:\Users\dana\AppData\Local`,
		"USERPROFILE":  `C:\Users\dana`,
	}
	wdef := DatabasePath(SystemWindows, wenv, "")
	if got := ResolveJournalPath(SystemWindows, wenv, "", wdef); got != `C:\Users\dana\AppData\Local\m365\ecritures.log` {
		t.Errorf("windows default journal: %q", got)
	}
	if !samePath(SystemWindows, `c:\users\dana\appdata\local\assistant\assistant.db`, wdef, "") {
		t.Error("windows case difference should compare equal")
	}
	if !samePath(SystemWindows, `C:/Users/dana/AppData/Local/assistant/assistant.db`, wdef, "") {
		t.Error("windows slash form should compare equal")
	}
	if got := ResolveJournalPath(SystemWindows, wenv, "", `c:\users\dana\appdata\local\assistant\assistant.db`); got != `C:\Users\dana\AppData\Local\m365\ecritures.log` {
		t.Errorf("windows case-insensitive default journal: %q", got)
	}
	if got := ResolveJournalPath(SystemWindows, wenv, "", `C:/Users/dana/AppData/Local/assistant/assistant.db`); got != `C:\Users\dana\AppData\Local\m365\ecritures.log` {
		t.Errorf("windows slash default journal: %q", got)
	}
	if got := ResolveJournalPath(SystemWindows, wenv, "", `D:/tmp/assistant.db`); got != `D:\tmp\ecritures.log` {
		t.Errorf("windows non-default journal: %q", got)
	}
	if got := ResolveJournalPath(SystemWindows, map[string]string{"ASSISTANT_ECRITURES_LOG": `D:\journ\ecritures.log`}, "", wdef); got != `D:\journ\ecritures.log` {
		t.Errorf("windows env override journal: %q", got)
	}
}

func TestCleanPathAndSamePath(t *testing.T) {
	if got := cleanPath(SystemLinux, "~", "/home/u"); got != "/home/u" {
		t.Errorf("tilde alone: %q", got)
	}
	if got := cleanPath(SystemLinux, "~/x", "/home/u"); got != "/home/u/x" {
		t.Errorf("tilde slash: %q", got)
	}
	if got := cleanPath(SystemLinux, "/tmp/work/assistant.db/", ""); got != "/tmp/work/assistant.db" {
		t.Errorf("trailing separator removed: %q", got)
	}
	wdef := `C:\Users\dana\AppData\Local\assistant\assistant.db`
	lower := `c:\users\dana\appdata\local\assistant\assistant.db`
	if !samePath(SystemWindows, lower, wdef, "") {
		t.Error("windows case difference should compare equal")
	}
	if !samePath(SystemWindows, `C:/Users/dana/AppData/Local/assistant/assistant.db`, wdef, "") {
		t.Error("windows slash form should compare equal")
	}
	if !samePath(SystemLinux, "~/.local/state/assistant/assistant.db", "/home/u/.local/state/assistant/assistant.db", "/home/u") {
		t.Error("a tilde path must compare equal to its expansion")
	}
	if samePath(SystemLinux, "/tmp/a.db", "/tmp/b.db", "") {
		t.Error("different linux paths must not compare equal")
	}
	if got := dirOf(SystemWindows, `D:\tmp\assistant.db`); got != `D:\tmp` {
		t.Errorf("dirOf windows: %q", got)
	}
	if got := dirOf(SystemLinux, "/tmp/work/assistant.db"); got != "/tmp/work" {
		t.Errorf("dirOf linux: %q", got)
	}
}

func TestEmptyOrRelativeEnvYieldsNoDefaultPath(t *testing.T) {
	for _, sys := range []System{SystemWindows, SystemLinux, SystemMacOS} {
		d := Dirs(sys, nil, "")
		if d != (Directories{}) {
			t.Errorf("%v with empty env/home: got %+v, want empty", sys, d)
		}
		if got := ConfigPath(sys, nil, ""); got != "" {
			t.Errorf("%v config path: %q", sys, got)
		}
		if got := DatabasePath(sys, nil, ""); got != "" {
			t.Errorf("%v database path: %q", sys, got)
		}
		if got := WritesLogPath(sys, nil, ""); got != "" {
			t.Errorf("%v writes log path: %q", sys, got)
		}
		if got := AttachmentsDir(sys, nil, ""); got != "" {
			t.Errorf("%v attachments dir: %q", sys, got)
		}
		if got := PiecesPath(sys, nil, ""); got != "" {
			t.Errorf("%v pieces path: %q", sys, got)
		}
	}
	if got := BaseINIDefault(SystemWindows, nil, ""); got != "" {
		t.Errorf("windows BaseINIDefault with empty env: %q", got)
	}
	if got := ResolveJournalPath(SystemWindows, nil, "", `D:\tmp\assistant.db`); got != `D:\tmp\ecritures.log` {
		t.Errorf("journal beside explicit db when default is unknown: %q", got)
	}
}
