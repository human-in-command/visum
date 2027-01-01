package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestIsAbsolutePath(t *testing.T) {
	for _, c := range []struct {
		sys  System
		path string
		want bool
	}{
		{SystemWindows, `C:\Users\dana\AppData\Local`, true},
		{SystemWindows, `c:/Users/dana/AppData/Local`, true},
		{SystemWindows, `\\server\share\dir`, true},
		{SystemWindows, `\AppData\Local\assistant\assistant.db`, false},
		{SystemWindows, `D:AppData\Local`, false},
		{SystemWindows, `AppData\Local`, false},
		{SystemWindows, "", false},
		{SystemLinux, "/home/dana/.local/state/assistant/assistant.db", true},
		{SystemLinux, "~/.local/state/assistant/assistant.db", false},
		{SystemLinux, "relative/assistant.db", false},
		{SystemLinux, "", false},
		{SystemMacOS, "/Users/dana/.local/state/assistant/assistant.db", true},
		{SystemMacOS, "Users/dana", false},
	} {
		if got := IsAbsolutePath(c.sys, c.path); got != c.want {
			t.Errorf("IsAbsolutePath(%v, %q) = %v, want %v", c.sys, c.path, got, c.want)
		}
	}
}

func TestDefaultDatabasePathWindows(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		env  map[string]string
		home string
		want string
	}{
		{
			name: "LOCALAPPDATA",
			env:  map[string]string{"LOCALAPPDATA": `C:\Users\dana\AppData\Local`},
			want: `C:\Users\dana\AppData\Local\assistant\assistant.db`,
		},
		{
			name: "case-insensitive LocalAppData",
			env:  map[string]string{"LocalAppData": `D:\Profiles\dana\Local`},
			want: `D:\Profiles\dana\Local\assistant\assistant.db`,
		},
		{
			name: "forward slashes and trailing separator",
			env:  map[string]string{"LOCALAPPDATA": "C:/Users/dana/AppData/Local/"},
			want: `C:\Users\dana\AppData\Local\assistant\assistant.db`,
		},
		{
			name: "USERPROFILE fallback",
			env:  map[string]string{"USERPROFILE": `D:\Users\dana`},
			want: `D:\Users\dana\AppData\Local\assistant\assistant.db`,
		},
		{
			name: "home fallback",
			home: `C:\Users\dana`,
			want: `C:\Users\dana\AppData\Local\assistant\assistant.db`,
		},
		{
			name: "percent kept literal",
			env:  map[string]string{"LOCALAPPDATA": `C:\Users\100%\AppData\Local`},
			want: `C:\Users\100%\AppData\Local\assistant\assistant.db`,
		},
		{
			name: "UNC path",
			env:  map[string]string{"LOCALAPPDATA": `\\files\profiles\dana\Local`},
			want: `\\files\profiles\dana\Local\assistant\assistant.db`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := DefaultDatabasePath(SystemWindows, c.env, c.home, tr)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
			if !IsAbsolutePath(SystemWindows, got) {
				t.Errorf("path %q is not absolute", got)
			}
		})
	}
}

func TestDefaultDatabasePathRefusals(t *testing.T) {
	en, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	fr, err := NewTranslator("fr")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		sys  System
		env  map[string]string
		home string
		want string
	}{
		{"windows empty", SystemWindows, nil, "", "LOCALAPPDATA"},
		{"windows drive-relative LOCALAPPDATA", SystemWindows, map[string]string{"LOCALAPPDATA": `\AppData\Local`}, "", "LOCALAPPDATA"},
		{"windows relative LOCALAPPDATA", SystemWindows, map[string]string{"LOCALAPPDATA": `AppData\Local`}, `C:\Users\dana`, "LOCALAPPDATA"},
		{"windows relative USERPROFILE", SystemWindows, map[string]string{"USERPROFILE": `Users\dana`}, "", "LOCALAPPDATA"},
		{"linux empty", SystemLinux, nil, "", "HOME"},
		{"linux relative HOME", SystemLinux, map[string]string{"HOME": "home/dana"}, "", "HOME"},
		{"macos empty", SystemMacOS, nil, "", "HOME"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, tr := range []*Translator{en, fr} {
				got, err := DefaultDatabasePath(c.sys, c.env, c.home, tr)
				if err == nil {
					t.Fatalf("lang %s: expected error, got %q", tr.Language(), got)
				}
				var app *AppError
				if !errors.As(err, &app) {
					t.Fatalf("lang %s: expected AppError, got %T", tr.Language(), err)
				}
				if app.Exit() != ExitUsage || app.Block().Code != "config_invalid" {
					t.Errorf("lang %s: code %q exit %d", app.Block().Code, app.Block().Code, app.Exit())
				}
				if !strings.Contains(app.Reason, c.want) {
					t.Errorf("lang %s: reason %q does not name %q", tr.Language(), app.Reason, c.want)
				}
				if strings.TrimSpace(app.Fix) == "" {
					t.Errorf("lang %s: empty fix", tr.Language())
				}
			}
		})
	}
}

