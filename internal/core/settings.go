// Personal settings (ported from `assistant/noyau/reglages.py`, visum#166), pure: the one closed list of
// what `visum setting` may read and change, the written form of each value, and which value wins — a value
// set with `setting set` over `assistant.ini`, which over the default. Nothing here may widen what can be
// sent (send modes, mandates, phase, suspended sending), nor hold an account or a secret: those keep
// their own commands, and a name outside the list is refused.

package core

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// SettingPrefix is the key prefix of a set value in the `reglage` table.
const SettingPrefix = "setting."

// Setting is one personal setting of the closed list (`Reglage`): its type, its default, and where it
// lives in `assistant.ini` — generally, and per space for the settings that have a place there.
type Setting struct {
	Name       string
	Type       string // hours | days | times | int | bool
	Default    string
	Phrase     string // key of the sentence shown to the owner (locales)
	Min        int    // bounds of an int setting
	Max        int
	HasINI     bool // a place in assistant.ini: INISection + INIKeys
	INISection string
	INIKeys    []string
	SpaceKeys  []string // keys in [espace.<slug>]: the setting may be set for one space
}

// Settings is the closed list of the personal settings (`REGLAGES`).
var Settings = []Setting{
	{
		Name: "wake_hours", Type: "hours", Default: "8-20", Phrase: "msg.reglages.wake_hours",
		HasINI: true, INISection: CollectSection, INIKeys: []string{"heure_debut", "heure_fin"},
		SpaceKeys: []string{"heure_debut", "heure_fin"},
	},
	{
		Name: "wake_days", Type: "days", Default: "mon-fri", Phrase: "msg.reglages.wake_days",
		HasINI: true, INISection: CollectSection, INIKeys: []string{"jours_ouvres_seulement"},
		SpaceKeys: []string{"jours_ouvres_seulement"},
	},
	{
		Name: "checkpoint_times", Type: "times", Default: DefaultCheckpointText["times"],
		Phrase: "msg.reglages.checkpoint_times",
		HasINI: true, INISection: CheckpointSection, INIKeys: []string{"times"},
		SpaceKeys: []string{CheckpointPrefix + "times"},
	},
	{
		Name: "quiet_minutes", Type: "int", Default: "2", Phrase: "msg.reglages.quiet_minutes",
		Min: 0, Max: 30,
	},
	{
		Name: "group_active_days", Type: "int", Default: "120", Phrase: "msg.reglages.group_active_days",
		Min: 1, Max: 3650,
	},
	{
		Name: "reply_late_days", Type: "int", Default: "2", Phrase: "msg.reglages.reply_late_days",
		Min: 1, Max: 60,
	},
	{
		Name: "case_late_days", Type: "int", Default: "5", Phrase: "msg.reglages.case_late_days",
		Min: 1, Max: 60,
		HasINI: true, INISection: "case", INIKeys: []string{"waiting_owner_days"},
	},
	{
		Name: "meeting_change_days", Type: "int", Default: "7", Phrase: "msg.reglages.meeting_change_days",
		Min: 1, Max: 14,
	},
	{
		Name: SettingAutoCapHourly, Type: "int", Default: "0", Phrase: "msg.reglages.auto_cap_hourly",
		Min: 0, Max: 100000,
	},
	{
		Name: SettingAutoCapDaily, Type: "int", Default: "0", Phrase: "msg.reglages.auto_cap_daily",
		Min: 0, Max: 100000,
	},
	{
		Name: SettingAutoBlockAttachments, Type: "bool", Default: "false", Phrase: "msg.reglages.auto_block_attachments",
	},
	{
		Name: SettingAccessMode, Type: "access_mode", Default: AccessModeOpen, Phrase: "msg.reglages.access_mode",
		HasINI: true, INISection: "general", INIKeys: []string{SettingAccessMode},
	},
	{
		Name: SettingMarking, Type: "bool", Default: "false", Phrase: "msg.reglages.marking",
	},
}

// SettingByName answers the setting a command names, false when the name is not in the closed list: the
// guardrail settings (`phase`, `auto_suspendu`, ...) are refused here, never read as a personal setting.
func SettingByName(name string) (*Setting, bool) {
	for i := range Settings {
		if Settings[i].Name == name {
			return &Settings[i], true
		}
	}
	return nil, false
}

// daysToINI is the INI spelling of a days value: `jours_ouvres_seulement` (`JOURS`).
var daysToINI = map[string]string{"mon-fri": "1", "mon-sun": "0"}

// hoursPattern is a wake window as entered: `8-20`, `8h - 20h` (`_RE_HEURES`).
var hoursPattern = regexp.MustCompile(`^(\d{1,2})h?\s*-\s*(\d{1,2})h?$`)

