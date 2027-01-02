package caldav

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxRecurrenceCount      = 500
	maxRecurrenceCandidates = 4 * maxRecurrenceCount
	maxRecurrenceSteps      = 5000
)

type parsedRRule struct {
	freq       string
	interval   int
	count      int
	untilRaw   string
	byDay      []byDayRule
	byMonthDay []int
	byMonth    []int
	bySetPos   []int
	weekStart  time.Weekday
	supported  bool
}

type byDayRule struct {
	ord     int
	weekday time.Weekday
}

var icalWeekdayMap = map[string]time.Weekday{
	"SU": time.Sunday,
	"MO": time.Monday,
	"TU": time.Tuesday,
	"WE": time.Wednesday,
	"TH": time.Thursday,
	"FR": time.Friday,
	"SA": time.Saturday,
}

func parseRRule(raw string) parsedRRule {
	rule := parsedRRule{interval: 1, weekStart: time.Monday}
	seen := make(map[string]bool)
	for _, part := range strings.Split(strings.TrimSpace(raw), ";") {
		k, v, ok := strings.Cut(part, "=")
		key := strings.ToUpper(strings.TrimSpace(k))
		if !ok || seen[key] {
			return rule
		}
		seen[key] = true
		val := strings.ToUpper(strings.TrimSpace(v))
		switch key {
		case "FREQ":
			rule.freq = val
		case "INTERVAL":
			rule.interval, ok = positiveRRuleInt(val)
		case "COUNT":
			rule.count, ok = positiveRRuleInt(val)
		case "UNTIL":
			_, _, err := parseICalTime(val, nil, time.UTC)
			ok = err == nil && !strings.ContainsAny(val, ".,")
			rule.untilRaw = val
		case "BYDAY":
			rule.byDay = parseByDayList(val)
			ok = len(rule.byDay) > 0
		case "BYMONTHDAY":
			rule.byMonthDay = parseRRuleIntList(val, -31, 31)
			ok = len(rule.byMonthDay) > 0
		case "BYMONTH":
			rule.byMonth = parseRRuleIntList(val, 1, 12)
			ok = len(rule.byMonth) > 0
		case "BYSETPOS":
			rule.bySetPos = parseRRuleIntList(val, -366, 366)
			ok = len(rule.bySetPos) > 0
		case "WKST":
			rule.weekStart, ok = icalWeekdayMap[val]
		default:
			return rule
		}
		if !ok {
			return rule
		}
	}
	rule.supported = (rule.count == 0 || rule.untilRaw == "") &&
		slices.Contains([]string{"DAILY", "WEEKLY", "MONTHLY", "YEARLY"}, rule.freq)
	return rule
}

func positiveRRuleInt(val string) (int, bool) {
	n, err := strconv.ParseUint(val, 10, strconv.IntSize-1)
	return int(n), err == nil && n > 0
}

func parseByDayList(val string) []byDayRule {
	var out []byDayRule
	for _, item := range strings.Split(val, ",") {
		item = strings.TrimSpace(item)
		if len(item) < 2 {
			return nil
		}
		wd, ok := icalWeekdayMap[item[len(item)-2:]]
		if !ok {
			return nil
		}
		ord := 0
		if len(item) > 2 {
			ord, ok = parseRRuleNumber(item[:len(item)-2], -53, 53)
			if !ok {
				return nil
			}
		}
		out = append(out, byDayRule{ord: ord, weekday: wd})
	}
	return out
}

func parseRRuleNumber(item string, low, high int) (int, bool) {
	n, err := strconv.Atoi(item)
	if err != nil || n == 0 || n < low || n > high {
		return 0, false
	}
	if item[0] == '+' || item[0] == '-' {
		if low > 0 {
			return 0, false
		}
		item = item[1:]
	}
	return n, len(item) <= len(strconv.Itoa(high))
}

