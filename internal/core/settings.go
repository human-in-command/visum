// Guard: no personal setting may widen what can be sent (modes, mandates, phase, suspended sending) or hold a
// secret; a name outside the closed list is refused. (visum#166)

package core

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const SettingPrefix = "setting."

type Setting struct {
	Name       string
	Type       string
	Default    string
	Phrase     string
	Min        int
	Max        int
	HasINI     bool
	INISection string
	INIKeys    []string
	SpaceKeys  []string
}

var Settings = []Setting{
	{
		Name: "wake_hours", Type: "hours", Default: "8-20", Phrase: "msg.reglages.wake_hours",
		HasINI: true, INISection: CollectSection, INIKeys: []string{KeyStartHour, KeyEndHour},
		SpaceKeys: []string{KeyStartHour, KeyEndHour},
	},
	{
		Name: "wake_days", Type: "days", Default: "mon-fri", Phrase: "msg.reglages.wake_days",
		HasINI: true, INISection: CollectSection, INIKeys: []string{KeyWorkingDaysOnly},
		SpaceKeys: []string{KeyWorkingDaysOnly},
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

// Guardrail settings (phase, auto_suspendu, ...) are refused here: never read as personal settings.
func SettingByName(name string) (*Setting, bool) {
	for i := range Settings {
		if Settings[i].Name == name {
			return &Settings[i], true
		}
	}
	return nil, false
}

var daysToINI = map[string]string{"mon-fri": "1", "mon-sun": "0"}

var hoursPattern = regexp.MustCompile(`^(\d{1,2})h?\s*-\s*(\d{1,2})h?$`)

var digitsPattern = regexp.MustCompile(`^[0-9]{1,6}$`)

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
	default:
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

// SettingSpot names a setting and its space; "" means every space.
type SettingSpot struct {
	Name  string
	Space string
}

func SettingKey(name, space string) string {
	if space != "" {
		return SettingPrefix + name + "@" + space
	}
	return SettingPrefix + name
}

// Unknown names and values this version does not accept are left out, never read as a value.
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

func DeclaredSpaces(f *INIFile) []string {
	out := []string{}
	for _, section := range f.Sections() {
		if slug, ok := strings.CutPrefix(section, SectionSpace+"."); ok {
			out = append(out, slug)
		}
	}
	return out
}

func spaceSection(space string) string { return SectionSpace + "." + space }

// "", false when it says nothing. A value the type does not accept is shown as written, never as valid.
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

func falseWord(v string) bool { return falseWords[strings.ToLower(v)] }

func mapTrim(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = strings.TrimSpace(v)
	}
	return out
}

// Keeps the file's own values in the copy: reset returns to them.
func ApplySettings(f *INIFile, set map[SettingSpot]string) *INIFile {
	out := f.Clone()
	for i := range Settings {
		dropOverriddenKeys(out, &Settings[i], set)
	}
	for spot, value := range set {
		writeSettingSpot(out, spot, value)
	}
	return out
}

func dropOverriddenKeys(out *INIFile, s *Setting, set map[SettingSpot]string) {
	if len(s.SpaceKeys) == 0 {
		return
	}
	for _, section := range out.Sections() {
		space, ok := settingSpaceOfSection(out, section)
		if !ok {
			continue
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

func settingSpaceOfSection(f *INIFile, section string) (string, bool) {
	nature, slug, found := strings.Cut(section, ".")
	if !found || (nature != SectionSpace && nature != SectionAccount) {
		return "", false
	}
	if nature == SectionAccount {
		return orDefault(strings.TrimSpace(f.Opt(section, KeySpace)), "defaut"), true
	}
	return slug, true
}

func writeSettingSpot(out *INIFile, spot SettingSpot, value string) {
	s, known := SettingByName(spot.Name)
	if !known || !s.HasINI {
		return
	}
	section, keys := s.INISection, s.INIKeys
	if spot.Space != "" {
		section, keys = spaceSection(spot.Space), s.SpaceKeys
		if !out.HasSection(section) {
			return
		}
	}
	for i, key := range keys {
		iniValues := SettingToINI(s, value)
		if i < len(iniValues) {
			_ = out.Set(section, key, iniValues[i])
		}
	}
}

const (
	OriginSet          = "set"
	OriginAssistantINI = "assistant.ini"
	OriginDefault      = "default"
)

type SettingLine struct {
	Setting *Setting
	Space   string // "" = the general value
	Value   string
	Origin  string
}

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
