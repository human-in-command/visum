package core

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	EventRereadsPerPass      = 10 // vanished meetings re-read by id per pass
	EventRereadIntervalHours = 24 // minimum hours between re-reads of the same vanished meeting
	EventWrittenByUsMinutes  = 15 // self-write window during which calendar changes stay silent

	EventChangeCancelled = "cancelled"
	EventChangeMoved     = "moved"

	EventOutcomeRule       = "rule"
	EventOutcomeWake       = "wake"
	EventOutcomeCheckpoint = "checkpoint"

	EventMessageCancelled = "agenda_annule"  //nolint:misspell // stored message type shared with Python
	EventMessageModified  = "agenda_modifie" //nolint:misspell // stored message type shared with Python
	EventMessageNew       = "agenda_nouveau" //nolint:misspell // stored message type shared with Python
)

func IsBlockSubject(subject string) bool {
	return strings.HasPrefix(strings.TrimLeftFunc(subject, searchSpace), assistantBlockMark)
}

func BlockSubject(subject string) string {
	subject = strings.TrimFunc(subject, searchSpace)
	rest := strings.TrimFunc(strings.TrimPrefix(subject, assistantBlockMark), searchSpace)
	return strings.TrimRight(assistantBlockMark+" "+rest, " ")
}

func EventMessageType(cancelled bool, change string) string {
	if cancelled {
		return EventMessageCancelled
	}
	if change == EventModified {
		return EventMessageModified
	}
	return EventMessageNew
}

// "" when nothing meaningful changed, including already-cancelled or owner-declined meetings.
func MeetingChange(before *EventSnapshot, ev SourceEvent) string {
	if before == nil || before.Cancelled || before.OwnerAnswer == "declined" || ev.OwnerAnswer == "declined" {
		return ""
	}
	if ev.Cancelled {
		return EventChangeCancelled
	}
	if before.Start != ev.Start || before.End != ev.End {
		return EventChangeMoved
	}
	return ""
}

// days is the horizon in days from nowISO; a meeting underway counts.
func MeetingChangeSoon(before *EventSnapshot, ev SourceEvent, nowISO string, days int) bool {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return false
	}
	bound := ToUTCISO(now.Add(time.Duration(days) * 24 * time.Hour))
	inHorizon := func(start, end string) bool {
		return start != "" && end != "" && start <= bound && end > nowISO
	}
	if before != nil && inHorizon(before.Start, before.End) {
		return true
	}
	return inHorizon(ev.Start, ev.End)
}

// "" when there is no movement or an explicit non-"follow" rule applies.
func MeetingChangeOutcome(movement string, soon bool, level string, byRule bool) string {
	if byRule && (level == "urgent" || level == "checkpoint") {
		return EventOutcomeRule
	}
	if movement == "" || (byRule && level != "follow") {
		return ""
	}
	if soon {
		return EventOutcomeWake
	}
	return EventOutcomeCheckpoint
}

func FormatClearSpan(startISO, endISO string, loc *time.Location) string {
	start, errS := ParseUTC(startISO)
	end, errE := ParseUTC(endISO)
	if errS != nil || errE != nil {
		return startISO + "-" + endISO
	}
	dl := ToLocal(start, loc)
	fl := ToLocal(end, loc)
	if dl.Year() == fl.Year() && dl.Month() == fl.Month() && dl.Day() == fl.Day() {
		return dl.Format("2006-01-02 15:04") + "-" + fl.Format("15:04")
	}
	return dl.Format("2006-01-02 15:04") + "-" + fl.Format("2006-01-02 15:04")
}

type StoredEventForAbsence struct {
	ID             int64
	Ref            string
	ICalUID        string
	Subject        string
	Start          string
	End            string
	SeenAt         string
	Signature      string
	Cancelled      bool
	OwnerOrganizes bool
	Block          bool
	OwnerAnswer    string
	OrganizerName  string
	AgendaID       string
	AgendaName     string
}

func AbsentEvents(known []StoredEventForAbsence, readRefs map[string]bool,
	window TimeSpan, nowISO string) []StoredEventForAbsence {
	if window.Start == "" || window.End == "" {
		return []StoredEventForAbsence{}
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return []StoredEventForAbsence{}
	}
	start := window.Start
	if nowISO > start {
		start = nowISO
	}
	recent := ToUTCISO(now.Add(-time.Duration(AgendaAbsenceDays) * 24 * time.Hour))
	out := []StoredEventForAbsence{}
	for _, ev := range known {
		if readRefs[ev.Ref] || ev.Start == "" || ev.Start <= start || ev.Start >= window.End {
			continue
		}
		if ev.SeenAt < recent || ev.Cancelled || ev.OwnerOrganizes || ev.Block || ev.OwnerAnswer == "declined" {
			continue
		}
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].ID < out[j].ID
	})
	return out
}

type MovedSeriesMatch struct {
	Missing  StoredEventForAbsence
	NewIndex int
}

func MovedSeries(missing, known []StoredEventForAbsence, events []SourceEvent,
	nowISO string) map[string]MovedSeriesMatch {
	knownRefs := make(map[string]bool, len(known))
	for _, k := range known {
		knownRefs[k.Ref] = true
	}
	out := map[string]MovedSeriesMatch{}
	for _, row := range missing {
		uid := row.ICalUID
		if uid == "" {
			continue
		}
		if _, seen := out[uid]; seen {
			continue
		}
		bestIdx := -1
		allNew := true
		for i, ev := range events {
			if ev.ICalUID != uid || ev.Cancelled || ev.Start <= nowISO {
				continue
			}
			if knownRefs[ev.Ref] {
				allNew = false
				break
			}
			if bestIdx < 0 || ev.Start < events[bestIdx].Start {
				bestIdx = i
			}
		}
		if allNew && bestIdx >= 0 {
			out[uid] = MovedSeriesMatch{Missing: row, NewIndex: bestIdx}
		}
	}
	return out
}

// An empty timestamp is (false, nil); an unparseable one is an error, never taken for someone else's change.
func WrittenRecentlyByUs(writtenAtISO, nowISO string, minutes int) (bool, error) {
	if strings.TrimSpace(writtenAtISO) == "" {
		return false, nil
	}
	if minutes <= 0 {
		minutes = EventWrittenByUsMinutes
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return false, fmt.Errorf("parse current time for self-write check: %w", err)
	}
	written, err := ParseUTC(writtenAtISO)
	if err != nil {
		return false, fmt.Errorf("parse self-write cursor timestamp: %w", err)
	}
	return now.Sub(written) < time.Duration(minutes)*time.Minute, nil
}

// AccountID 0 is the shared (legacy) row.
type CursorRow struct {
	AccountID int64
	Value     string
	UpdatedAt string
}

// Never another account's row. The own row wins even with an empty value; else the legacy row, else nil.
func ChooseCursorRow(rows []CursorRow, accountID int64) *CursorRow {
	var legacy *CursorRow
	for i := range rows {
		if rows[i].AccountID == accountID {
			cp := rows[i]
			return &cp
		}
		if rows[i].AccountID == 0 {
			cp := rows[i]
			legacy = &cp
		}
	}
	return legacy
}

// The returned strings hold no event content, so they are safe in warnings.
func ValidateIngestEvent(ev SourceEvent) string {
	if strings.TrimSpace(ev.Ref) == "" {
		return "missing event reference"
	}
	if strings.TrimSpace(ev.Signature) == "" {
		return "missing event signature"
	}
	return ""
}
