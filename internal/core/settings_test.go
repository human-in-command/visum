// Tests of the personal settings, ported from the Python `tests/test_reglages.py`: the closed list of
// eight, the refusals of the guardrail names, the written forms, `set > assistant.ini > default`, and
// the per-space values.
package core

import (
	"reflect"
	"testing"
)

func setting(t *testing.T, name string) *Setting {
	t.Helper()
	s, ok := SettingByName(name)
	if !ok {
		t.Fatalf("unknown setting %q", name)
	}
	return s
}

func TestTheClosedListOfSettings(t *testing.T) {
	want := []string{"wake_hours", "wake_days", "checkpoint_times", "quiet_minutes",
		"group_active_days", "reply_late_days", "case_late_days", "meeting_change_days",
		"auto_cap_hourly", "auto_cap_daily", "auto_block_attachments", SettingAccessMode, SettingMarking}
	got := make([]string, len(Settings))
	for i := range Settings {
		got[i] = Settings[i].Name
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the closed list: %v", got)
	}
}

func TestNothingThatWidensTheSends(t *testing.T) {
	for _, name := range []string{"phase", "auto_suspendu", "mode_" + CollectSection, "titulaire_nom",
		"adresses_titulaire", "envoi_mode"} {
		if _, ok := SettingByName(name); ok {
			t.Errorf("%q is a personal setting: it must keep its own command", name)
		}
	}
	for i := range Settings {
		s := &Settings[i]
		if s.HasINI && s.INISection != CollectSection && s.INISection != "checkpoints" &&
			s.INISection != "case" && (s.Name != SettingAccessMode || s.INISection != "general") {
			t.Errorf("%s lives in [%s]", s.Name, s.INISection)
		}
		for _, key := range s.SpaceKeys {
			switch key {
			case "heure_debut", "heure_fin", "jours_ouvres_seulement", "checkpoint_times":
			default:
				t.Errorf("%s overrides space key %q", s.Name, key)
			}
		}
		if s.Name == SettingAutoCapHourly || s.Name == SettingAutoCapDaily {
			if s.HasINI || len(s.SpaceKeys) != 0 || s.Default != "0" {
				t.Errorf("%s must be global-only and default to 0", s.Name)
			}
			if !CapChangeRequiresApproval(10, 20) || !CapChangeRequiresApproval(10, 0) {
				t.Errorf("%s must require owner approval to raise or clear", s.Name)
			}
		}
		if s.Name == SettingAutoBlockAttachments {
			if s.HasINI || len(s.SpaceKeys) != 0 || s.Default != "false" {
				t.Errorf("%s must be global-only and default to false", s.Name)
			}
			if BlockAttachmentsChangeRequiresApproval(false, true) || !BlockAttachmentsChangeRequiresApproval(true, false) {
				t.Errorf("%s must allow enabling freely and require approval to disable", s.Name)
			}
		}
		if s.Name == SettingAccessMode {
			if s.Default != AccessModeOpen || len(s.SpaceKeys) != 0 || s.INISection != "general" {
				t.Errorf("%s must default to open, global-only, in [general]", s.Name)
			}
			if AccessModeChangeRequiresApproval(AccessModeProtected, AccessModeOpen) != true ||
				AccessModeChangeRequiresApproval(AccessModeOpen, AccessModeProtected) ||
				AccessModeChangeRequiresApproval(AccessModeOpen, AccessModeOpen) ||
				AccessModeChangeRequiresApproval(AccessModeProtected, AccessModeProtected) {
				t.Errorf("%s must require owner approval only to relax protected to open", s.Name)
			}
		}
	}
}

