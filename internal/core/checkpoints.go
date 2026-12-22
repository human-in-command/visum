// Checkpoint schedules (ported from `assistant/noyau/points.py`, visum#30), pure: when the checkpoints
// ring, on which days, and the two weekly moments. The most specific scope wins: account > space >
// defaults (a channel follows its account). This file reads the schedules out of the configuration and
// resolves them per scope; the moments of a resolved schedule in time live in checkpoint_moments.go, and
// the time arithmetic both share lives in time.go. Days are numbered as the Python implementation numbers
// them: Monday 0 to Sunday 6.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// WeekdayNames is the three-letter day names, Monday first (`JOURS`).
var WeekdayNames = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// DefaultCheckpointText is the built-in schedule as the configuration writes it (`TEXTE_DEFAUT`).
var DefaultCheckpointText = map[string]string{
	"times":         "08:00, 13:00, 17:00",
	"days":          "mon-fri",
	"weekly_report": "fri 17:00",
	"weekly_review": "fri 08:00",
}

// CheckpointSection is the section of the default schedule; CheckpointPrefix is the key prefix of a space
// or account override.
const (
	CheckpointSection = "checkpoints"
	CheckpointPrefix  = "checkpoint_"
)

// ScheduleKeys are the four keys of a schedule (`CLES`).
var ScheduleKeys = []string{"times", "days", "weekly_report", "weekly_review"}

// WeeklyMoment is one weekly moment: a day (Monday 0) and a wall time.
type WeeklyMoment struct {
	Day  int
	Time TimeOfDay
}

// Schedule is a resolved schedule: every key holds a value (`horaire` resolved).
type Schedule struct {
	Times        []TimeOfDay
	Days         []int
	WeeklyReport WeeklyMoment
	WeeklyReview WeeklyMoment
}

// ScheduleOverride is a partial schedule as a section declares it: each field nil when the section says
// nothing of it.
type ScheduleOverride struct {
	Times        []TimeOfDay
	Days         []int
	WeeklyReport *WeeklyMoment
	WeeklyReview *WeeklyMoment
}

// Empty reports whether the override sets nothing.
func (o ScheduleOverride) Empty() bool {
	return o.Times == nil && o.Days == nil && o.WeeklyReport == nil && o.WeeklyReview == nil
}

// AccountSchedule is an account's place in the table: the space it belongs to and its own override.
type AccountSchedule struct {
	Space    string
	Override ScheduleOverride
}

// ScheduleTable is the schedules of a whole configuration (`lire`): the defaults, then the spaces and the
// accounts that override something.
type ScheduleTable struct {
	Default  Schedule
	Spaces   map[string]ScheduleOverride
	Accounts map[string]AccountSchedule
}

// The kinds of a ScheduleScope.
const (
	ScheduleScopeDefault = "default"
	ScheduleScopeSpace   = "space"
	ScheduleScopeAccount = "account"
)

// ScheduleScope is one effective schedule of the table, and whose it is (`portees`).
type ScheduleScope struct {
	Kind     string // ScheduleScopeDefault, ScheduleScopeSpace or ScheduleScopeAccount
	Slug     string // "" for the default
	Schedule Schedule
}

// clockPattern is a checkpoint time as written: `08:00`, `8:00`, `8h`, `12h30` (`_RE_HEURE`).
var clockPattern = regexp.MustCompile(`(?i)^\s*(\d{1,2})\s*(?::|h)\s*(\d{2})?\s*$`)

// ParseCheckpointTime reads one wall time (`heure`): `08:00`, `8h`, `12h30` -> the time of day.
func ParseCheckpointTime(text, key string) (TimeOfDay, error) {
	m := clockPattern.FindStringSubmatch(text)
	if m == nil {
		return TimeOfDay{}, fmt.Errorf("%s: %q is not a time of day (08:00, 8h, 12h30)", key, text)
	}
	h := mustAtoi(m[1])
	mn := 0
	if m[2] != "" {
		mn = mustAtoi(m[2])
	}
	tod, err := NewTimeOfDay(h, mn)
	if err != nil {
		return TimeOfDay{}, fmt.Errorf("%s: %w", key, err)
	}
	return tod, nil
}

// mustAtoi reads a whole number a regex has already shaped.
func mustAtoi(s string) int {
	n, err := parseINIInt(s)
	if err != nil {
		panic(err) // unreachable: the caller's regex matched digits only
	}
	return n
}

// splitTokens splits a schedule value on commas and blanks, dropping empties.
func splitTokens(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
}

// ParseCheckpointTimes reads the times of a schedule (`heures`): sorted, without duplicates.
func ParseCheckpointTimes(text, key string) ([]TimeOfDay, error) {
	tokens := splitTokens(strings.TrimSpace(text))
	if len(tokens) == 0 {
		return nil, fmt.Errorf("%s: %q holds no time", key, text)
	}
	seen := map[int]bool{}
	out := []TimeOfDay{}
	for _, t := range tokens {
		tod, err := ParseCheckpointTime(t, key)
		if err != nil {
			return nil, err
		}
		if !seen[tod.Minutes()] {
			seen[tod.Minutes()] = true
			out = append(out, tod)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Minutes() < out[j].Minutes() })
	return out, nil
}

// parseWeekday reads a three-letter day name (`_jour`): Monday 0.
func parseWeekday(text, key string) (int, error) {
	t := strings.ToLower(strings.TrimSpace(text))
	if len(t) > 3 {
		t = t[:3]
	}
	for i, name := range WeekdayNames {
		if t == name {
			return i, nil
		}
	}
	return 0, fmt.Errorf("%s: %q is not a day (mon-sun)", key, text)
}

