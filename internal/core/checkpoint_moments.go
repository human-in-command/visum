package core

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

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

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (t *ScheduleTable) DistinctSchedules() []Schedule {
	out := []Schedule{}
	for _, scope := range t.Scopes() {
		if !containsSchedule(out, scope.Schedule) {
			out = append(out, scope.Schedule)
		}
	}
	return out
}

func containsSchedule(list []Schedule, s Schedule) bool {
	for _, other := range list {
		if sameTimes(other.Times, s.Times) && sameInts(other.Days, s.Days) &&
			other.WeeklyReport == s.WeeklyReport && other.WeeklyReview == s.WeeklyReview {
			return true
		}
	}
	return false
}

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

func FormatCheckpointTime(tod TimeOfDay) string {
	return fmt.Sprintf("%02d:%02d", tod.Hour, tod.Minute)
}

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

func FormatWeeklyMoment(w WeeklyMoment) string {
	return WeekdayNames[w.Day] + " " + FormatCheckpointTime(w.Time)
}

func ParseCheckpointLabel(text string) (TimeOfDay, bool) {
	tod, err := ParseCheckpointTime(text, "checkpoint")
	if err != nil {
		return TimeOfDay{}, false
	}
	return tod, true
}

func (t *ScheduleTable) CurrentCheckpointLabel(now time.Time, loc *time.Location) string {
	return CurrentCheckpoint(now, loc, t.AllCheckpointTimes())
}

func (t *ScheduleTable) FirstCheckpoint() string {
	return t.Default.Times[0].Label()
}

func (t *ScheduleTable) WorkingDays() []int {
	return t.Default.Days
}

// Returns "" when refused.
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

func CheckpointKey(point string, at time.Time, loc *time.Location) string {
	return LocalDay(at, loc) + " " + point
}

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
		return table.LastDueCheckpointLabel(now, loc), true
	}
	return accepted, true
}

// Closed for the day before when its hour is not yet today (visum#924): a 17h checkpoint closed the next
// morning is the evening's, and today's stays to close.
func NamedCheckpointMoment(point string, now time.Time, loc *time.Location) time.Time {
	tod, ok := ParseCheckpointLabel(point)
	local := ToLocal(now, loc)
	if !ok || tod.Minutes() <= local.Hour()*60+local.Minute() {
		return now
	}
	return local.AddDate(0, 0, -1)
}

func (t *ScheduleTable) LastDueCheckpointLabel(now time.Time, loc *time.Location) string {
	local := ToLocal(now, loc)
	label := ""
	for _, tod := range t.AllCheckpointTimes() {
		if tod.Minutes() <= local.Hour()*60+local.Minute() {
			label = tod.Label()
		}
	}
	if times := t.AllCheckpointTimes(); label == "" && len(times) > 0 {
		label = times[len(times)-1].Label()
	}
	return label
}

func checkpointKeyOrder(key string) (string, bool) {
	day, label, found := strings.Cut(key, " ")
	if !found || day == "" {
		return "", false
	}
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return "", false
	}
	tod, ok := ParseCheckpointLabel(label)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("%s %04d", day, tod.Minutes()), true
}

// Closing an earlier checkpoint never takes the mark back; next wins over an unreadable one.
func LaterCheckpointKey(previous, next string) string {
	before, okBefore := checkpointKeyOrder(previous)
	after, okAfter := checkpointKeyOrder(next)
	if okBefore && okAfter && before > after {
		return previous
	}
	return next
}

func CheckpointKeyCovered(closedKey, candidateKey string) bool {
	if closedKey == "" {
		return false
	}
	if closedKey == candidateKey {
		return true
	}
	closedOrder, okClosed := checkpointKeyOrder(closedKey)
	candidateOrder, okCandidate := checkpointKeyOrder(candidateKey)
	return okClosed && okCandidate && closedOrder >= candidateOrder
}

// The latest due today, however long ago; "" when none.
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

func containsInt(list []int, v int) bool {
	for _, i := range list {
		if i == v {
			return true
		}
	}
	return false
}

// A checkpoint missed while the machine slept, failed or paused is caught up once, at the next pass
// (visum#127); "" when none.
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

func scheduleToTimes(s Schedule) CheckpointSchedule {
	days := make([]time.Weekday, len(s.Days))
	for i, d := range s.Days {
		days[i] = time.Weekday((d + 1) % 7)
	}
	return CheckpointSchedule{Times: s.Times, Days: days}
}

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

func containsTime(list []TimeOfDay, tod TimeOfDay) bool {
	for _, t := range list {
		if t == tod {
			return true
		}
	}
	return false
}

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

// Searches at most 14 days ahead; a schedule with no day or no time answers nothing.
func NextCheckpoints(now time.Time, loc *time.Location, schedule Schedule, n int) []string {
	zone := locOrLocal(loc)
	local := ToLocal(now, loc)
	// Truncated to the minute, as the Python version does: a checkpoint at the current minute counts.
	p := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), 0, 0, zone)
	out := []string{}
	// The cursor is a bare calendar date, in UTC only as a vessel: a zone cannot bend its steps.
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
