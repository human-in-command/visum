package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

const (
	FusionResignMinutes      = 10
	FusionResignOwnerMinutes = 2
	OpenWakeupMaxMinutes     = 60
	ResignMaxMinutes         = 60
	ReminderMinMinutes       = 60
	ReminderMaxMinutes       = 24 * 60
	ResignWindowDays         = 7
	ResignsPerPass           = 3 // so a down channel does not stall
	NotifyDetailMaxRunes     = 300
)

var (
	ActiveBurstStatuses = []string{"nouveau", "a_lire", "a_repondre"} //nolint:misspell // stored statuses shared with Python

	WakeupReasonPriority = []string{
		WakeupOwner, WakeupAutoChannel, WakeupUrgent, WakeupIncoming,
		WakeupTopicToScope, WakeupCheckpoint, WakeupHealth,
	}
)

type WakeupNotifier interface {
	Wake(ctx context.Context, line string) (ok bool, detail string, err error)
}

func ResignDelayMinutes(reason string) int {
	if reason == WakeupOwner {
		return FusionResignOwnerMinutes
	}
	return FusionResignMinutes
}

// -1 when the reason is unknown.
func WakeupReasonRank(reason string) int {
	for i, r := range WakeupReasonPriority {
		if r == reason {
			return i
		}
	}
	return -1
}

// "" when none is recognized.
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

// An empty lastSignISO means never tried: always signaled.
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

// Strongest reason first, then newest id first (visum#127).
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

type TriageStateEntry struct {
	MessageID int64
	State     string
}

// Counts items no successful non-checkpoint wake-up has signaled yet (visum#24).
func PendingCheckpointCount(entries []TriageStateEntry, signaledIDs map[int64]bool) int64 {
	var n int64
	for _, e := range entries {
		if containsString(TriageWaitingStates, e.State) && !signaledIDs[e.MessageID] {
			n++
		}
	}
	return n
}

// Account metadata per pair, for per-scope checkpoint filtering (visum#30).
type CheckpointPairMeta struct {
	AccountID        *int64
	ChannelAccountID *int64
}

// Pairs without a known account follow the default schedule (visum#30).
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

// Weekday 0 is Monday.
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

// Must match the JSON that Python stores in `message.reveil_reporte_info`.
type postponedPayload struct {
	ChannelID        int64   `json:"canal_id"`
	ChannelType      string  `json:"canal_type"`
	Urgency          string  `json:"urgence"`
	ReceivedAt       string  `json:"recu_le"`
	FromOwner        anyBool `json:"de_titulaire"`
	Nature           string  `json:"nature,omitempty"`
	Incoming         anyBool `json:"message_entrant"`
	MentionsOwner    *bool   `json:"mentionne_titulaire"`
	AutoMandate      anyBool `json:"couvert_par_mandat_auto"`
	TopicsToQualify  []int64 `json:"sujets_a_qualifier"`
	ToScope          anyBool `json:"sujet_a_cadrer"`
	Answered         anyBool `json:"deja_repondu"`
	ReactedAfterSend anyBool `json:"reagi_apres_envoi,omitempty"` //nolint:misspell // stored postponed field
}

// null decodes as false; SQLite-style 0/1 numbers decode too.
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

func EncodePostponedMessage(m WakeupMessage) (string, error) {
	topics := m.TopicsToQualify
	if topics == nil {
		topics = []int64{}
	}
	payload := postponedPayload{
		ChannelID:        m.ChannelID,
		ChannelType:      m.ChannelType,
		Urgency:          m.Urgency,
		ReceivedAt:       m.ReceivedAt,
		FromOwner:        anyBool(m.Owner),
		Incoming:         anyBool(m.Incoming),
		MentionsOwner:    m.MentionsOwner,
		AutoMandate:      anyBool(m.AutoMandate),
		TopicsToQualify:  topics,
		ToScope:          anyBool(m.ToScope),
		Answered:         anyBool(m.Answered),
		ReactedAfterSend: anyBool(m.ReactedAfterSend),
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return "", fmt.Errorf("encode postponed message #%d: %w", m.ID, err)
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

func DecodePostponedMessage(raw string, id int64, postponedAt string) (WakeupMessage, error) {
	var p postponedPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return WakeupMessage{}, fmt.Errorf("decode postponed message #%d: %w", id, err)
	}
	return WakeupMessage{
		ID:               id,
		ChannelID:        p.ChannelID,
		ChannelType:      p.ChannelType,
		ReceivedAt:       p.ReceivedAt,
		PostponedAt:      postponedAt,
		Owner:            bool(p.FromOwner),
		Answered:         bool(p.Answered),
		ReactedAfterSend: bool(p.ReactedAfterSend),
		Urgency:          p.Urgency,
		AutoMandate:      bool(p.AutoMandate),
		Incoming:         bool(p.Incoming),
		ToScope:          bool(p.ToScope),
		MentionsOwner:    p.MentionsOwner,
		TopicsToQualify:  p.TopicsToQualify,
	}, nil
}

func TruncateRunesPrefix(s string, max int) string {
	return truncateRunes(s, max)
}
