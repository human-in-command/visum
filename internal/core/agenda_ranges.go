// Local agenda windows and event bounds (read-only half of `assistant/noyau/agenda.py`): day ranges in
// local time, window boundaries across daylight-saving changes, the bounds of one event (an all-day
// event read at local midnight whatever shape the provider gave), and which stored events are still
// alive. Pure: timestamps and a zone in, timestamps out. No write or pre-flight composition lives here.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// AgendaCollectionDays is the window the collection reads.
const AgendaCollectionDays = 14

// AgendaReadValidityMinutes is how long an event read on demand stays fresh (`VALIDITE_LECTURE_MIN`).
const AgendaReadValidityMinutes = 5

// AgendaAbsenceDays bounds "recently seen" for a vanished meeting (`ABSENCE_JOURS`).
const AgendaAbsenceDays = 7

// AgendaEvent is one stored calendar event as the reads see it (the `evenement` row). Nullable columns
// are pointers; the times are stored UTC ISO strings.
type AgendaEvent struct {
	ID            int64
	Ref           string
	ICalUID       *string
	Subject       *string
	StartISO      string
	EndISO        string
	OrganizerID   *int64
	OrganizerName *string
	Cancelled     bool
	OwnerAnswer   *string
	IsOrganizer   bool
	ShownAs       *string
	AllDay        bool
	EventType     *string
	SeenAt        *string
	Block         bool
	AgendaID      *string
	AgendaName    *string
	ChannelID     *int64
	AccountID     *int64
	SpaceID       *int64
	Closed        bool // closed by the sealed persons (sealed_events.go): its title and organizer are gone
}

