// Pure wake-up orchestration rules (ported from `assistant/collecte.py`): re-signaling backoff,
// unacknowledged wake-up reminder selection, primary reason ordering, checkpoint pair filtering
// and pending counts, initial-section detection, postponed-message JSON serialization, and the
// WakeupNotifier port. No database, no clock, no I/O.

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// Wake-up signaling and re-signaling constants shared with Python (`assistant/collecte.py`).
const (
	FusionResignMinutes      = 10      // minimum gap before re-signaling an open wake-up
	FusionResignOwnerMinutes = 2       // minimum gap before re-signaling an open owner wake-up
	OpenWakeupMaxMinutes     = 60      // maximum age for an open wake-up to absorb new messages
	ResignMaxMinutes         = 60      // cap for exponential retry backoff on failed signals
	ReminderMinMinutes       = 60      // first reminder for a delivered unacknowledged wake-up
	ReminderMaxMinutes       = 24 * 60 // cap for delivered wake-up reminders (24 h)
	ResignWindowDays         = 7       // unacknowledged wake-ups older than 7 days stop re-signaling
	ResignsPerPass           = 3       // maximum re-signals per pass so a down channel does not stall
	NotifyDetailMaxRunes     = 300     // cap stored in `reveil.notify_detail`
)

// Wake-up ordering and active-burst status constants shared with Python.
var (
	// ActiveBurstStatuses are the active message statuses included in a conversation burst.
	ActiveBurstStatuses = []string{"nouveau", "a_lire", "a_repondre"} //nolint:misspell // stored statuses shared with Python

	// WakeupReasonPriority orders every stored wake-up reason, strongest first (`PRIORITE_MOTIFS`).
	WakeupReasonPriority = []string{
		WakeupOwner, WakeupAutoChannel, WakeupUrgent, WakeupIncoming,
		WakeupTopicToScope, WakeupCheckpoint, WakeupHealth,
	}
)

// WakeupNotifier delivers one wake-up signal line after a collection pass commits.
type WakeupNotifier interface {
	Wake(ctx context.Context, line string) (ok bool, detail string, err error)
}

// ResignDelayMinutes returns the base wait in minutes before re-signaling an open wake-up of
// reason (`delai_resigne_min`): 2 for owner notes, 10 for every other reason.
func ResignDelayMinutes(reason string) int {
	if reason == WakeupOwner {
		return FusionResignOwnerMinutes
	}
	return FusionResignMinutes
}

// WakeupReasonRank returns the priority index of reason in WakeupReasonPriority, or -1 if unknown.
func WakeupReasonRank(reason string) int {
	for i, r := range WakeupReasonPriority {
		if r == reason {
			return i
		}
	}
	return -1
}

// PrimaryWakeupReason returns the highest-priority reason among reasons (`motif_principal`), or ""
// when none is recognized.
func PrimaryWakeupReason(reasons []string) string {
	best := ""
	bestRank := len(WakeupReasonPriority)
	for _, r := range reasons {
		rank := WakeupReasonRank(r)
		if rank >= 0 && rank < bestRank {
			bestRank = rank
			best = r
		}
	}
	return best
}

// ShouldSignalWakeup reports whether a wake-up should be signaled (or re-signaled) at nowISO
// (`doit_signer`): always true when never tried (`lastSignISO == ""`), otherwise after delayMin
// minutes with exponential backoff on consecutive failures capped at ResignMaxMinutes.
func ShouldSignalWakeup(lastSignISO, nowISO string, consecutiveFailures, delayMin int) (bool, error) {
	if lastSignISO == "" {
		return true, nil
	}
	if consecutiveFailures > 1 {
		shift := consecutiveFailures - 1
		if shift > 10 {
			shift = 10
		}
		scaled := delayMin * (1 << shift)
		if scaled > ResignMaxMinutes {
			scaled = ResignMaxMinutes
		}
		delayMin = scaled
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return false, fmt.Errorf("signal wake-up time: %w", err)
	}
	last, err := ParseUTC(lastSignISO)
	if err != nil {
		return false, fmt.Errorf("signal wake-up last attempt: %w", err)
	}
	return now.Sub(last).Seconds() >= float64(delayMin)*60, nil
}

// ResignCandidate is one unacknowledged wake-up considered for re-signaling (`reveils_a_resigner`).
type ResignCandidate struct {
	ID                  int64
	Reason              string
	CreatedAt           string
	NotifyOK            *int // nil never tried, 0 failed, 1 delivered
	LastSignalAt        string
	ConsecutiveFailures int
	SuccessCount        int
	NewCount            int
	UrgentOpen          bool
	Current             bool
}