func TestResolveDatabasePath(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	winEnv := map[string]string{"LOCALAPPDATA": `C:\Users\dana\AppData\Local`}

	got, err := ResolveDatabasePath(SystemWindows, winEnv, "", DefaultINIWithEnv(SystemWindows, winEnv, ""), "", nil, tr)
	if err != nil || !got.IsDefault || got.Path != `C:\Users\dana\AppData\Local\assistant\assistant.db` {
		t.Errorf("windows default from env ini: %+v, %v", got, err)
	}

	got, err = ResolveDatabasePath(SystemWindows, winEnv, "", DefaultINI(SystemWindows), "", nil, tr)
	if err != nil || !got.IsDefault || got.Path != `C:\Users\dana\AppData\Local\assistant\assistant.db` {
		t.Errorf("windows default from bare ini: %+v, %v", got, err)
	}

	if _, err := ResolveDatabasePath(SystemWindows, nil, "", DefaultINI(SystemWindows), "", nil, tr); err == nil {
		t.Error("windows missing env and home should fail")
	}

	got, err = ResolveDatabasePath(SystemWindows, nil, "", DefaultINI(SystemWindows), `D:\custom\x.db`, nil, tr)
	if err != nil || got.IsDefault || got.Path != `D:\custom\x.db` {
		t.Errorf("flag override without env: %+v, %v", got, err)
	}

	got, err = ResolveDatabasePath(SystemWindows, map[string]string{"ASSISTANT_DB": `E:\env\x.db`}, "", DefaultINI(SystemWindows), "", nil, tr)
	if err != nil || got.IsDefault || got.Path != `E:\env\x.db` {
		t.Errorf("env override without LOCALAPPDATA: %+v, %v", got, err)
	}

	explicitINI := DefaultINIWithEnv(SystemWindows, winEnv, "")
	_ = explicitINI.Set("database", "path", `E:\custom\assistant.db`)
	got, err = ResolveDatabasePath(SystemWindows, winEnv, "", explicitINI, "", nil, tr)
	if err != nil || got.IsDefault || got.Path != `E:\custom\assistant.db` {
		t.Errorf("explicit ini path: %+v, %v", got, err)
	}

	got, err = ResolveDatabasePath(SystemLinux, nil, "/home/dana", DefaultINI(SystemLinux), "", nil, tr)
	if err != nil || !got.IsDefault || got.Path != "/home/dana/.local/state/assistant/assistant.db" {
		t.Errorf("linux default: %+v, %v", got, err)
	}

	if _, err := ResolveDatabasePath(SystemLinux, nil, "", DefaultINI(SystemLinux), "", nil, tr); err == nil {
		t.Error("linux missing home should fail instead of returning tilde path")
	}

	tildeINI := DefaultINI(SystemLinux)
	_ = tildeINI.Set("database", "path", "~/custom/assistant.db")
	if _, err := ResolveDatabasePath(SystemLinux, nil, "", tildeINI, "", nil, tr); err == nil {
		t.Error("unexpanded tilde path should fail")
	}
	got, err = ResolveDatabasePath(SystemLinux, nil, "/home/dana", tildeINI, "", nil, tr)
	if err != nil || got.IsDefault || got.Path != "/home/dana/custom/assistant.db" {
		t.Errorf("linux custom tilde path: %+v, %v", got, err)
	}
}

