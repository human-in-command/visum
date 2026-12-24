// The moments of a checkpoint schedule in time (the other half of `assistant/noyau/points.py`): the
// effective schedules of each scope, the labels and texts shown to the owner, the checkpoint a pass must
// emit (including the catch-up of a missed one, visum#127), the weekly moments, and the next checkpoints
// of a schedule. Pure: the current time is a parameter, the zone is a parameter.

package core

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Scopes lists the effective schedules of the table (`portees`): the default first, then each space and
// account that overrides something, by slug.
func (t *ScheduleTable) Scopes() []ScheduleScope {
	out := []ScheduleScope{{Kind: ScheduleScopeDefault, Schedule: t.ResolveSchedule("", "")}}
	for _, slug := range sortedKeys(t.Spaces) {
		if !t.Spaces[slug].Empty() {
			out = append(out, ScheduleScope{Kind: ScheduleScopeSpace, Slug: slug, Schedule: t.ResolveSchedule("", slug)})
		}
	}
	for _, slug := range sortedKeys(t.Accounts) {
		if !t.Accounts[slug].Override.Empty() {
			out = append(out, ScheduleScope{Kind: ScheduleScopeAccount, Slug: slug, Schedule: t.ResolveSchedule(slug, "")})
		}
	}
	return out
}

// sortedKeys lists the keys of a string-keyed map, sorted.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// DistinctSchedules lists every distinct effective schedule of the table, the default first
// (`horaires`).
func (t *ScheduleTable) DistinctSchedules() []Schedule {
	out := []Schedule{}
	for _, scope := range t.Scopes() {
		if !containsSchedule(out, scope.Schedule) {
			out = append(out, scope.Schedule)
		}
	}
	return out
}

// sameDays and sameTimes compare the schedule parts for DistinctSchedules.
func containsSchedule(list []Schedule, s Schedule) bool {
	for _, other := range list {
		if sameTimes(other.Times, s.Times) && sameInts(other.Days, s.Days) &&
			other.WeeklyReport == s.WeeklyReport && other.WeeklyReview == s.WeeklyReview {
			return true
		}
	}
	return false
}