func TestSettingValuesAccepted(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"wake_hours", "8h - 20h", "8-20"},
		{"wake_hours", "0-24", "0-24"},
		{"wake_days", "MON-SUN", "mon-sun"},
		{"checkpoint_times", "13h 8:30", "08:30, 13:00"},
		{"quiet_minutes", "0", "0"},
		{"reply_late_days", "03", "3"},
		{"auto_block_attachments", "TRUE", "true"},
		{"auto_block_attachments", "1", "true"},
		{"auto_block_attachments", "false", "false"},
		{"auto_block_attachments", "0", "false"},
		{SettingAccessMode, "open", "open"},
		{SettingAccessMode, " PROTECTED ", "protected"},
		{SettingAccessMode, "Protected", "protected"},
	}
	for _, c := range cases {
		got, err := AnalyzeSetting(setting(t, c.name), c.in)
		if err != nil || got != c.want {
			t.Errorf("analyze(%s, %q) = %q, %v; want %q", c.name, c.in, got, err, c.want)
		}
	}
}

func TestSettingValuesRefused(t *testing.T) {
	for _, c := range []struct{ name, in string }{
		{"wake_hours", "20-8"}, {"wake_hours", "8-25"}, {"wake_hours", "8"},
		{"wake_days", "sat"}, {"checkpoint_times", ""}, {"checkpoint_times", "noon"},
		{"quiet_minutes", "31"}, {"quiet_minutes", "-1"}, {"group_active_days", "0"},
		{"reply_late_days", "2.5"},
		{"auto_block_attachments", "maybe"}, {"auto_block_attachments", ""},
		{SettingAccessMode, "guarded"}, {SettingAccessMode, ""},
	} {
		if _, err := AnalyzeSetting(setting(t, c.name), c.in); err == nil {
			t.Errorf("analyze(%s, %q) was accepted", c.name, c.in)
		}
	}
}

func TestBuiltInValuesAreTheDefaultsShown(t *testing.T) {
	for _, line := range SettingLines(DefaultINI(SystemLinux), map[SettingSpot]string{}) {
		if line.Space != "" {
			continue
		}
		if line.Value != line.Setting.Default || line.Origin != OriginDefault {
			t.Errorf("%s: %q from %q", line.Setting.Name, line.Value, line.Origin)
		}
		if got, err := AnalyzeSetting(line.Setting, line.Setting.Default); err != nil || got != line.Setting.Default {
			t.Errorf("%s: its default is not its written form", line.Setting.Name)
		}
	}
}

func TestStoredValuesThatMeanNothingAreLeftOut(t *testing.T) {
	got := SettingsFromKeys(map[string]string{
		"setting.quiet_minutes":      "5",
		"setting.quiet_minutes@home": "5",
		"setting.unknown":            "1",
		"setting.wake_hours":         "x",
		"setting.wake_hours@home":    "9-22",
		"phase":                      "adoption",
	})
	want := map[SettingSpot]string{
		{Name: "quiet_minutes"}:             "5",
		{Name: "wake_hours", Space: "home"}: "9-22",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("from keys: %+v", got)
	}
}

func TestSetThenINIThenDefault(t *testing.T) {
	withCase := DefaultINI(SystemLinux)
	_ = withCase.Set("case", "waiting_owner_days", "8")
	find := func(lines []SettingLine, name, space string) *SettingLine {
		for i := range lines {
			if lines[i].Setting.Name == name && lines[i].Space == space {
				return &lines[i]
			}
		}
		return nil
	}
	line := find(SettingLines(DefaultINI(SystemLinux), map[SettingSpot]string{}), "case_late_days", "")
	if line.Value != "5" || line.Origin != OriginDefault {
		t.Errorf("default: %+v", line)
	}
	line = find(SettingLines(withCase, map[SettingSpot]string{}), "case_late_days", "")
	if line.Value != "8" || line.Origin != OriginAssistantINI {
		t.Errorf("assistant.ini: %+v", line)
	}
	set := map[SettingSpot]string{{Name: "case_late_days"}: "3"}
	line = find(SettingLines(withCase, set), "case_late_days", "")
	if line.Value != "3" || line.Origin != OriginSet {
		t.Errorf("set: %+v", line)
	}
	applied := ApplySettings(withCase, set)
	if v := applied.Opt("case", "waiting_owner_days"); v != "3" {
		t.Errorf("applied: %q", v)
	}
	if v := withCase.Opt("case", "waiting_owner_days"); v != "8" {
		t.Errorf("the file's own values are kept for reset: %q", v)
	}
}