// WakeupsToResign selects unacknowledged wake-ups due for retry or reminder at nowISO
// (`reveils_a_resigner`, visum#127), ordered strongest reason first then newest id first, capped
// at max (defaults to ResignsPerPass).
func WakeupsToResign(candidates []ResignCandidate, nowISO string,
	inWindow, checkpointOpen bool, max int) ([]ResignCandidate, error) {
	if max <= 0 {
		max = ResignsPerPass
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return nil, fmt.Errorf("resign wake-ups time: %w", err)
	}
	due := []ResignCandidate{}
	for _, c := range candidates {
		ok, err := resignCandidateDue(c, now, nowISO, inWindow, checkpointOpen)
		if err != nil {
			return nil, err
		}
		if ok {
			due = append(due, c)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		ri, rj := WakeupReasonRank(due[i].Reason), WakeupReasonRank(due[j].Reason)
		if ri != rj {
			return ri < rj
		}
		return due[i].ID > due[j].ID
	})
	if len(due) > max {
		due = due[:max]
	}
	return due, nil
}

func resignCandidateDue(c ResignCandidate, now time.Time, nowISO string,
	inWindow, checkpointOpen bool) (bool, error) {
	if WakeupReasonRank(c.Reason) < 0 {
		return false, nil
	}
	if c.NewCount <= 0 && !c.Current {
		return false, nil
	}
	createdAt, err := ParseUTC(c.CreatedAt)
	if err != nil {
		return false, fmt.Errorf("resign candidate #%d created_at: %w", c.ID, err)
	}
	delivered := c.NotifyOK != nil && *c.NotifyOK == 1
	ageMin := now.Sub(createdAt).Minutes()
	allowed := inWindow ||
		c.Reason == WakeupOwner ||
		c.UrgentOpen ||
		(checkpointOpen && c.Reason == WakeupCheckpoint) ||
		(!delivered && ageMin < OpenWakeupMaxMinutes)
	if !allowed {
		return false, nil
	}
	refTime := c.LastSignalAt
	if refTime == "" {
		refTime = c.CreatedAt
	}
	if delivered {
		exp := c.SuccessCount - 1
		if exp < 0 {
			exp = 0
		}
		if exp > 10 {
			exp = 10
		}
		delay := ReminderMinMinutes * (1 << exp)
		if delay > ReminderMaxMinutes {
			delay = ReminderMaxMinutes
		}
		return ShouldSignalWakeup(refTime, nowISO, 0, delay)
	}
	return ShouldSignalWakeup(refTime, nowISO, c.ConsecutiveFailures, ResignDelayMinutes(c.Reason))
}

// TriageStateEntry pairs a message id with its derived triage state for checkpoint backlog counts.
type TriageStateEntry struct {
	MessageID int64
	State     string
}

// PendingCheckpointCount counts waiting triage items (`to_handle`, `to_confirm`, `to_read`) that no
// successful non-checkpoint wake-up has signaled yet (`en_attente_point`, visum#24).
func PendingCheckpointCount(entries []TriageStateEntry, signaledIDs map[int64]bool) int64 {
	var n int64
	for _, e := range entries {
		if containsString(TriageWaitingStates, e.State) && !signaledIDs[e.MessageID] {
			n++
		}
	}
	return n
}

// CheckpointPairMeta carries the account metadata of one triage pair for per-scope checkpoint
// filtering (`du_point`, visum#30).
type CheckpointPairMeta struct {
	AccountID        *int64
	ChannelAccountID *int64
}

// FilterIndicesForCheckpoint returns the indices of pairs whose account schedule rings at point on
// now's local weekday (`du_point`, visum#30). Pairs without a known account follow defaultSchedule.
func FilterIndicesForCheckpoint(pairs []CheckpointPairMeta, point string, now time.Time, loc *time.Location,
	schedulesByAccount map[int64]Schedule, defaultSchedule Schedule) []int {
	day := pythonWeekday(ToLocal(now, loc).Weekday())
	out := make([]int, 0, len(pairs))
	for i, p := range pairs {
		sched := defaultSchedule
		if acctID := firstNonZeroInt64(p.AccountID, p.ChannelAccountID); acctID > 0 {
			if s, ok := schedulesByAccount[acctID]; ok {
				sched = s
			}
		}
		if RingsAtLabel(sched, day, point) {
			out = append(out, i)
		}
	}
	return out
}

func firstNonZeroInt64(a, b *int64) int64 {
	if a != nil && *a != 0 {
		return *a
	}
	if b != nil && *b != 0 {
		return *b
	}
	return 0
}