func TestWindowsLegacyDatabaseCandidates(t *testing.T) {
	got := WindowsLegacyDatabaseCandidates([]string{"c", `C:\`, "D:/", "bad", "", `E:`}, `C:\Users\dana\AppData\Local\assistant\assistant.db`)
	want := []string{
		`C:\AppData\Local\assistant\assistant.db`,
		`D:\AppData\Local\assistant\assistant.db`,
		`E:\AppData\Local\assistant\assistant.db`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	sameAsDefault := WindowsLegacyDatabaseCandidates([]string{`C:\`, `D:\`}, `C:\AppData\Local\assistant\assistant.db`)
	if !reflect.DeepEqual(sameAsDefault, []string{`D:\AppData\Local\assistant\assistant.db`}) {
		t.Errorf("candidate equal to default must be skipped: %v", sameAsDefault)
	}
}

func TestFindWindowsLegacyDatabasesAndErrors(t *testing.T) {
	en, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	fr, err := NewTranslator("fr")
	if err != nil {
		t.Fatal(err)
	}
	defaultDB := `C:\Users\dana\AppData\Local\assistant\assistant.db`
	drives := []string{`C:\`, `D:\`, `E:\`}

	existing := map[string]bool{
		`D:\AppData\Local\assistant\assistant.db`: true,
	}
	exists := func(p string) bool { return existing[p] }

	found := FindWindowsLegacyDatabases(SystemWindows, defaultDB, drives, exists)
	if !reflect.DeepEqual(found, []string{`D:\AppData\Local\assistant\assistant.db`}) {
		t.Fatalf("single legacy db: got %v", found)
	}
	for _, tr := range []*Translator{en, fr} {
		app := WindowsLegacyDatabaseError(defaultDB, found, tr)
		if app == nil || app.Exit() != ExitConflict || app.Block().Code != "state_conflict" {
			t.Fatalf("lang %s: unexpected error %+v", tr.Language(), app)
		}
		if !strings.Contains(app.Reason, defaultDB) || !strings.Contains(app.Reason, `D:\AppData\Local\assistant\assistant.db`) {
			t.Errorf("lang %s: reason must name both paths: %q", tr.Language(), app.Reason)
		}
		for _, want := range []string{
			`Get-ScheduledTask -TaskPath '\Assistant\' -ErrorAction SilentlyContinue | Disable-ScheduledTask`,
			`Get-ScheduledTask -TaskPath '\Assistant\' -ErrorAction SilentlyContinue | Stop-ScheduledTask`,
			`robocopy 'D:\AppData\Local\assistant' 'C:\Users\dana\AppData\Local\assistant' /E /MOVE`,
		} {
			if !strings.Contains(app.Fix, want) {
				t.Errorf("lang %s: fix missing %q in %q", tr.Language(), want, app.Fix)
			}
		}
	}

	apostropheDB := `C:\Users\J. O'Neil\AppData\Local\assistant\assistant.db`
	quotedErr := WindowsLegacyDatabaseError(apostropheDB, found, en)
	if !strings.Contains(quotedErr.Fix, `'C:\Users\J. O''Neil\AppData\Local\assistant'`) {
		t.Errorf("apostrophe in path must be PowerShell-escaped: %q", quotedErr.Fix)
	}

	existing[`C:\AppData\Local\assistant\assistant.db`] = true
	many := FindWindowsLegacyDatabases(SystemWindows, defaultDB, drives, exists)
	wantMany := []string{
		`C:\AppData\Local\assistant\assistant.db`,
		`D:\AppData\Local\assistant\assistant.db`,
	}
	if !reflect.DeepEqual(many, wantMany) {
		t.Fatalf("multiple legacy dbs: got %v, want %v", many, wantMany)
	}
	for _, tr := range []*Translator{en, fr} {
		app := WindowsLegacyDatabaseError(defaultDB, many, tr)
		if app == nil || app.Exit() != ExitConflict {
			t.Fatalf("lang %s: unexpected error %+v", tr.Language(), app)
		}
		for _, want := range []string{
			defaultDB,
			`C:\AppData\Local\assistant\assistant.db`,
			`D:\AppData\Local\assistant\assistant.db`,
		} {
			if !strings.Contains(app.Reason, want) {
				t.Errorf("lang %s: reason missing %q in %q", tr.Language(), want, app.Reason)
			}
		}
		for _, want := range []string{
			`C:\AppData\Local\assistant`,
			`D:\AppData\Local\assistant`,
			`Disable-ScheduledTask`,
			`Stop-ScheduledTask`,
			`robocopy '<FOLDER>' 'C:\Users\dana\AppData\Local\assistant' /E /MOVE`,
		} {
			if !strings.Contains(app.Fix, want) {
				t.Errorf("lang %s: fix missing %q in %q", tr.Language(), want, app.Fix)
			}
		}
	}

	if got := FindWindowsLegacyDatabases(SystemLinux, defaultDB, drives, exists); len(got) != 0 {
		t.Errorf("non-windows must return nothing: %v", got)
	}

	existing[defaultDB] = true
	if got := FindWindowsLegacyDatabases(SystemWindows, defaultDB, drives, exists); len(got) != 0 {
		t.Errorf("existing default db must skip legacy check: %v", got)
	}

	if got := FindWindowsLegacyDatabases(SystemWindows, defaultDB, drives, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("no existing db must return nothing: %v", got)
	}
}
