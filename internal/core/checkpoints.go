// Days are numbered Monday 0 to Sunday 6.

package core

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

var WeekdayNames = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

var DefaultCheckpointText = map[string]string{
	"times":         "08:00, 13:00, 17:00",
	"days":          "mon-fri",
	"weekly_report": "fri 17:00",
	"weekly_review": "fri 08:00",
}

const (
	CheckpointSection = "checkpoints"
	CheckpointPrefix  = "checkpoint_"
)

var ScheduleKeys = []string{"times", "days", "weekly_report", "weekly_review"}

// Day is Monday 0 to Sunday 6.
type WeeklyMoment struct {
	Day  int
	Time TimeOfDay
}

type Schedule struct {
	Times        []TimeOfDay
	Days         []int
	WeeklyReport WeeklyMoment
	WeeklyReview WeeklyMoment
}

// A nil field is one the section does not set.
type ScheduleOverride struct {
	Times        []TimeOfDay
	Days         []int
	WeeklyReport *WeeklyMoment
	WeeklyReview *WeeklyMoment
}

func (o ScheduleOverride) Empty() bool {
	return o.Times == nil && o.Days == nil && o.WeeklyReport == nil && o.WeeklyReview == nil
}

type AccountSchedule struct {
	Space    string
	Override ScheduleOverride
}

type ScheduleTable struct {
	Default  Schedule
	Spaces   map[string]ScheduleOverride
	Accounts map[string]AccountSchedule
}

const (
	ScheduleScopeDefault = "default"
	ScheduleScopeSpace   = "space"
	ScheduleScopeAccount = "account"
)

type ScheduleScope struct {
	Kind     string
	Slug     string // "" for the default
	Schedule Schedule
}

var clockPattern = regexp.MustCompile(`(?i)^\s*(\d{1,2})\s*(?::|h)\s*(\d{2})?\s*$`)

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

func mustAtoi(s string) int {
	n, err := parseINIInt(s)
	if err != nil {
		panic(err) // unreachable: the caller's regex matched digits only
	}
	return n
}

func splitTokens(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
}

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

// Absent or blank keys stay unset (nil).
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

func DefaultSchedule() Schedule {
	return Schedule{
		Times:        []TimeOfDay{{Hour: 8}, {Hour: 13}, {Hour: 17}},
		Days:         []int{0, 1, 2, 3, 4},
		WeeklyReport: WeeklyMoment{Day: 4, Time: TimeOfDay{Hour: 17}},
		WeeklyReview: WeeklyMoment{Day: 4, Time: TimeOfDay{Hour: 8}},
	}
}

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
		if !found || (nature != SectionSpace && nature != SectionAccount) || strings.TrimSpace(slug) == "" {
			continue
		}
		o, err := parseOverride(f, section, ScheduleKeys, CheckpointPrefix)
		if err != nil {
			return nil, err
		}
		if nature == SectionSpace {
			table.Spaces[strings.TrimSpace(slug)] = o
			continue
		}
		table.Accounts[strings.TrimSpace(slug)] = AccountSchedule{
			Space:    orDefault(strings.TrimSpace(f.Opt(section, KeySpace)), "defaut"),
			Override: o,
		}
	}
	return table, nil
}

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

var (
	ErrReadAtInvalid        = errors.New("read-at: not a UTC timestamp")
	ErrReadAtFuture         = errors.New("read-at: later than now")
	ErrReadAtBeforePrevious = errors.New("read-at: earlier than the previous checkpoint cursor")
)

func ParseReadAt(text string, now time.Time, previous *string) (time.Time, error) {
	at, err := ParseUTC(strings.TrimSpace(text))
	if err != nil {
		return time.Time{}, ErrReadAtInvalid
	}
	if at.After(now) {
		return time.Time{}, ErrReadAtFuture
	}
	if previous != nil {
		before, err := ParseUTC(*previous)
		if err != nil {
			return time.Time{}, fmt.Errorf("the previous checkpoint cursor is unreadable: %w", err)
		}
		if at.Before(before) {
			return time.Time{}, ErrReadAtBeforePrevious
		}
	}
	return at, nil
}

func NextNotedReadAt(current, previous *string, nowISO string) string {
	if current == nil {
		return nowISO
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return nowISO
	}
	at, err := ParseReadAt(*current, now, previous)
	if err != nil {
		return nowISO
	}
	return ToUTCISO(at)
}

func ResolveCheckpointCloseRead(explicitReadAt string, notedReadAt *string, now time.Time, previous *string) (time.Time, bool, error) {
	if explicitReadAt != "" {
		at, err := ParseReadAt(explicitReadAt, now, previous)
		if err != nil {
			return time.Time{}, false, err
		}
		return at, false, nil
	}
	if notedReadAt != nil {
		if at, err := ParseReadAt(*notedReadAt, now, previous); err == nil {
			return at, false, nil
		}
	}
	return now, true, nil
}

func ArrivedSince(created, bound time.Time, first bool) bool {
	if first {
		return !created.Before(bound)
	}
	return created.After(bound)
}
