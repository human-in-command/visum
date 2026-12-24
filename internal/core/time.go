// No clock is read here: the current time and the zone are parameters, never a mutable global.
// Zones load from the embedded tzdata, so a machine without a zone database renders like the others.
// A nil location means the system zone.

package core

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	_ "time/tzdata"
)

// Window bounds in local-time hours, used when a caller gives none (08:00-20:00).
const (
	DefaultWindowStartHour = 8
	DefaultWindowEndHour   = 20
)

const DefaultCheckpointToleranceMinutes = 12

// Graph sends seven fractional digits, Python keeps six: the seventh is dropped, never rounded.
var fractionTruncation = regexp.MustCompile(`(\.\d{6})\d+`)

// An empty name is the system zone.
// An unknown name is refused: a binary must not start on a zone it cannot render.
func LoadLocation(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q: %w", name, err)
	}
	return loc, nil
}

func SystemLocation() *time.Location {
	return time.Local
}

func locOrLocal(loc *time.Location) *time.Location {
	if loc == nil {
		return time.Local
	}
	return loc
}

func ParseUTC(s string) (time.Time, error) {
	return parseISO(s, time.UTC)
}

func ParseHuman(s string, loc *time.Location) (time.Time, error) {
	return parseISO(s, locOrLocal(loc))
}

func parseISO(s string, naiveLoc *time.Location) (time.Time, error) {
	original := s
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("unparseable timestamp %q", original)
	}
	s = fractionTruncation.ReplaceAllString(s, "$1")
	if len(s) > 10 && s[10] == 't' {
		s = s[:10] + "T" + s[11:]
	}
	if strings.HasSuffix(s, "Z") || strings.HasSuffix(s, "z") {
		s = s[:len(s)-1] + "+00:00"
	}
	awareLayouts := []string{
		time.RFC3339Nano,
		"2006-01-02T15:04:05.999999999-0700",
		"2006-01-02T15:04-07:00",
		"2006-01-02T15:04:05.999999999-07:00:00",
		"2006-01-02T15:04:05.999999999-07",
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999-0700",
		"2006-01-02 15:04-07:00",
	}
	var firstErr error
	for _, layout := range awareLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		} else if firstErr == nil {
			firstErr = err
		}
	}
	naiveLayouts := []string{
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range naiveLayouts {
		if t, err := time.ParseInLocation(layout, s, naiveLoc); err == nil {
			t = dateFirstOccurrence(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), naiveLoc)
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unparseable timestamp %q: %w", original, firstErr)
}

func ToUTCISO(t time.Time) string {
	u := t.UTC()
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02dZ",
		u.Year(), int(u.Month()), u.Day(), u.Hour(), u.Minute(), u.Second())
}

func HumanToUTCISO(s string, loc *time.Location) (string, error) {
	t, err := ParseHuman(s, loc)
	if err != nil {
		return "", err
	}
	return ToUTCISO(t), nil
}

func GraphToUTCISO(s string) (string, error) {
	t, err := ParseUTC(s)
	if err != nil {
		return "", err
	}
	return ToUTCISO(t), nil
}

func ToLocal(t time.Time, loc *time.Location) time.Time {
	return t.In(locOrLocal(loc))
}

func LocalISO(t time.Time, loc *time.Location) string {
	local := ToLocal(t, loc)
	_, offset := local.Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	base := fmt.Sprintf("%04d-%02d-%02dT%02d:%02d",
		local.Year(), int(local.Month()), local.Day(), local.Hour(), local.Minute())
	if rest := offset % 60; rest != 0 {
		return fmt.Sprintf("%s%s%02d:%02d:%02d", base, sign, offset/3600, (offset%3600)/60, rest)
	}
	return fmt.Sprintf("%s%s%02d:%02d", base, sign, offset/3600, (offset%3600)/60)
}

func ShortLocalTime(t time.Time, loc *time.Location) string {
	local := ToLocal(t, loc)
	return fmt.Sprintf("%02d:%02d", local.Hour(), local.Minute())
}

func LocalDay(t time.Time, loc *time.Location) string {
	local := ToLocal(t, loc)
	return fmt.Sprintf("%04d-%02d-%02d", local.Year(), int(local.Month()), local.Day())
}

func InWindow(t time.Time, loc *time.Location, startHour, endHour int, weekdaysOnly bool) bool {
	local := ToLocal(t, loc)
	if weekdaysOnly && pythonWeekday(local.Weekday()) >= 5 {
		return false
	}
	return startHour <= local.Hour() && local.Hour() < endHour
}

func pythonWeekday(day time.Weekday) int {
	return (int(day) + 6) % 7
}

type TimeOfDay struct {
	Hour   int
	Minute int
}

