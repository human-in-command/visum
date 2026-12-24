// Pure: rows in, ids and sections out; deadlines come from an injected instant, not the clock.
// Stored states keep their meaning, shared with Python.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	CaseStateOpen              = "ouvert"
	CaseStateWaitingOwner      = "attente_titulaire"
	CaseStateWaitingThirdParty = "attente_tiers"
	CaseStateClosed            = "clos"
	CaseStateAbandoned         = "abandonne" //nolint:misspell // SQLite state value shared with Python
)

var ActiveCaseStates = []string{CaseStateOpen, CaseStateWaitingOwner, CaseStateWaitingThirdParty}

var ClosedCaseStates = []string{CaseStateClosed, CaseStateAbandoned}

var OpenMessageStatuses = []string{"nouveau", "a_lire", "a_repondre", "propose"}

var ReplySenders = []string{"titulaire", "assistant", "assistant_presume"}

const DefaultWaitingOwnerDays = 5

const CaseClosedReasonCode = "case_closed"

var caseClosedReasonPattern = regexp.MustCompile(`^` + CaseClosedReasonCode + `\s+#([0-9]+)\b`)

func CaseStateEnglish(state string) string {
	switch state {
	case CaseStateOpen:
		return "open"
	case CaseStateWaitingOwner:
		return "waiting_owner"
	case CaseStateWaitingThirdParty:
		return "waiting_third_party"
	case CaseStateClosed:
		return "closed"
	case CaseStateAbandoned:
		return "abandoned"
	default:
		return state
	}
}

type CaseMessage struct {
	ID        int64
	Received  string // recu_le, UTC ISO; "" sorts first, as the Python "" fallback
	Status    string
	Sender    string
	Known     bool
	FromOwner bool // de_titulaire, the fallback read while the sender is NULL
	CaseID    int64
	CaseKnown bool
}

// A NULL sender falls back to the from-owner flag.
func IsReplyMessage(m CaseMessage) bool {
	if m.Known {
		return containsString(ReplySenders, m.Sender)
	}
	return m.FromOwner
}

func sortCaseMessages(messages []CaseMessage) []CaseMessage {
	sorted := append([]CaseMessage{}, messages...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Received != sorted[j].Received {
			return sorted[i].Received < sorted[j].Received
		}
		return sorted[i].ID < sorted[j].ID
	})
	return sorted
}

func BurstCaseMessageIDs(messages []CaseMessage, fromID int64, activeCaseIDs map[int64]bool) []int64 {
	ids := []int64{}
	for _, m := range sortCaseMessages(messages) {
		if m.ID == fromID {
			ids = append(ids, m.ID)
			continue
		}
		if !containsString(OpenMessageStatuses, m.Status) || IsReplyMessage(m) {
			continue
		}
		if m.CaseKnown && activeCaseIDs[m.CaseID] {
			continue
		}
		ids = append(ids, m.ID)
	}
	return ids
}

func ClosedCaseMessageIDs(messages []CaseMessage) []int64 {
	ids := []int64{}
	for _, m := range sortCaseMessages(messages) {
		if containsString(OpenMessageStatuses, m.Status) {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// Stored format "case_closed #<id>": CaseIDFromClosedReason parses it back.
func CaseClosedReason(caseID int64) string {
	return fmt.Sprintf("%s #%d", CaseClosedReasonCode, caseID)
}

func CaseIDFromClosedReason(reason string) (int64, bool) {
	m := caseClosedReasonPattern.FindStringSubmatch(strings.TrimSpace(reason))
	if m == nil {
		return 0, false
	}
	var id int64
	if _, err := fmt.Sscanf(m[1], "%d", &id); err != nil {
		return 0, false
	}
	return id, true
}

// days counts working days; a non-positive count moves nothing. Output is UTC ISO.
func WaitingOwnerDeadline(nowISO string, days int, loc *time.Location) (string, error) {
	return AddWorkingDays(nowISO, days, loc, nil)
}

type CaseRow struct {
	ID       int64
	Title    string
	State    string
	Deadline string // "" when the case has none
}

// An unparseable instant is never due: a bad stored value must not fire a reminder.
func CasePastDeadline(c CaseRow, nowISO string) bool {
	if !containsString(ActiveCaseStates, c.State) || c.Deadline == "" {
		return false
	}
	deadline, err := ParseUTC(c.Deadline)
	if err != nil {
		return false
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return false
	}
	return !deadline.After(now)
}

func DueWaitingOwnerCases(cases []CaseRow, nowISO string) []CaseRow {
	due := []CaseRow{}
	for _, c := range cases {
		if c.State == CaseStateWaitingOwner && CasePastDeadline(c, nowISO) {
			due = append(due, c)
		}
	}
	return due
}

// Working days are Monday-Friday on local dates in loc. Negative when end is before start.
func WorkingDaysBetween(startISO, endISO string, loc *time.Location) (int, error) {
	aInstant, err := ParseUTC(startISO)
	if err != nil {
		return 0, err
	}
	bInstant, err := ParseUTC(endISO)
	if err != nil {
		return 0, err
	}
	zone := locOrLocal(loc)
	aLocal, bLocal := aInstant.In(zone), bInstant.In(zone)
	a := time.Date(aLocal.Year(), aLocal.Month(), aLocal.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(bLocal.Year(), bLocal.Month(), bLocal.Day(), 0, 0, 0, 0, time.UTC)
	sign := 1
	if b.Before(a) {
		a, b, sign = b, a, -1
	}
	n := 0
	for d := a; d.Before(b); {
		d = d.AddDate(0, 0, 1)
		if pythonWeekday(d.Weekday()) < 5 {
			n++
		}
	}
	return sign * n, nil
}

type CaseSectionEntry struct {
	CaseID      int64    `json:"case"`
	Title       string   `json:"title"`
	CaseState   string   `json:"case_state"`
	Deadline    *string  `json:"deadline"`
	WorkingDays *int     `json:"working_days_left"`
	Reasons     []string `json:"reasons"`
	NewMessages int      `json:"new_messages"`
}

// Order: deadline first, a case with no deadline last, then by id.
func CaseSection(cases []CaseRow, newCounts map[int64]int, nowISO string, loc *time.Location) ([]CaseSectionEntry, error) {
	entries := []CaseSectionEntry{}
	for _, c := range cases {
		if !containsString(ActiveCaseStates, c.State) {
			continue
		}
		reasons := []string{}
		if c.State == CaseStateWaitingOwner {
			reasons = append(reasons, "waiting_owner")
		}
		if CasePastDeadline(c, nowISO) {
			reasons = append(reasons, "due")
		}
		n := newCounts[c.ID]
		if n != 0 {
			reasons = append(reasons, "new_messages")
		}
		if len(reasons) == 0 {
			continue
		}
		entry := CaseSectionEntry{
			CaseID: c.ID, Title: c.Title, CaseState: c.State,
			Reasons: reasons, NewMessages: n,
		}
		if c.Deadline != "" {
			deadline := c.Deadline
			entry.Deadline = &deadline
			days, err := WorkingDaysBetween(nowISO, c.Deadline, loc)
			if err != nil {
				return nil, fmt.Errorf("count the working days to case #%d: %w", c.ID, err)
			}
			entry.WorkingDays = &days
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		di, dj := entries[i].Deadline, entries[j].Deadline
		if (di == nil) != (dj == nil) {
			return di != nil
		}
		si, sj := "", ""
		if di != nil {
			si = *di
		}
		if dj != nil {
			sj = *dj
		}
		if si != sj {
			return si < sj
		}
		return entries[i].CaseID < entries[j].CaseID
	})
	return entries, nil
}
