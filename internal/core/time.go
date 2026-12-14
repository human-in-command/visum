// Time handling of the core, ported from `assistant/noyau/temps.py`: storage and exchange in UTC ISO, every
// rendering for the owner in the configured zone, working-day arithmetic across daylight-saving changes, and
// the checkpoint bounds. No clock is ever read here: a current time is a parameter, and the zone is a parameter
// (`*time.Location`), never a mutable global as in the Python module. IANA names load from the embedded tzdata
// (`time/tzdata`, standard library only), so a system without a zone database renders local times like the
// others. A nil location means the system zone.

package core

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	_ "time/tzdata"
)

// DefaultWindowStartHour and DefaultWindowEndHour are the bounds of `temps.en_creneau` when a caller gives
// none: the collection window 08:00-20:00 local time.
const (
	DefaultWindowStartHour = 8
	DefaultWindowEndHour   = 20
)

// DefaultCheckpointToleranceMinutes is the delay after a checkpoint rings during which a pass still emits it
// (`points.TOLERANCE_MIN`): a pass at :05 or :10 still counts.
const DefaultCheckpointToleranceMinutes = 12

// fractionTruncation mirrors the Python `re.sub(r"(\.\d{6})\d+", r"\1", s)`: Microsoft Graph renders seven
// fractional digits, Python keeps six (microseconds), so the seventh is dropped, never rounded.
var fractionTruncation = regexp.MustCompile(`(\.\d{6})\d+`)

// LoadLocation loads an IANA zone by name (for example "Europe/Paris") from the embedded tzdata. An empty name
// is the system zone, as an empty `[general] fuseau` is in Python. An unknown name is refused, with the name in
// the error: a binary must not start on a zone it cannot render.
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

// SystemLocation is the system zone: the zone of the machine the binary runs on.
func SystemLocation() *time.Location {
	return time.Local
}

// locOrLocal is the zone of a rule: the one it was given, or the system zone when it was given none.
func locOrLocal(loc *time.Location) *time.Location {
	if loc == nil {
		return time.Local
	}
	return loc
}

// ParseUTC parses an ISO timestamp to an aware UTC time, as `temps.analyser` does: fractional digits past the
// sixth are truncated (Graph's seventh), a trailing `Z`/`z` means UTC, an offset (`+02:00`, `+0200`) is
// honored, and a naive value is read as UTC. A date alone is midnight UTC.
func ParseUTC(s string) (time.Time, error) {
	return parseISO(s, time.UTC)
}

// ParseHuman parses a timestamp entered by a human or an agent, as `temps.saisie_vers_utc_iso` does: without a
// zone it is wall time in loc, with a zone or `Z` it is taken as written. The result is UTC.
func ParseHuman(s string, loc *time.Location) (time.Time, error) {
	return parseISO(s, locOrLocal(loc))
}

// parseISO is the one parser behind ParseUTC and ParseHuman: the naive zone is the only difference.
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

// ToUTCISO renders a time as UTC ISO without fractional digits (`2026-10-16T09:59:04Z`), the storage shape of
// `temps.vers_utc_iso`.
func ToUTCISO(t time.Time) string {
	u := t.UTC()
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02dZ",
		u.Year(), int(u.Month()), u.Day(), u.Hour(), u.Minute(), u.Second())
}

// HumanToUTCISO is ParseHuman rendered as UTC ISO: an entered time, without a zone read in loc, in the storage
// shape (`temps.saisie_vers_utc_iso`).
func HumanToUTCISO(s string, loc *time.Location) (string, error) {
	t, err := ParseHuman(s, loc)
	if err != nil {
		return "", err
	}
	return ToUTCISO(t), nil
}

// GraphToUTCISO normalizes a provider timestamp to UTC ISO (`temps.depuis_graph`): Graph's seven fractional
// digits are truncated, a naive value is read as UTC.
func GraphToUTCISO(s string) (string, error) {
	t, err := ParseUTC(s)
	if err != nil {
		return "", err
	}
	return ToUTCISO(t), nil
}

// ToLocal is the same instant seen in loc (nil loc is the system zone).
func ToLocal(t time.Time, loc *time.Location) time.Time {
	return t.In(locOrLocal(loc))
}

// LocalISO renders a time in loc as `2026-10-16T11:42+02:00` (`temps.heure_locale`): minutes precision, offset
// with a colon, `+00:00` for UTC. An offset carrying seconds (a historical zone) renders them too.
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

// ShortLocalTime is the local wall time `11:42` (`temps.heure_courte`).
func ShortLocalTime(t time.Time, loc *time.Location) string {
	local := ToLocal(t, loc)
	return fmt.Sprintf("%02d:%02d", local.Hour(), local.Minute())
}