// RingsAtLabel says whether a schedule rings at the checkpoint named label (`8h`, `12h30`) on a weekday, Monday 0.
func RingsAtLabel(s Schedule, weekday int, label string) bool {
	return containsInt(s.Days, weekday) && ringsAtTime(s.Times, label)
}

func ringsAtTime(times []TimeOfDay, label string) bool {
	for _, t := range times {
		if t.Label() == label {
			return true
		}
	}
	return false
}

// InitialSectionsForPass computes which collection sections are initial (seeded as closed with no
// wake-up) for one pass (`une_passe`).
func InitialSectionsForPass(col Collection, seed bool) map[string]bool {
	if seed {
		return map[string]bool{
			"mails": true, "chats": true, "canaux_equipe": true, "agenda": true, "notes": true,
		}
	}
	if col.InitialSections != nil {
		out := make(map[string]bool, len(col.InitialSections))
		for _, s := range col.InitialSections {
			out[s] = true
		}
		return out
	}
	if !col.FirstPass {
		return map[string]bool{}
	}
	return map[string]bool{
		"mails": true, "chats": true, "canaux_equipe": true, "agenda": true,
	}
}

// postponedPayload matches the exact JSON shape stored in `message.reveil_reporte_info` by Python.
type postponedPayload struct {
	ChannelID       int64   `json:"canal_id"`
	ChannelType     string  `json:"canal_type"`
	Urgency         string  `json:"urgence"`
	ReceivedAt      string  `json:"recu_le"`
	FromOwner       anyBool `json:"de_titulaire"`
	Nature          string  `json:"nature,omitempty"`
	Incoming        anyBool `json:"message_entrant"`
	MentionsOwner   *bool   `json:"mentionne_titulaire"`
	AutoMandate     anyBool `json:"couvert_par_mandat_auto"`
	TopicsToQualify []int64 `json:"sujets_a_qualifier"`
	ToScope         anyBool `json:"sujet_a_cadrer"`
	Answered        anyBool `json:"deja_repondu"`
}

// anyBool unmarshals JSON booleans, SQLite-style 0/1 numbers, or null (false) and marshals as bool.
type anyBool bool

func (b *anyBool) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	switch string(trimmed) {
	case "true", "1":
		*b = true
		return nil
	case "false", "0", "null", "":
		*b = false
		return nil
	default:
		var v bool
		if err := json.Unmarshal(trimmed, &v); err != nil {
			return err
		}
		*b = anyBool(v)
		return nil
	}
}

// EncodePostponedMessage serializes a postponed WakeupMessage into the JSON format stored in
// `message.reveil_reporte_info`.
func EncodePostponedMessage(m WakeupMessage) (string, error) {
	topics := m.TopicsToQualify
	if topics == nil {
		topics = []int64{}
	}
	payload := postponedPayload{
		ChannelID:       m.ChannelID,
		ChannelType:     m.ChannelType,
		Urgency:         m.Urgency,
		ReceivedAt:      m.ReceivedAt,
		FromOwner:       anyBool(m.Owner),
		Incoming:        anyBool(m.Incoming),
		MentionsOwner:   m.MentionsOwner,
		AutoMandate:     anyBool(m.AutoMandate),
		TopicsToQualify: topics,
		ToScope:         anyBool(m.ToScope),
		Answered:        anyBool(m.Answered),
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return "", fmt.Errorf("encode postponed message #%d: %w", m.ID, err)
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

// DecodePostponedMessage decodes a `message.reveil_reporte_info` JSON blob written by Go or Python.
func DecodePostponedMessage(raw string, id int64, postponedAt string) (WakeupMessage, error) {
	var p postponedPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return WakeupMessage{}, fmt.Errorf("decode postponed message #%d: %w", id, err)
	}
	return WakeupMessage{
		ID:              id,
		ChannelID:       p.ChannelID,
		ChannelType:     p.ChannelType,
		ReceivedAt:      p.ReceivedAt,
		PostponedAt:     postponedAt,
		Owner:           bool(p.FromOwner),
		Answered:        bool(p.Answered),
		Urgency:         p.Urgency,
		AutoMandate:     bool(p.AutoMandate),
		Incoming:        bool(p.Incoming),
		ToScope:         bool(p.ToScope),
		MentionsOwner:   p.MentionsOwner,
		TopicsToQualify: p.TopicsToQualify,
	}, nil
}

// TruncateRunesPrefix returns at most max runes from s.
func TruncateRunesPrefix(s string, max int) string {
	return truncateRunes(s, max)
}