// digitsPattern is a whole number as entered: digits only (`re.fullmatch(r"[0-9]{1,6}", ...)`).
var digitsPattern = regexp.MustCompile(`^[0-9]{1,6}$`)

// AnalyzeSetting reads a value in its one written form (`analyser`): the answer is the normalized value,
// the error says what is accepted.
func AnalyzeSetting(s *Setting, text string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(text))
	switch s.Type {
	case "hours":
		m := hoursPattern.FindStringSubmatch(t)
		if m == nil {
			return "", fmt.Errorf("8-20")
		}
		start, end := mustAtoi(m[1]), mustAtoi(m[2])
		if start < 0 || start >= end || end > 24 {
			return "", fmt.Errorf("8-20")
		}
		return fmt.Sprintf("%d-%d", start, end), nil
	case "days":
		if _, ok := daysToINI[t]; !ok {
			return "", fmt.Errorf("mon-fri | mon-sun")
		}
		return t, nil
	case "times":
		times, err := ParseCheckpointTimes(t, s.Name)
		if err != nil {
			return "", fmt.Errorf("08:00, 13:00")
		}
		labels := make([]string, len(times))
		for i, tod := range times {
			labels[i] = FormatCheckpointTime(tod)
		}
		return strings.Join(labels, ", "), nil
	case "bool":
		switch t {
		case "true", "1", "yes", "on":
			return "true", nil
		case "false", "0", "no", "off":
			return "false", nil
		default:
			return "", fmt.Errorf("true | false")
		}
	case "access_mode":
		switch t {
		case AccessModeOpen, AccessModeProtected:
			return t, nil
		default:
			return "", fmt.Errorf("open | protected")
		}
	default: // int
		if !digitsPattern.MatchString(t) {
			return "", fmt.Errorf("%d-%d", s.Min, s.Max)
		}
		n, err := strconv.Atoi(t)
		if err != nil || n < s.Min || n > s.Max {
			return "", fmt.Errorf("%d-%d", s.Min, s.Max)
		}
		return strconv.Itoa(n), nil
	}
}

// SettingSpot is where a set value holds: a setting name, and the space it was set for ("" = every one).
type SettingSpot struct {
	Name  string
	Space string
}

// SettingKey is the key of a set value in the `reglage` table (`cle`).
func SettingKey(name, space string) string {
	if space != "" {
		return SettingPrefix + name + "@" + space
	}
	return SettingPrefix + name
}

// SettingsFromKeys reads the set values out of the rows of the `reglage` table (`depuis_cles`): unknown
// names, values this version does not accept, and a space on a setting that has none, are left out —
// never read as a value.
func SettingsFromKeys(rows map[string]string) map[SettingSpot]string {
	out := map[SettingSpot]string{}
	for key, value := range rows {
		rest, ok := strings.CutPrefix(key, SettingPrefix)
		if !ok {
			continue
		}
		name, space, _ := strings.Cut(rest, "@")
		s, known := SettingByName(name)
		if !known || (space != "" && len(s.SpaceKeys) == 0) {
			continue
		}
		parsed, err := AnalyzeSetting(s, value)
		if err != nil {
			continue
		}
		out[SettingSpot{Name: name, Space: space}] = parsed
	}
	return out
}

// SettingToINI is the INI spelling of a value (`vers_ini`): the keys of its place, in order.
func SettingToINI(s *Setting, value string) []string {
	switch s.Type {
	case "hours":
		return strings.Split(value, "-")
	case "days":
		return []string{daysToINI[value]}
	default:
		return []string{value}
	}
}

// DeclaredSpaces lists the slugs of the `[espace.*]` sections, in file order (`espaces_declares`).
func DeclaredSpaces(f *INIFile) []string {
	out := []string{}
	for _, section := range f.Sections() {
		if slug, ok := strings.CutPrefix(section, "espace."); ok {
			out = append(out, slug)
		}
	}
	return out
}

// spaceSection is the section of a space.
func spaceSection(space string) string { return "espace." + space }

// ReadSettingINI is what `assistant.ini` (built-in values included) says of a setting, as it is shown
// (`lire_ini`): "", false when it says nothing. A space that overrides reads its own keys over the
// general ones; a value the type does not accept is shown as written, never as if it were valid.
func ReadSettingINI(f *INIFile, s *Setting, space string) (string, bool) {
	if !s.HasINI {
		return "", false
	}
	values := make([]string, len(s.INIKeys))
	for i, key := range s.INIKeys {
		values[i] = f.Opt(s.INISection, key)
	}
	if space != "" {
		if len(s.SpaceKeys) == 0 {
			return "", false
		}
		own := make([]string, len(s.SpaceKeys))
		any := false
		for i, key := range s.SpaceKeys {
			own[i] = strings.TrimSpace(f.Opt(spaceSection(space), key))
			if own[i] != "" {
				any = true
			}
		}
		if !any {
			return "", false
		}
		for i := range own {
			if own[i] == "" {
				own[i] = values[i]
			}
		}
		values = own
	}
	for _, v := range values {
		if strings.TrimSpace(v) == "" {
			return "", false
		}
	}
	if s.Type == "days" {
		if falseWord(strings.TrimSpace(values[0])) {
			return "mon-sun", true
		}
		return "mon-fri", true
	}
	text := strings.Join(mapTrim(values), "-")
	parsed, err := AnalyzeSetting(s, text)
	if err != nil {
		return text, true
	}
	return parsed, true
}