func NewTimeOfDay(hour, minute int) (TimeOfDay, error) {
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return TimeOfDay{}, fmt.Errorf("time of day %d:%02d is not a wall time (hour 0-23, minute 0-59)", hour, minute)
	}
	return TimeOfDay{Hour: hour, Minute: minute}, nil
}

func (tod TimeOfDay) Minutes() int {
	return tod.Hour*60 + tod.Minute
}

func (tod TimeOfDay) Label() string {
	if tod.Minute == 0 {
		return fmt.Sprintf("%dh", tod.Hour)
	}
	return fmt.Sprintf("%dh%02d", tod.Hour, tod.Minute)
}

type CheckpointSchedule struct {
	Times []TimeOfDay
	Days  []time.Weekday
}

// Every call returns fresh slices, so a caller may change them.
func DefaultCheckpointSchedule() CheckpointSchedule {
	return CheckpointSchedule{
		Times: []TimeOfDay{{Hour: 8, Minute: 0}, {Hour: 13, Minute: 0}, {Hour: 17, Minute: 0}},
		Days:  []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday},
	}
}

func containsWeekday(days []time.Weekday, day time.Weekday) bool {
	for _, d := range days {
		if d == day {
			return true
		}
	}
	return false
}

// "" when no checkpoint has just rung, or today is not a day of the schedule.
// The comparison is on whole seconds.
func CheckpointOfDay(now time.Time, loc *time.Location, schedule CheckpointSchedule, toleranceMinutes int) string {
	local := ToLocal(now, loc)
	if !containsWeekday(schedule.Days, local.Weekday()) {
		return ""
	}
	toleranceSeconds := toleranceMinutes * 60
	for _, tod := range schedule.Times {
		elapsed := ((local.Hour()-tod.Hour)*60+(local.Minute()-tod.Minute))*60 + local.Second()
		if 0 <= elapsed && elapsed < toleranceSeconds {
			return tod.Label()
		}
	}
	return ""
}

// "" when times is empty.
func CurrentCheckpoint(now time.Time, loc *time.Location, times []TimeOfDay) string {
	if len(times) == 0 {
		return ""
	}
	local := ToLocal(now, loc)
	nowMinutes := local.Hour()*60 + local.Minute()
	var due *TimeOfDay
	var first *TimeOfDay
	for i := range times {
		tod := &times[i]
		if first == nil || tod.Minutes() < first.Minutes() {
			first = tod
		}
		if tod.Minutes() <= nowMinutes && (due == nil || tod.Minutes() > due.Minutes()) {
			due = tod
		}
	}
	if due != nil {
		return due.Label()
	}
	return first.Label()
}

// Empty workingDays means Monday to Friday. A weekday outside Sunday-Saturday is refused,
// rather than searched for forever.
func AddWorkingDays(iso string, days int, loc *time.Location, workingDays []time.Weekday) (string, error) {
	start, err := ParseUTC(iso)
	if err != nil {
		return "", err
	}
	if len(workingDays) == 0 {
		workingDays = DefaultCheckpointSchedule().Days
	}
	for _, day := range workingDays {
		if day < time.Sunday || day > time.Saturday {
			return "", fmt.Errorf("working day %d is not a weekday (Sunday-Saturday)", int(day))
		}
	}
	zone := locOrLocal(loc)
	local := start.In(zone)
	// The cursor is a bare calendar date (in UTC only as a vessel): stepping it cannot be bent by a zone.
	cursor := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	for remaining := days; remaining > 0; {
		cursor = cursor.AddDate(0, 0, 1)
		if containsWeekday(workingDays, cursor.Weekday()) {
			remaining--
		}
	}
	wall := dateFirstOccurrence(cursor.Year(), cursor.Month(), cursor.Day(),
		local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), zone)
	return ToUTCISO(wall), nil
}

func BoundSinceCheckpoint(previous string, now time.Time, loc *time.Location, creationBase string) (string, error) {
	if previous != "" {
		p, err := ParseUTC(previous)
		if err != nil {
			return "", err
		}
		return ToUTCISO(p), nil
	}
	zone := locOrLocal(loc)
	local := now.In(zone)
	yesterday := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	midnight := dateFirstOccurrence(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, zone)
	bound := ToUTCISO(midnight)
	if creationBase != "" {
		created, err := ParseUTC(creationBase)
		if err != nil {
			return "", err
		}
		if createdISO := ToUTCISO(created); createdISO > bound {
			bound = createdISO
		}
	}
	return bound, nil
}

func dateFirstOccurrence(y int, m time.Month, d, h, min, sec, nsec int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, h, min, sec, nsec, loc)
	earlier := t.Add(-time.Hour).In(loc)
	if earlier.Year() == y && earlier.Month() == m && earlier.Day() == d &&
		earlier.Hour() == h && earlier.Minute() == min && earlier.Second() == sec {
		return earlier
	}
	return t
}