func parseRRuleIntList(val string, low, high int) []int {
	var out []int
	for _, item := range strings.Split(val, ",") {
		n, ok := parseRRuleNumber(strings.TrimSpace(item), low, high)
		if !ok {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func (rule parsedRRule) until(loc *time.Location) time.Time {
	limit, dateOnly, err := parseICalTime(rule.untilRaw, nil, loc)
	if err != nil {
		return time.Time{}
	}
	if dateOnly {
		return time.Date(limit.Year(), limit.Month(), limit.Day(), 23, 59, 59, 0, loc)
	}
	return limit
}

type occurrenceRun struct {
	start       time.Time
	last        time.Time
	windowStart time.Time
	dur         time.Duration
	count       int
	generated   int
	occurrences []time.Time
	truncated   bool
}

func generateOccurrences(
	start time.Time,
	rule parsedRRule,
	dur time.Duration,
	windowStart, windowEnd time.Time,
) (occurrences []time.Time, truncated bool) {
	last := rule.until(start.Location())
	if last.IsZero() || (!windowEnd.IsZero() && windowEnd.Before(last)) {
		last = windowEnd
	}
	run := occurrenceRun{start: start, last: last, windowStart: windowStart, dur: dur, count: rule.count}
	first := firstStep(start, rule, dur, windowStart)
	for step := first; step < first+maxRecurrenceSteps; step++ {
		if run.pastEnd(stepPeriodStart(start, rule, step).AddDate(0, 0, -1)) {
			return run.occurrences, false
		}
		if slices.ContainsFunc(stepCandidates(start, rule, step), run.endsWith) {
			return run.occurrences, run.truncated
		}
	}
	return run.occurrences, true
}

func (run *occurrenceRun) pastEnd(t time.Time) bool {
	return !run.last.IsZero() && t.After(run.last)
}

func (run *occurrenceRun) endsWith(cand time.Time) bool {
	if cand.Before(run.start) {
		return false
	}
	if run.pastEnd(cand) {
		return true
	}
	run.generated++
	if !cand.Add(run.dur).Before(run.windowStart) {
		if len(run.occurrences) >= maxRecurrenceCandidates {
			run.truncated = true
			return true
		}
		run.occurrences = append(run.occurrences, cand.UTC())
	}
	return run.count > 0 && run.generated >= run.count
}

func firstStep(start time.Time, rule parsedRRule, dur time.Duration, windowStart time.Time) int {
	if rule.count > 0 || windowStart.IsZero() {
		return 0
	}
	target := windowStart.Add(-dur).In(start.Location())
	days := int(target.Sub(start) / (24 * time.Hour))
	years := target.Year() - start.Year()
	elapsed := days
	switch rule.freq {
	case "WEEKLY":
		elapsed = days / 7
	case "MONTHLY":
		elapsed = years*12 + int(target.Month()) - int(start.Month())
	case "YEARLY":
		elapsed = years
	}
	return max(0, elapsed/rule.interval-1)
}

func stepPeriodStart(start time.Time, rule parsedRRule, step int) time.Time {
	offset := step * rule.interval
	year, month, day := start.Date()
	switch rule.freq {
	case "DAILY":
		day += offset
	case "WEEKLY":
		day += offset*7 - (int(start.Weekday())-int(rule.weekStart)+7)%7
	case "MONTHLY":
		month, day = month+time.Month(offset), 1
	case "YEARLY":
		year, month, day = year+offset, time.January, 1
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func stepCandidates(start time.Time, rule parsedRRule, step int) []time.Time {
	period := stepPeriodStart(start, rule, step)
	var out []time.Time
	switch rule.freq {
	case "DAILY":
		out = daysOf(period, 1, start)
		if len(rule.byDay) > 0 {
			out = keepWeekdays(out, rule.byDay)
		}
		if len(rule.byMonthDay) > 0 {
			out = slices.DeleteFunc(out, func(t time.Time) bool { return !onMonthDay(t, rule.byMonthDay) })
		}
	case "WEEKLY":
		byDay := rule.byDay
		if len(byDay) == 0 {
			byDay = []byDayRule{{weekday: start.Weekday()}}
		}
		out = keepWeekdays(daysOf(period, 7, start), byDay)
	case "MONTHLY":
		out = monthCandidates(period, start, rule)
	case "YEARLY":
		out = yearCandidates(period, start, rule)
	}
	if len(rule.byMonth) > 0 {
		out = slices.DeleteFunc(out, func(t time.Time) bool { return !slices.Contains(rule.byMonth, int(t.Month())) })
	}
	slices.SortFunc(out, time.Time.Compare)
	return pickSetPositions(slices.CompactFunc(out, time.Time.Equal), rule.bySetPos)
}

func yearCandidates(period, start time.Time, rule parsedRRule) []time.Time {
	months := rule.byMonth
	switch {
	case len(months) > 0:
	case len(rule.byMonthDay) > 0:
		months = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	case len(rule.byDay) > 0:
		return matchWeekdays(daysOf(period, period.AddDate(1, 0, -1).YearDay(), start), rule.byDay)
	default:
		months = []int{int(start.Month())}
	}
	var out []time.Time
	for _, month := range months {
		first := time.Date(period.Year(), time.Month(month), 1, 0, 0, 0, 0, time.UTC)
		out = append(out, monthCandidates(first, start, rule)...)
	}
	return out
}

func monthCandidates(first, start time.Time, rule parsedRRule) []time.Time {
	days := daysOf(first, first.AddDate(0, 1, -1).Day(), start)
	if len(rule.byDay) == 0 && len(rule.byMonthDay) == 0 {
		return slices.DeleteFunc(days, func(t time.Time) bool { return t.Day() != start.Day() })
	}
	if len(rule.byDay) > 0 {
		days = matchWeekdays(days, rule.byDay)
	}
	if len(rule.byMonthDay) > 0 {
		days = slices.DeleteFunc(days, func(t time.Time) bool { return !onMonthDay(t, rule.byMonthDay) })
	}
	return days
}

func daysOf(first time.Time, count int, clock time.Time) []time.Time {
	out := make([]time.Time, count)
	for i := range out {
		out[i] = time.Date(first.Year(), first.Month(), first.Day()+i,
			clock.Hour(), clock.Minute(), clock.Second(), 0, clock.Location())
	}
	return out
}

func onMonthDay(t time.Time, monthDays []int) bool {
	daysInMonth := time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	return slices.Contains(monthDays, t.Day()) || slices.Contains(monthDays, t.Day()-daysInMonth-1)
}

func keepWeekdays(days []time.Time, byDay []byDayRule) []time.Time {
	return slices.DeleteFunc(days, func(t time.Time) bool {
		return !slices.ContainsFunc(byDay, func(rule byDayRule) bool { return rule.weekday == t.Weekday() })
	})
}

func matchWeekdays(days []time.Time, byDay []byDayRule) []time.Time {
	var out []time.Time
	for _, rule := range byDay {
		matches := keepWeekdays(slices.Clone(days), []byDayRule{rule})
		if rule.ord != 0 {
			matches = pickSetPositions(matches, []int{rule.ord})
		}
		out = append(out, matches...)
	}
	return out
}

func pickSetPositions(candidates []time.Time, positions []int) []time.Time {
	if len(positions) == 0 {
		return candidates
	}
	var out []time.Time
	for i, cand := range candidates {
		if slices.Contains(positions, i+1) || slices.Contains(positions, i-len(candidates)) {
			out = append(out, cand)
		}
	}
	return out
}
