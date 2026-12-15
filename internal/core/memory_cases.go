// Cases in triage (ported from `assistant/noyau/dossiers.py`): who handles a conversation,
// with no new column. Pure: rows in, ids and sections out, deadlines computed from an injected
// instant. The states keep their stored meaning — see the file header of the Python module.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The stored states of a case (`dossiers.ACTIFS` / `FERMES`).
const (
	CaseStateOpen              = "ouvert"
	CaseStateWaitingOwner      = "attente_titulaire"
	CaseStateWaitingThirdParty = "attente_tiers"
	CaseStateClosed            = "clos"
	CaseStateAbandoned         = "abandonne"
)

// ActiveCaseStates are the states in which a case is still handled (`ACTIFS`).
var ActiveCaseStates = []string{CaseStateOpen, CaseStateWaitingOwner, CaseStateWaitingThirdParty}

// ClosedCaseStates are the states in which a case is done (`FERMES`).
var ClosedCaseStates = []string{CaseStateClosed, CaseStateAbandoned}

// OpenMessageStatuses are the message states a case still carries (`STATUTS_OUVERTS`).
var OpenMessageStatuses = []string{"nouveau", "a_lire", "a_repondre", "propose"}

// ReplySenders are the stored senders of a reply written by the owner or the agent
// (`EMETTEURS_REPONSE`).
var ReplySenders = []string{"titulaire", "assistant", "assistant_presume"}

// DefaultWaitingOwnerDays is the default of `[case] waiting_owner_days`.
const DefaultWaitingOwnerDays = 5

// CaseClosedReasonCode is the coded reason of a message closed with its case.
const CaseClosedReasonCode = "case_closed"

var caseClosedReasonPattern = regexp.MustCompile(`^` + CaseClosedReasonCode + `\s+#([0-9]+)\b`)

// CaseStateEnglish names a stored case state in English (the `values` of names.json); an
// unknown state keeps its stored spelling.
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

// CaseMessage is one message as the burst and the closure cascade read it.
type CaseMessage struct {
	ID        int64
	Received  string // recu_le, UTC ISO; "" sorts first, as the Python "" fallback
	Status    string
	Sender    string
	Known     bool // the sender column is set (not NULL)
	FromOwner bool // de_titulaire, the fallback read while the sender is NULL
	CaseID    int64
	CaseKnown bool
}

// IsReplyMessage says whether a message is someone's reply: the owner or the agent wrote it
// (`dossiers.est_reponse`). A NULL sender falls back to de_titulaire.
func IsReplyMessage(m CaseMessage) bool {
	if m.Known {
		return containsString(ReplySenders, m.Sender)
	}
	return m.FromOwner
}

// sortCaseMessages orders oldest first, by received instant then id, as every walk here does.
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

// BurstCaseMessageIDs answers the ids a case opened from fromID attaches, oldest first
// (`dossiers.rafale`): the message itself always; every other open message of its conversation
// that is not a reply and not already in an active case.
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

// ClosedCaseMessageIDs answers the ids a closing case closes: its messages still open, oldest
// first (`dossiers.a_clore`).
func ClosedCaseMessageIDs(messages []CaseMessage) []int64 {
	ids := []int64{}
	for _, m := range sortCaseMessages(messages) {
		if containsString(OpenMessageStatuses, m.Status) {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// CaseClosedReason is the coded `message_status.reason` of a message closed with its case:
// « case_closed #<id> » (`dossiers.raison_dossier_clos`).
func CaseClosedReason(caseID int64) string {
	return fmt.Sprintf("%s #%d", CaseClosedReasonCode, caseID)
}

// CaseIDFromClosedReason reads the case id a « case_closed #<id> » reason names, false when
// the reason names none (`dossiers.dossier_de_raison`).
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

// WaitingOwnerDeadline is the deadline of a case set to wait for the owner: days working days
// from nowISO (UTC ISO out) (`dossiers.echeance_attente_titulaire`). A non-positive count
// moves nothing, as in `AddWorkingDays`.
func WaitingOwnerDeadline(nowISO string, days int, loc *time.Location) (string, error) {
	return AddWorkingDays(nowISO, days, loc, nil)
}

// CaseRow is one case as the due checks and the section read it.
type CaseRow struct {
	ID       int64
	Title    string
	State    string
	Deadline string // "" when the case has none
}

// CasePastDeadline says whether an active case is past its deadline (`dossiers.echu`). An
// unparseable instant is never due: a bad stored value must not fire a reminder.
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

// DueWaitingOwnerCases answers the cases waiting for the owner whose deadline has passed: the
// checkpoint reminds them (`dossiers.dus`).
func DueWaitingOwnerCases(cases []CaseRow, nowISO string) []CaseRow {
	due := []CaseRow{}
	for _, c := range cases {
		if c.State == CaseStateWaitingOwner && CasePastDeadline(c, nowISO) {
			due = append(due, c)
		}
	}
	return due
}

// WorkingDaysBetween counts the working days (Monday-Friday, local dates in loc) from the
// start instant to the end instant (`conversations.jours_ouvres_entre`): 0 the same day,
// negative when the end is before the start.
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

// CaseSectionEntry is one line of the cases section of `to-handle` (`dossiers.section`).
type CaseSectionEntry struct {
	CaseID      int64    `json:"case"`
	Title       string   `json:"title"`
	CaseState   string   `json:"case_state"`
	Deadline    *string  `json:"deadline"`
	WorkingDays *int     `json:"working_days_left"`
	Reasons     []string `json:"reasons"`
	NewMessages int      `json:"new_messages"`
}

// CaseSection is the cases section of `to-handle` (`dossiers.section`): one entry per active
// case waiting for the owner, past its deadline, or with a new message (newCounts by case id).
// The deadline first (no deadline last), then by id. Reasons are `waiting_owner`, `due`,
// `new_messages`.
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