func TestAccessModeSetThenINIThenDefault(t *testing.T) {
	withINI := DefaultINI(SystemLinux)
	_ = withINI.Set("general", SettingAccessMode, "protected")
	find := func(lines []SettingLine) *SettingLine {
		for i := range lines {
			if lines[i].Setting.Name == SettingAccessMode && lines[i].Space == "" {
				return &lines[i]
			}
		}
		return nil
	}
	line := find(SettingLines(DefaultINI(SystemLinux), map[SettingSpot]string{}))
	if line == nil || line.Value != AccessModeOpen || line.Origin != OriginDefault {
		t.Errorf("default: %+v", line)
	}
	line = find(SettingLines(withINI, map[SettingSpot]string{}))
	if line == nil || line.Value != AccessModeProtected || line.Origin != OriginAssistantINI {
		t.Errorf("assistant.ini: %+v", line)
	}
	set := map[SettingSpot]string{{Name: SettingAccessMode}: AccessModeProtected}
	line = find(SettingLines(DefaultINI(SystemLinux), set))
	if line == nil || line.Value != AccessModeProtected || line.Origin != OriginSet {
		t.Errorf("set: %+v", line)
	}
	if got := EffectiveAccessMode(withINI, "", false); got != AccessModeProtected {
		t.Errorf("INI protected, no set value: %q", got)
	}
	if got := EffectiveAccessMode(DefaultINI(SystemLinux), "open", true); got != AccessModeOpen {
		t.Errorf("the set value wins over the INI one: %q", got)
	}
}

func TestOneSpace(t *testing.T) {
	conf := withDefaults(t, `[espace.home]
heure_fin = 22
[espace.work]
[compte.acc-1]
espace = home
provider = gmail
`)
	find := func(set map[SettingSpot]string, name, space string) *SettingLine {
		lines := SettingLines(conf, set)
		for i := range lines {
			if lines[i].Setting.Name == name && lines[i].Space == space {
				return &lines[i]
			}
		}
		return nil
	}
	line := find(map[SettingSpot]string{}, "wake_hours", "home")
	if line == nil || line.Value != "8-22" || line.Origin != OriginAssistantINI {
		t.Errorf("the space's own window: %+v", line)
	}
	if line := find(map[SettingSpot]string{}, "wake_hours", "work"); line != nil {
		t.Errorf("a space that says nothing shows no line: %+v", line)
	}
	set := map[SettingSpot]string{
		{Name: "wake_hours"}: "9-18", {Name: "wake_days", Space: "home"}: "mon-sun",
		{Name: "checkpoint_times", Space: "home"}: "19:00", {Name: "wake_hours", Space: "gone"}: "1-2",
	}
	if line := find(set, "wake_hours", "home"); line != nil {
		t.Errorf("the general set value wins over the file: %+v", line)
	}
	if line := find(set, "wake_days", "home"); line == nil || line.Origin != OriginSet || line.Value != "mon-sun" {
		t.Errorf("the space's set value: %+v", line)
	}
	applied := ApplySettings(conf, set)
	if applied.HasSection("espace.gone") {
		t.Error("a space no longer declared is left out")
	}
	table, err := ReadScheduleTable(applied)
	if err != nil {
		t.Fatalf("schedules: %v", err)
	}
	if got := table.ResolveSchedule("acc-1", ""); !sameTimes(got.Times, []TimeOfDay{{Hour: 19}}) {
		t.Errorf("the account follows its space's applied times: %+v", got.Times)
	}
	start, end, weekdays, err := CollectionWindow(applied)
	if err != nil || start != 9 || end != 18 || !weekdays {
		t.Errorf("the applied window: %d-%d %v %v", start, end, weekdays, err)
	}
}