// LocalDay is the local date `2026-10-16` of an instant, for "once a day" rules (`temps.jour_local`).
func LocalDay(t time.Time, loc *time.Location) string {
	local := ToLocal(t, loc)
	return fmt.Sprintf("%04d-%02d-%02d", local.Year(), int(local.Month()), local.Day())
}

// InWindow reports whether a time falls in the local window [startHour, endHour), and on a working day
// (Monday-Friday) when weekdaysOnly is set (`temps.en_creneau`).
func InWindow(t time.Time, loc *time.Location, startHour, endHour int, weekdaysOnly bool) bool {
	local := ToLocal(t, loc)
	if weekdaysOnly && pythonWeekday(local.Weekday()) >= 5 {
		return false
	}
	return startHour <= local.Hour() && local.Hour() < endHour
}

// pythonWeekday numbers a weekday as Python does: Monday 0 to Sunday 6.
func pythonWeekday(day time.Weekday) int {
	return (int(day) + 6) % 7
}

// TimeOfDay is a wall-clock time of day, the shape of a checkpoint time in the configuration.
type TimeOfDay struct {
	Hour   int
	Minute int
}

// NewTimeOfDay builds a validated time of day.
func NewTimeOfDay(hour, minute int) (TimeOfDay, error) {
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return TimeOfDay{}, fmt.Errorf("time of day %d:%02d is not a wall time (hour 0-23, minute 0-59)", hour, minute)
	}
	return TimeOfDay{Hour: hour, Minute: minute}, nil
}

// Minutes is the time of day counted from midnight, for comparisons.
func (tod TimeOfDay) Minutes() int {
	return tod.Hour*60 + tod.Minute
}

// Label names the time of day as checkpoints are named: `8h`, `12h30` (`points.etiquette`).
func (tod TimeOfDay) Label() string {
	if tod.Minute == 0 {
		return fmt.Sprintf("%dh", tod.Hour)
	}
	return fmt.Sprintf("%dh%02d", tod.Hour, tod.Minute)
}

// CheckpointSchedule is when the checkpoints ring: on which weekdays, at which local times. The values come
// from the configuration; the core decides from them and stores none of its own.
type CheckpointSchedule struct {
	Times []TimeOfDay
	Days  []time.Weekday
}

// DefaultCheckpointSchedule is the built-in schedule of `points.DEFAUT`: Monday to Friday at 08:00, 13:00 and
// 17:00. Every call returns fresh slices.
func DefaultCheckpointSchedule() CheckpointSchedule {
	return CheckpointSchedule{
		Times: []TimeOfDay{{Hour: 8, Minute: 0}, {Hour: 13, Minute: 0}, {Hour: 17, Minute: 0}},
		Days:  []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday},
	}
}

// containsWeekday reports whether day is one of days.
func containsWeekday(days []time.Weekday, day time.Weekday) bool {
	for _, d := range days {
		if d == day {
			return true
		}
	}
	return false
}

// CheckpointOfDay is the checkpoint that has just rung (`temps.point_du_jour`; the Python default tolerance
// is DefaultCheckpointToleranceMinutes): a pass at :05 or :10, still inside the tolerance, emits it. It
// returns "" when none has, or when today is not a day of the schedule. The comparison is on whole
// seconds, as in Python.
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

// CurrentCheckpoint is the most recent checkpoint already rung today, local time, among times; before the
// first one today it is the first of the day (`temps.point_courant`). It returns "" when times is empty.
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

// AddWorkingDays adds working days to an instant, in local time and keeping the wall time
// (`temps.ajouter_jours_ouvres`): across a daylight-saving change the wall time stays and the UTC hour moves.
// workingDays empty means Monday to Friday; a weekday outside Sunday-Saturday is refused rather than searched
// for forever. A non-positive count moves nothing, as in Python.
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

// BoundSinceCheckpoint is the lower bound of "arrived since the previous checkpoint"
// (`temps.borne_depuis_point`): the previous checkpoint when there is one; otherwise local midnight yesterday,
// never earlier than the base creation time when that is more recent. Never the beginning of time.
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

// dateFirstOccurrence constructs a wall-clock time in loc, picking the first occurrence (Python fold=0)
// when the wall time is ambiguous during a fall-back DST transition.
func dateFirstOccurrence(y int, m time.Month, d, h, min, sec, nsec int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, h, min, sec, nsec, loc)
	earlier := t.Add(-time.Hour).In(loc)
	if earlier.Year() == y && earlier.Month() == m && earlier.Day() == d &&
		earlier.Hour() == h && earlier.Minute() == min && earlier.Second() == sec {
		return earlier
	}
	return t
}