// sameTimes reports whether two time lists are equal, order included.
func sameTimes(a, b []TimeOfDay) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// sameInts reports whether two int lists are equal, order included.
func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// AllCheckpointTimes is every checkpoint time configured, all scopes (`toutes_heures`).
func (t *ScheduleTable) AllCheckpointTimes() []TimeOfDay {
	seen := map[int]bool{}
	out := []TimeOfDay{}
	for _, s := range t.DistinctSchedules() {
		for _, tod := range s.Times {
			if !seen[tod.Minutes()] {
				seen[tod.Minutes()] = true
				out = append(out, tod)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Minutes() < out[j].Minutes() })
	return out
}

// FormatCheckpointTime renders a time of day as `08:00` (`texte_heure`).
func FormatCheckpointTime(tod TimeOfDay) string {
	return fmt.Sprintf("%02d:%02d", tod.Hour, tod.Minute)
}

// FormatCheckpointDays renders day numbers as `mon-fri` when more than two contiguous days, else a
// comma list (`texte_jours`).
func FormatCheckpointDays(days []int) string {
	sorted := append([]int(nil), days...)
	sort.Ints(sorted)
	if len(sorted) > 2 && sorted[len(sorted)-1]-sorted[0] == len(sorted)-1 {
		return WeekdayNames[sorted[0]] + "-" + WeekdayNames[sorted[len(sorted)-1]]
	}
	names := make([]string, len(sorted))
	for i, d := range sorted {
		names[i] = WeekdayNames[d]
	}
	return strings.Join(names, ",")
}

// FormatWeeklyMoment renders a weekly moment as `fri 17:00` (`texte_hebdo`).
func FormatWeeklyMoment(w WeeklyMoment) string {
	return WeekdayNames[w.Day] + " " + FormatCheckpointTime(w.Time)
}

// ParseCheckpointLabel reads a checkpoint label or clock time, "" when unreadable (`depuis_etiquette`).
func ParseCheckpointLabel(text string) (TimeOfDay, bool) {
	tod, err := ParseCheckpointTime(text, "checkpoint")
	if err != nil {
		return TimeOfDay{}, false
	}
	return tod, true
}

// CurrentCheckpointLabel is the latest checkpoint already rung today of the table's times, else the first
// of the day (`point_courant`, any scope).
func (t *ScheduleTable) CurrentCheckpointLabel(now time.Time, loc *time.Location) string {
	return CurrentCheckpoint(now, loc, t.AllCheckpointTimes())
}

// FirstCheckpoint is the first checkpoint of the default schedule: the morning one, agenda conflicts
// (`premier_point`).
func (t *ScheduleTable) FirstCheckpoint() string {
	return t.Default.Times[0].Label()
}

// WorkingDays is the working days of the default schedule (`jours_ouvres`): deadlines are counted in
// working days.
func (t *ScheduleTable) WorkingDays() []int {
	return t.Default.Days
}

// AcceptCheckpoint validates a `--checkpoint` value (`accepte`): "courant", a configured time, or one of
// the historical 8h|13h|17h; "" when refused.
func (t *ScheduleTable) AcceptCheckpoint(text string) string {
	if text == "" || text == "courant" || text == "current" {
		return "courant"
	}
	tod, ok := ParseCheckpointLabel(text)
	if !ok {
		return ""
	}
	for _, configured := range t.AllCheckpointTimes() {
		if configured == tod {
			return tod.Label()
		}
	}
	for _, historical := range DefaultSchedule().Times {
		if historical == tod {
			return tod.Label()
		}
	}
	return ""
}

// CheckpointKey formats the per-day checkpoint key (`cle_point`): `YYYY-MM-DD 8h` in the caller's
// local date.
func CheckpointKey(point string, at time.Time, loc *time.Location) string {
	return LocalDay(at, loc) + " " + point
}

// ResolveCheckpointArg resolves a `--checkpoint` flag value (`_point_saisi`): `current`/`courant`/""
// maps to CurrentCheckpointLabel, a configured or historical time maps to its canonical label
// (`8h`, `12h30`), and an unknown value returns ok=false.
func ResolveCheckpointArg(table *ScheduleTable, value string, now time.Time, loc *time.Location) (string, bool) {
	if table == nil {
		table = &ScheduleTable{
			Default:  DefaultSchedule(),
			Spaces:   map[string]ScheduleOverride{},
			Accounts: map[string]AccountSchedule{},
		}
	}
	accepted := table.AcceptCheckpoint(value)
	if accepted == "" {
		return "", false
	}
	if accepted == "courant" {
		return table.CurrentCheckpointLabel(now, loc), true
	}
	return accepted, true
}

// NamedCheckpointMoment is the moment a checkpoint named by its hour is closed for: now when that hour has come
// today, else the day before, whose checkpoint is the last to have rung (visum#924): one of 17h closed the next morning
// is the evening's, and today's stays to close.
func NamedCheckpointMoment(point string, now time.Time, loc *time.Location) time.Time {
	tod, ok := ParseCheckpointLabel(point)
	local := ToLocal(now, loc)
	if !ok || tod.Minutes() <= local.Hour()*60+local.Minute() {
		return now
	}
	return local.AddDate(0, 0, -1)
}

// LaterCheckpointKey is the later of two marks `YYYY-MM-DD 8h`: closing an earlier checkpoint never takes the mark
// back. next wins over one that cannot be read.
func LaterCheckpointKey(previous, next string) string {
	moment := func(key string) (string, bool) {
		day, label, _ := strings.Cut(key, " ")
		tod, ok := ParseCheckpointLabel(label)
		return fmt.Sprintf("%s %04d", day, tod.Minutes()), ok
	}
	before, okBefore := moment(previous)
	after, okAfter := moment(next)
	if okBefore && okAfter && before > after {
		return previous
	}
	return next
}

// DueCheckpoint is the latest checkpoint of the schedule already due today, local time, however long ago,
// on a day of the schedule ("" when none) (`point_echu`).
func DueCheckpoint(now time.Time, loc *time.Location, schedule Schedule) string {
	local := ToLocal(now, loc)
	if !containsInt(schedule.Days, pythonWeekday(local.Weekday())) {
		return ""
	}
	nowMinutes := local.Hour()*60 + local.Minute()
	var due *TimeOfDay
	for i := range schedule.Times {
		tod := &schedule.Times[i]
		if tod.Minutes() <= nowMinutes && (due == nil || tod.Minutes() > due.Minutes()) {
			due = tod
		}
	}
	if due == nil {
		return ""
	}
	return due.Label()
}

// containsInt reports whether the list holds the value.
func containsInt(list []int, v int) bool {
	for _, i := range list {
		if i == v {
			return true
		}
	}
	return false
}

// CheckpointToEmit is the checkpoint this pass must consider, "" when none (visum#127): the one that has
// just rung (CheckpointOfDay), else the latest one due today when no pass has considered it yet — a
// machine asleep, an outage or a pause is caught up at the first pass that follows, once. Done holds the
// checkpoints of today already emitted, or already considered with nothing pending; what arrives after
// those waits for the next one. An older missed checkpoint is covered by the latest.
func CheckpointToEmit(now time.Time, loc *time.Location, schedule Schedule, done []string) string {
	if point := CheckpointOfDay(now, loc, scheduleToTimes(schedule), DefaultCheckpointToleranceMinutes); point != "" {
		return point
	}
	point := DueCheckpoint(now, loc, schedule)
	if point == "" || containsString(done, point) {
		return ""
	}
	return point
}

// scheduleToTimes pairs a schedule with a tolerance-aware CheckpointOfDay over its days.
func scheduleToTimes(s Schedule) CheckpointSchedule {
	days := make([]time.Weekday, len(s.Days))
	for i, d := range s.Days {
		days[i] = time.Weekday((d + 1) % 7)
	}
	return CheckpointSchedule{Times: s.Times, Days: days}
}

// IsWeeklyMoment reports whether a checkpoint is the weekly one of a schedule (`est_hebdo`): the label
// matches the moment's time, on the moment's day, local time.
func IsWeeklyMoment(key, point string, now time.Time, loc *time.Location, schedule Schedule) bool {
	var moment WeeklyMoment
	switch key {
	case "weekly_report":
		moment = schedule.WeeklyReport
	case "weekly_review":
		moment = schedule.WeeklyReview
	default:
		return false
	}
	local := ToLocal(now, loc)
	return point == moment.Time.Label() && pythonWeekday(local.Weekday()) == moment.Day
}

// WeeklyOutOfSchedule lists the weekly keys whose moment is not a checkpoint of the schedule: they never
// fire in that scope (`hebdo_hors_horaire`).
func WeeklyOutOfSchedule(schedule Schedule) []string {
	out := []string{}
	for _, key := range []string{"weekly_report", "weekly_review"} {
		var moment WeeklyMoment
		if key == "weekly_report" {
			moment = schedule.WeeklyReport
		} else {
			moment = schedule.WeeklyReview
		}
		if !containsInt(schedule.Days, moment.Day) || !containsTime(schedule.Times, moment.Time) {
			out = append(out, key)
		}
	}
	return out
}

// containsTime reports whether the list holds the time of day.
func containsTime(list []TimeOfDay, tod TimeOfDay) bool {
	for _, t := range list {
		if t == tod {
			return true
		}
	}
	return false
}

// NextWeeklyDate is the local date (YYYY-MM-DD) of the next weekly moment of any scope, today included
// (`prochaine_hebdo`).
func (t *ScheduleTable) NextWeeklyDate(key string, now time.Time, loc *time.Location) string {
	local := ToLocal(now, loc)
	best := ""
	for _, s := range t.DistinctSchedules() {
		var moment WeeklyMoment
		switch key {
		case "weekly_report":
			moment = s.WeeklyReport
		case "weekly_review":
			moment = s.WeeklyReview
		default:
			continue
		}
		offset := (moment.Day - pythonWeekday(local.Weekday()) + 7) % 7
		date := local.AddDate(0, 0, offset)
		iso := fmt.Sprintf("%04d-%02d-%02d", date.Year(), int(date.Month()), date.Day())
		if best == "" || iso < best {
			best = iso
		}
	}
	return best
}

// NextCheckpoints lists the next n checkpoints of a schedule, strictly after now, as local ISO times
// (`prochains`). The search stops after 14 days: a schedule with no day or no time answers nothing.
func NextCheckpoints(now time.Time, loc *time.Location, schedule Schedule, n int) []string {
	zone := locOrLocal(loc)
	local := ToLocal(now, loc)
	// Python truncates to the minute before comparing: a checkpoint at the current minute counts.
	p := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), 0, 0, zone)
	out := []string{}
	// The cursor is a bare calendar date (in UTC only as a vessel): stepping it cannot be bent by a zone.
	cursor := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	limit := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 14)
	for len(out) < n && !cursor.After(limit) {
		if containsInt(schedule.Days, pythonWeekday(cursor.Weekday())) {
			for _, tod := range schedule.Times {
				if len(out) >= n {
					break
				}
				at := dateFirstOccurrence(cursor.Year(), cursor.Month(), cursor.Day(),
					tod.Hour, tod.Minute, 0, 0, zone)
				if at.After(p) {
					out = append(out, LocalISO(at.UTC(), zone))
				}
			}
		}
		cursor = cursor.AddDate(0, 0, 1)
	}
	return out
}