// ParseCheckpointDays reads the days of a schedule (`jours`): `mon-fri`, `sat,sun`, `fri-mon` (a range
// wraps the week) -> sorted day numbers.
func ParseCheckpointDays(text, key string) ([]int, error) {
	tokens := splitTokens(strings.TrimSpace(text))
	if len(tokens) == 0 {
		return nil, fmt.Errorf("%s: %q holds no day", key, text)
	}
	set := map[int]bool{}
	for _, t := range tokens {
		if a, b, isRange := strings.Cut(t, "-"); isRange {
			from, err := parseWeekday(a, key)
			if err != nil {
				return nil, err
			}
			to, err := parseWeekday(b, key)
			if err != nil {
				return nil, err
			}
			for i := 0; i <= (to-from+7)%7; i++ {
				set[(from+i)%7] = true
			}
			continue
		}
		d, err := parseWeekday(t, key)
		if err != nil {
			return nil, err
		}
		set[d] = true
	}
	out := make([]int, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Ints(out)
	return out, nil
}

// ParseWeeklyMoment reads a weekly moment (`hebdo`): `fri 17:00` -> the day and the time.
func ParseWeeklyMoment(text, key string) (WeeklyMoment, error) {
	fields := strings.Fields(text)
	if len(fields) != 2 {
		return WeeklyMoment{}, fmt.Errorf("%s: %q is not a weekly moment (fri 17:00)", key, text)
	}
	day, err := parseWeekday(fields[0], key)
	if err != nil {
		return WeeklyMoment{}, err
	}
	tod, err := ParseCheckpointTime(fields[1], key)
	if err != nil {
		return WeeklyMoment{}, err
	}
	return WeeklyMoment{Day: day, Time: tod}, nil
}

// parseOverride reads the keys a section of the configuration declares (`analyser_horaire` on the
// checkpoint keys): each key absent or blank stays unset.
func parseOverride(f *INIFile, section string, keys []string, prefix string) (ScheduleOverride, error) {
	var o ScheduleOverride
	for _, key := range keys {
		v := strings.TrimSpace(f.Opt(section, prefix+key))
		if v == "" {
			continue
		}
		switch key {
		case "times":
			times, err := ParseCheckpointTimes(v, key)
			if err != nil {
				return o, err
			}
			o.Times = times
		case "days":
			days, err := ParseCheckpointDays(v, key)
			if err != nil {
				return o, err
			}
			o.Days = days
		case "weekly_report", "weekly_review":
			w, err := ParseWeeklyMoment(v, key)
			if err != nil {
				return o, err
			}
			moment := w
			if key == "weekly_report" {
				o.WeeklyReport = &moment
			} else {
				o.WeeklyReview = &moment
			}
		}
	}
	return o, nil
}

// DefaultSchedule is the built-in schedule of `points.DEFAUT`, the shape DefaultCheckpointText writes.
func DefaultSchedule() Schedule {
	return Schedule{
		Times:        []TimeOfDay{{Hour: 8}, {Hour: 13}, {Hour: 17}},
		Days:         []int{0, 1, 2, 3, 4},
		WeeklyReport: WeeklyMoment{Day: 4, Time: TimeOfDay{Hour: 17}},
		WeeklyReview: WeeklyMoment{Day: 4, Time: TimeOfDay{Hour: 8}},
	}
}

// ReadScheduleTable reads the schedules of a configuration (`lire`): the `[checkpoints]` section over the
// built-in defaults, then the `checkpoint_*` overrides of every `[espace.*]` and `[compte.*]` section.
func ReadScheduleTable(f *INIFile) (*ScheduleTable, error) {
	base := DefaultSchedule()
	if f.HasSection(CheckpointSection) {
		o, err := parseOverride(f, CheckpointSection, ScheduleKeys, "")
		if err != nil {
			return nil, err
		}
		base = applyOverride(base, o)
	}
	table := &ScheduleTable{Default: base, Spaces: map[string]ScheduleOverride{}, Accounts: map[string]AccountSchedule{}}
	for _, section := range f.Sections() {
		nature, slug, found := strings.Cut(section, ".")
		if !found || (nature != "espace" && nature != "compte") || strings.TrimSpace(slug) == "" {
			continue
		}
		o, err := parseOverride(f, section, ScheduleKeys, CheckpointPrefix)
		if err != nil {
			return nil, err
		}
		if nature == "espace" {
			table.Spaces[strings.TrimSpace(slug)] = o
			continue
		}
		table.Accounts[strings.TrimSpace(slug)] = AccountSchedule{
			Space:    orDefault(strings.TrimSpace(f.Opt(section, "espace")), "defaut"),
			Override: o,
		}
	}
	return table, nil
}

// applyOverride lays an override over a schedule: only what it sets.
func applyOverride(base Schedule, o ScheduleOverride) Schedule {
	out := base
	if o.Times != nil {
		out.Times = o.Times
	}
	if o.Days != nil {
		out.Days = o.Days
	}
	if o.WeeklyReport != nil {
		out.WeeklyReport = *o.WeeklyReport
	}
	if o.WeeklyReview != nil {
		out.WeeklyReview = *o.WeeklyReview
	}
	return out
}

// ResolveSchedule is the effective schedule of an account (slug) or a space (slug): account > space >
// defaults (`resoudre`).
func (t *ScheduleTable) ResolveSchedule(account, space string) Schedule {
	horaire := t.Default
	if account != "" {
		if a, ok := t.Accounts[account]; ok && space == "" {
			space = a.Space
		}
	}
	if space != "" {
		if o, ok := t.Spaces[space]; ok {
			horaire = applyOverride(horaire, o)
		}
	}
	if account != "" {
		if a, ok := t.Accounts[account]; ok {
			horaire = applyOverride(horaire, a.Override)
		}
	}
	return horaire
}
