// Pure calendar-event collection rules (ported from `assistant/noyau/agenda.py`,
// `assistant/noyau/texte.py` and `assistant/collecte.py`): block-subject detection, meeting change
// classification and proximity, wake/checkpoint outcomes, absent-event detection, moved-series
// matching, recent self-write suppression and clear local time spans. No database, no clock, no I/O.

package core

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Calendar collection constants shared with Python (`assistant/noyau/agenda.py`, `collecte.py`).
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

// IsBlockSubject reports whether a calendar event subject carries the assistant block prefix
// (`texte.est_bloc`), ignoring any leading Unicode whitespace.
func IsBlockSubject(subject string) bool {
	return strings.HasPrefix(strings.TrimLeftFunc(subject, searchSpace), assistantBlockMark)
}

// BlockSubject is the subject of a block of the assistant: its mark, once, then the text (`texte.sujet_de_bloc`).
func BlockSubject(subject string) string {
	subject = strings.TrimFunc(subject, searchSpace)
	rest := strings.TrimFunc(strings.TrimPrefix(subject, assistantBlockMark), searchSpace)
	return strings.TrimRight(assistantBlockMark+" "+rest, " ")
}

// EventMessageType maps an event's cancellation flag and change kind to its stored calendar message
// type (`agenda_annule`, `agenda_modifie`, or `agenda_nouveau`).
func EventMessageType(cancelled bool, change string) string {
	if cancelled {
		return EventMessageCancelled
	}
	if change == EventModified {
		return EventMessageModified
	}
	return EventMessageNew
}

// MeetingChange classifies what a fresh event reading changes on a known meeting
// (`agenda.changement_reunion`, visum#167): "cancelled", "moved", or "" when nothing meaningful
// changed (including already-cancelled or owner-declined meetings).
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

// MeetingChangeSoon reports whether the old or new span of a changed meeting falls within the next
// days from nowISO, including a meeting currently underway (`agenda.changement_proche`).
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

// MeetingChangeOutcome decides what a calendar change produces (`agenda.suite_changement`):
//   - "rule" when an explicit follow rule sets level to "urgent" or "checkpoint";
//   - "" when there is no movement or an explicit non-"follow" rule (e.g. "watch"/"mute") applies;
//   - "wake" when the movement is soon, else "checkpoint".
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

// FormatClearSpan renders a local time span as `2026-12-11 14:00-15:00` (same local day) or
// `2026-12-11 23:00-2026-12-12 01:00` (`agenda.plage_claire`).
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

// StoredEventForAbsence is the subset of a stored `evenement` row needed to detect vanished meetings
// and moved recurring series (`agenda.absents`, `agenda.series_deplacees`, `relire_absents`).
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

// AbsentEvents returns the known upcoming meetings that a complete reading of window should have
// shown and did not (`agenda.absents`, visum#167), sorted by (Start, ID). Meetings outside the
// window, unseen for longer than AgendaAbsenceDays, already cancelled, organized by the owner,
// assistant blocks, or declined by the owner are never returned.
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

// MovedSeriesMatch pairs one missing stored occurrence with the earliest new occurrence index in
// the fresh reading that shares its iCal UID.
type MovedSeriesMatch struct {
	Missing  StoredEventForAbsence
	NewIndex int
}

// MovedSeries detects whole recurring series that received new event references when moved
// (`agenda.series_deplacees`, visum#167): every upcoming non-cancelled occurrence read for the
// series iCal UID is absent from known refs.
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

// WrittenRecentlyByUs reports whether a cursor timestamp of our own calendar write on an event is
// strictly less than minutes old at nowISO (`_ecrit_par_nous`). An empty cursor timestamp returns
// (false, nil); an unparseable timestamp returns an error so the caller never mistakes an unreadable
// self-write for someone else's change.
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

// CursorRow is one stored `curseur` row for a system (AccountID 0 is the shared/legacy row).
type CursorRow struct {
	AccountID int64
	Value     string
	UpdatedAt string
}

// ChooseCursorRow selects the `etat` cursor row for accountID (`choisir_ligne_curseurs`, visum#1):
// the account's own row whenever present (even with an empty value), else the legacy row
// (AccountID == 0), else nil. Never returns another account's row.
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

// ValidateIngestEvent checks that a collected calendar event carries the required structural fields.
// Returned strings are content-free and safe to include in warnings.
func ValidateIngestEvent(ev SourceEvent) string {
	if strings.TrimSpace(ev.Ref) == "" {
		return "missing event reference"
	}
	if strings.TrimSpace(ev.Signature) == "" {
		return "missing event signature"
	}
	return ""
}