// agendaTimePattern is the shape of a time a human typed (`parse_heure`).
var agendaTimePattern = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d(:\d\d)?(Z|[+-]\d\d:\d\d)?$`)

// agendaDatePattern is the shape of a day or day range (`plage_journee`).
var agendaDatePattern = regexp.MustCompile(`^(\d{4}-\d\d-\d\d)(?:\.\.(\d{4}-\d\d-\d\d))?$`)

// ParseAgendaTime parses a time given by hand to UTC ISO (`parse_heure`): `YYYY-MM-DDTHH:MM` in loc, or
// with `Z` / an offset as written. A space may stand in for the `T`.
func ParseAgendaTime(text string, loc *time.Location) (string, error) {
	t := strings.TrimSpace(text)
	if i := strings.IndexByte(t, ' '); i >= 0 {
		t = t[:i] + "T" + t[i+1:]
	}
	if !agendaTimePattern.MatchString(t) {
		return "", fmt.Errorf("unreadable time %q (YYYY-MM-DDTHH:MM, local time, or with Z / +02:00)", text)
	}
	if strings.HasSuffix(t, "Z") {
		parsed, err := ParseUTC(t)
		if err != nil {
			return "", fmt.Errorf("unreadable time %q: %w", text, err)
		}
		return ToUTCISO(parsed), nil
	}
	if n := len(t); n >= 6 && (t[n-6] == '+' || t[n-6] == '-') {
		parsed, err := ParseUTC(t)
		if err != nil {
			return "", fmt.Errorf("unreadable time %q: %w", text, err)
		}
		return ToUTCISO(parsed), nil
	}
	parsed, err := ParseHuman(t, loc)
	if err != nil {
		return "", fmt.Errorf("unreadable time %q: %w", text, err)
	}
	return ToUTCISO(parsed), nil
}

// LocalMidnightISO is local midnight of a calendar day as UTC ISO (`minuit_local`).
func LocalMidnightISO(year int, month time.Month, day int, loc *time.Location) string {
	return ToUTCISO(dateFirstOccurrence(year, month, day, 0, 0, 0, 0, locOrLocal(loc)))
}

func agendaDayMidnight(day time.Time, loc *time.Location) string {
	return LocalMidnightISO(day.Year(), day.Month(), day.Day(), loc)
}

// DayWindow is `YYYY-MM-DD` or `YYYY-MM-DD..YYYY-MM-DD` (last day included, local) to a UTC ISO window:
// local midnight of the first day to local midnight after the last day, end exclusive (`plage_journee`).
// A non-positive maxDays means the reference default, 366 days.
func DayWindow(text string, loc *time.Location, maxDays int) (string, string, error) {
	if maxDays <= 0 {
		maxDays = 366
	}
	t := strings.TrimSpace(text)
	match := agendaDatePattern.FindStringSubmatch(t)
	if match == nil {
		return "", "", fmt.Errorf("unreadable day %q (YYYY-MM-DD or YYYY-MM-DD..YYYY-MM-DD)", text)
	}
	first, err := time.Parse("2006-01-02", match[1])
	if err != nil {
		return "", "", fmt.Errorf("unreadable day %q: date does not exist", text)
	}
	lastText := match[2]
	if lastText == "" {
		lastText = match[1]
	}
	last, err := time.Parse("2006-01-02", lastText)
	if err != nil {
		return "", "", fmt.Errorf("unreadable day %q: date does not exist", text)
	}
	if last.Before(first) {
		return "", "", fmt.Errorf("day: the last day (%s) precedes the first (%s)", lastText, match[1])
	}
	if int(last.Sub(first).Hours()/24)+1 > maxDays {
		return "", "", fmt.Errorf("day: %d days at most", maxDays)
	}
	return agendaDayMidnight(first, loc), agendaDayMidnight(last.AddDate(0, 0, 1), loc), nil
}

// DatesWindow is two local dates `from`..`to` (to included) to a UTC ISO window (`fenetre_dates`).
func DatesWindow(from, to string, loc *time.Location) (string, string, error) {
	first, err := time.Parse("2006-01-02", strings.TrimSpace(from))
	if err != nil {
		return "", "", fmt.Errorf("dates expected as YYYY-MM-DD (local time)")
	}
	last, err := time.Parse("2006-01-02", strings.TrimSpace(to))
	if err != nil {
		return "", "", fmt.Errorf("dates expected as YYYY-MM-DD (local time)")
	}
	if last.Before(first) {
		return "", "", fmt.Errorf("--to precedes --from")
	}
	return agendaDayMidnight(first, loc), agendaDayMidnight(last.AddDate(0, 0, 1), loc), nil
}

// DaysWindow is the window of `days` days from local midnight of now's local day (plus offset days) to
// local midnight `days` days later (`fenetre_jours`): calendar arithmetic, so a daylight-saving day
// lasts 23 or 25 hours.
func DaysWindow(nowISO string, days, offset int, loc *time.Location) (string, string, error) {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return "", "", err
	}
	local := ToLocal(now, loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, offset)
	return agendaDayMidnight(day, loc), agendaDayMidnight(day.AddDate(0, 0, days), loc), nil
}

// DayWindowOf is the local day window of one instant (`jour_de`).
func DayWindowOf(iso string, loc *time.Location) (string, string, error) {
	parsed, err := ParseUTC(iso)
	if err != nil {
		return "", "", err
	}
	day := LocalDay(parsed, loc)
	return DatesWindow(day, day, loc)
}

// OutsideCollectionWindow reports whether an event starts at or beyond the collection window:
// the collection does not re-read it, its stored row may be stale or absent.
func OutsideCollectionWindow(startISO, nowISO string, days int, loc *time.Location) bool {
	if strings.TrimSpace(startISO) == "" {
		return false
	}
	if days <= 0 {
		days = AgendaCollectionDays
	}
	_, end, err := DaysWindow(nowISO, days, 0, loc)
	if err != nil {
		return false
	}
	return startISO >= end
}

// NeedsAgendaReread reports whether an event must be read at the source on demand (`a_relire`): absent,
// or outside the collection window and not read within the validity minutes.
func NeedsAgendaReread(row *AgendaEvent, nowISO string, days, validityMinutes int, loc *time.Location) bool {
	if row == nil {
		return true
	}
	if !OutsideCollectionWindow(row.StartISO, nowISO, days, loc) {
		return false
	}
	if validityMinutes <= 0 {
		validityMinutes = AgendaReadValidityMinutes
	}
	if row.SeenAt == nil || strings.TrimSpace(*row.SeenAt) == "" {
		return true
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return true
	}
	seen, err := ParseUTC(*row.SeenAt)
	if err != nil {
		return true
	}
	return now.Sub(seen) > time.Duration(validityMinutes)*time.Minute
}

// boundDay is the calendar day of one bound of an all-day event (`_jour_de_borne`): midnight UTC makes
// the UTC date authoritative, anything else the local date.
func boundDay(instant time.Time, loc *time.Location) time.Time {
	if instant.Hour() == 0 && instant.Minute() == 0 && instant.Second() == 0 {
		u := instant.UTC()
		return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	}
	local := ToLocal(instant, loc)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
}

// EventBounds is the (start, end) of an event (`bornes`): an all-day event is read at local midnight to
// local midnight from the day of each bound, whatever shape the provider gave.
func EventBounds(ev AgendaEvent, loc *time.Location) (time.Time, time.Time, error) {
	start, err := ParseUTC(ev.StartISO)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	end, err := ParseUTC(ev.EndISO)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !ev.AllDay {
		return start, end, nil
	}
	first := boundDay(start, loc)
	last := boundDay(end, loc)
	if !last.After(first) {
		last = first.AddDate(0, 0, 1)
	}
	l := locOrLocal(loc)
	return dateFirstOccurrence(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, l),
		dateFirstOccurrence(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, l), nil
}

// LivingEvents drops the events that vanished from the calendar (`evenements_vivants`): the anchor is
// the last full reading (max seen-at); an event of the anchor day or later that the reading did not see
// again has vanished, an event beyond the collection window is kept (its vanishing cannot be seen),
// and with no anchor everything is kept.
func LivingEvents(events []AgendaEvent, anchorISO, windowEndISO string, loc *time.Location) ([]AgendaEvent, error) {
	if strings.TrimSpace(anchorISO) == "" {
		return append([]AgendaEvent{}, events...), nil
	}
	anchor, err := ParseUTC(anchorISO)
	if err != nil {
		return nil, err
	}
	day := LocalDay(anchor, loc)
	anchorDay, err := time.Parse("2006-01-02", day)
	if err != nil {
		return nil, err
	}
	dayStart := agendaDayMidnight(anchorDay, loc)
	margin := ToUTCISO(anchor.Add(-10 * time.Minute))
	out := []AgendaEvent{}
	for _, ev := range events {
		switch {
		case windowEndISO != "" && ev.StartISO >= windowEndISO:
			out = append(out, ev)
		case ev.StartISO < dayStart:
			out = append(out, ev)
		case ev.SeenAt != nil && *ev.SeenAt >= margin:
			out = append(out, ev)
		}
	}
	return out, nil
}

// AbsentKnownEvents is the known upcoming meetings a complete reading of the window should have shown
// and did not (`absents`), earliest first. `readRefs` holds the event refs the reading returned.
func AbsentKnownEvents(known []AgendaEvent, readRefs map[string]bool, windowStart, windowEnd, nowISO string) ([]AgendaEvent, error) {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return nil, err
	}
	recent := ToUTCISO(now.AddDate(0, 0, -AgendaAbsenceDays))
	debut := windowStart
	if debut < nowISO {
		debut = nowISO
	}
	out := []AgendaEvent{}
	for _, ev := range known {
		if readRefs[ev.Ref] || ev.StartISO == "" {
			continue
		}
		seen := ""
		if ev.SeenAt != nil {
			seen = *ev.SeenAt
		}
		if debut >= ev.StartISO || ev.StartISO >= windowEnd {
			continue
		}
		if seen < recent || ev.Cancelled || ev.IsOrganizer || ev.Block {
			continue
		}
		if ev.OwnerAnswer != nil && *ev.OwnerAnswer == "declined" {
			continue
		}
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartISO != out[j].StartISO {
			return out[i].StartISO < out[j].StartISO
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// ClearRange renders a slot in local time (`plage_claire`): `2026-12-11 14:00-15:00`.
func ClearRange(startISO, endISO string, loc *time.Location) string {
	start, serr := ParseUTC(startISO)
	end, eerr := ParseUTC(endISO)
	if serr != nil || eerr != nil {
		return startISO + "-" + endISO
	}
	s := ToLocal(start, loc)
	e := ToLocal(end, loc)
	left := fmt.Sprintf("%04d-%02d-%02d %02d:%02d", s.Year(), int(s.Month()), s.Day(), s.Hour(), s.Minute())
	if s.Year() == e.Year() && s.Month() == e.Month() && s.Day() == e.Day() {
		return fmt.Sprintf("%s-%02d:%02d", left, e.Hour(), e.Minute())
	}
	return fmt.Sprintf("%s-%04d-%02d-%02d %02d:%02d", left, e.Year(), int(e.Month()), e.Day(), e.Hour(), e.Minute())
}

// CalendarDaysBetween is the whole days between two UTC instants (`(fin - debut).days`): the
// on-demand source read of `agenda list` refuses a window that long.
func CalendarDaysBetween(startISO, endISO string) (int, error) {
	start, err := ParseUTC(startISO)
	if err != nil {
		return 0, err
	}
	end, err := ParseUTC(endISO)
	if err != nil {
		return 0, err
	}
	return int(end.Sub(start).Hours() / 24), nil
}