// falseWord reads one INI boolean word (`_FAUX`).
func falseWord(v string) bool { return falseWords[strings.ToLower(v)] }

// mapTrim trims every value of a list.
func mapTrim(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = strings.TrimSpace(v)
	}
	return out
}

// ApplySettings lays the set values over a copy of the configuration (`appliquer`): a value set without a
// space holds for every space but those with their own set value — what the file says of the other spaces,
// and of the accounts of a space whose value is set, gives way. A space that is no longer declared is
// left out. The file's own values are kept for `reset`.
func ApplySettings(f *INIFile, set map[SettingSpot]string) *INIFile {
	out := f.Clone()
	for i := range Settings {
		s := &Settings[i]
		if len(s.SpaceKeys) == 0 {
			continue
		}
		for _, section := range out.Sections() {
			nature, slug, found := strings.Cut(section, ".")
			if !found || (nature != "espace" && nature != "compte") {
				continue
			}
			space := slug
			if nature == "compte" {
				space = orDefault(strings.TrimSpace(out.Opt(section, "espace")), "defaut")
			}
			_, general := set[SettingSpot{Name: s.Name}]
			_, own := set[SettingSpot{Name: s.Name, Space: space}]
			if general || own {
				for _, key := range s.SpaceKeys {
					out.Delete(section, key)
				}
			}
		}
	}
	for spot, value := range set {
		s, known := SettingByName(spot.Name)
		if !known || !s.HasINI {
			continue
		}
		section, keys := s.INISection, s.INIKeys
		if spot.Space != "" {
			section, keys = spaceSection(spot.Space), s.SpaceKeys
			if !out.HasSection(section) {
				continue // a space that is no longer declared is left out
			}
		}
		for i, key := range keys {
			iniValues := SettingToINI(s, value)
			if i < len(iniValues) {
				_ = out.Set(section, key, iniValues[i])
			}
		}
	}
	return out
}

// SettingOrigin says where a shown value comes from.
const (
	OriginSet          = "set"
	OriginAssistantINI = "assistant.ini"
	OriginDefault      = "default"
)

// SettingLine is one line of `setting list` (`lignes`): a setting, the space it was read for, its value
// and where the value comes from.
type SettingLine struct {
	Setting *Setting
	Space   string // "" = the general value
	Value   string
	Origin  string // set | assistant.ini | default
}

// SettingLines lists the settings as `setting list` shows them (`lignes`): one line per setting, plus one
// per space that has its own value. F is the configuration as the file gives it, set the values set with
// `setting set`.
func SettingLines(f *INIFile, set map[SettingSpot]string) []SettingLine {
	out := []SettingLine{}
	inService := ApplySettings(f, set)
	for i := range Settings {
		s := &Settings[i]
		general := s.Default
		if v, ok := ReadSettingINI(f, s, ""); ok {
			general = v
		}
		if v, isSet := set[SettingSpot{Name: s.Name}]; isSet {
			out = append(out, SettingLine{Setting: s, Value: v, Origin: OriginSet})
		} else {
			origin := OriginDefault
			if general != s.Default {
				origin = OriginAssistantINI
			}
			out = append(out, SettingLine{Setting: s, Value: general, Origin: origin})
		}
		if len(s.SpaceKeys) == 0 {
			continue
		}
		for _, space := range DeclaredSpaces(f) {
			if v, isSet := set[SettingSpot{Name: s.Name, Space: space}]; isSet {
				out = append(out, SettingLine{Setting: s, Space: space, Value: v, Origin: OriginSet})
				continue
			}
			if own, ok := ReadSettingINI(inService, s, space); ok {
				out = append(out, SettingLine{Setting: s, Space: space, Value: own, Origin: OriginAssistantINI})
			}
		}
	}
	return out
}

// SettingInt is the value in use of a whole-number setting that has no place in `assistant.ini`
// (`entier`): the set value, else the default.
func SettingInt(set map[SettingSpot]string, name string) (int, error) {
	s, known := SettingByName(name)
	if !known {
		return 0, fmt.Errorf("unknown setting %q", name)
	}
	value := s.Default
	if v, isSet := set[SettingSpot{Name: name}]; isSet {
		value = v
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("setting %s: %w", name, err)
	}
	return n, nil
}