func TestAValueSetForAllWinsOverTheFileOfEachSpace(t *testing.T) {
	conf := withDefaults(t, `[espace.home]
heure_debut = 7
heure_fin = 23
jours_ouvres_seulement = 0
checkpoint_times = 19:00
[espace.work]
heure_debut = 7
heure_fin = 23
jours_ouvres_seulement = 0
checkpoint_times = 10:00
[compte.acc-1]
espace = home
checkpoint_times = 21:00
[compte.acc-2]
espace = work
`)
	set := map[SettingSpot]string{
		{Name: "wake_hours"}: "9-19", {Name: "wake_days"}: "mon-fri", {Name: "checkpoint_times"}: "08:00",
	}
	windowOf := func(f *INIFile, slug string) (int, int, bool) {
		sa, err := ReadSpaces(f)
		if err != nil {
			t.Fatalf("spaces: %v", err)
		}
		gs, ge, gw, _ := CollectionWindow(f)
		for _, e := range sa.Spaces {
			if e.Slug != slug {
				continue
			}
			if e.HourStart != nil {
				gs = *e.HourStart
			}
			if e.HourEnd != nil {
				ge = *e.HourEnd
			}
			if e.WeekdaysOnly != nil {
				gw = *e.WeekdaysOnly
			}
		}
		return gs, ge, gw
	}
	applied := ApplySettings(conf, set)
	if s, e, w := windowOf(applied, "home"); s != 9 || e != 19 || !w {
		t.Errorf("home: %d-%d weekdays=%v", s, e, w)
	}
	if s, e, w := windowOf(applied, "work"); s != 9 || e != 19 || !w {
		t.Errorf("work: %d-%d weekdays=%v", s, e, w)
	}
	table, _ := ReadScheduleTable(applied)
	if got := table.ResolveSchedule("acc-1", ""); !sameTimes(got.Times, []TimeOfDay{{Hour: 8}}) {
		t.Errorf("acc-1 follows the applied times: %+v", got.Times)
	}
	// a space with its own set value keeps it
	set[SettingSpot{Name: "wake_hours", Space: "home"}] = "6-22"
	set[SettingSpot{Name: "wake_days", Space: "home"}] = "mon-sun"
	set[SettingSpot{Name: "checkpoint_times", Space: "home"}] = "20:00"
	applied = ApplySettings(conf, set)
	if s, e, w := windowOf(applied, "home"); s != 6 || e != 22 || w { // mon-sun: weekdays only FALSE
		t.Errorf("home with its own set value: %d-%d %v", s, e, w)
	}
	table, _ = ReadScheduleTable(applied)
	if got := table.ResolveSchedule("acc-1", ""); !sameTimes(got.Times, []TimeOfDay{{Hour: 20}}) {
		t.Errorf("acc-1 follows its space's own set times: %+v", got.Times)
	}
	// reset: back to the file
	applied = ApplySettings(conf, map[SettingSpot]string{})
	if s, e, w := windowOf(applied, "home"); s != 7 || e != 23 || w { // the file says jours_ouvres_seulement = 0
		t.Errorf("reset home: %d-%d %v", s, e, w)
	}
	table, _ = ReadScheduleTable(applied)
	if got := table.ResolveSchedule("acc-1", ""); !sameTimes(got.Times, []TimeOfDay{{Hour: 21}}) {
		t.Errorf("reset acc-1: %+v", got.Times)
	}
}

func TestGeneralDaysAndSettingKey(t *testing.T) {
	if got := SettingKey("wake_hours", "home"); got != "setting.wake_hours@home" {
		t.Errorf("key: %q", got)
	}
	if got := SettingKey("wake_hours", ""); got != "setting.wake_hours" {
		t.Errorf("key: %q", got)
	}
	applied := ApplySettings(DefaultINI(SystemLinux), map[SettingSpot]string{{Name: "wake_days"}: "mon-sun"})
	if _, end, weekdays, err := CollectionWindow(applied); err != nil || end != 20 || weekdays {
		t.Errorf("general days: %d %v %v", end, weekdays, err)
	}
	if got, err := SettingInt(map[SettingSpot]string{{Name: "quiet_minutes"}: "5"}, "quiet_minutes"); err != nil || got != 5 {
		t.Errorf("set int: %d %v", got, err)
	}
	if got, err := SettingInt(nil, "quiet_minutes"); err != nil || got != 2 {
		t.Errorf("default int: %d %v", got, err)
	}
	if _, err := SettingInt(nil, "phase"); err == nil {
		t.Error("a guardrail name is not a whole-number setting")
	}
}
