// An instant that does not read is an error, never a wake-up silently held or dropped.

package core

import (
	"fmt"
	"time"
)

// Calm rule and maximum wait, in minutes.
const (
	CalmMinutes          = 2
	MaxPostponeMinutes   = 4
	AgentSendReplyWindow = 24 * time.Hour
)

// The reactive window of a conversation, in minutes: beyond two hours it is a lasting setting, not a quick one.
const (
	ReactiveDefaultMinutes = 30
	ReactiveMaxMinutes     = 120
)

// Stored reasons. The owner's exchange (visum#416) leaves as message_entrant: the set is fixed, no reason of its own.
const (
	WakeupOwner        = "titulaire"  //nolint:misspell // stored reason shared with Python
	WakeupAutoChannel  = "canal_auto" //nolint:misspell // stored reason shared with Python
	WakeupUrgent       = "urgent"
	WakeupIncoming     = "message_entrant" //nolint:misspell // stored reason shared with Python
	WakeupTopicToScope = "sujet_a_cadrer"  //nolint:misspell // stored reason shared with Python
	WakeupCheckpoint   = "point"
	WakeupHealth       = "sante" //nolint:misspell // stored reason shared with Python
	urgencyImmediate   = "immediate"
	senderOther        = "autrui" //nolint:misspell // stored sender shared with Python
	natureMachine      = "machine"
	wakeupSignalChars  = 200 // in characters: a number and a reason, nothing else
)

var wakeupPriority = []string{WakeupOwner, WakeupAutoChannel, WakeupUrgent, WakeupIncoming, WakeupTopicToScope}

func minutesSince(from, to time.Time, minutes int) bool {
	return to.Sub(from) >= time.Duration(minutes)*time.Minute
}

// Waits until the last message is calmMinutes old, never past maxPostpone minutes after the first
// postponement ("" when there was none).
func ShouldPostpone(lastReceivedAt, postponedAt, nowISO string, calmMinutes, maxPostpone int) (bool, error) {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return false, fmt.Errorf("postpone a wake-up: %w", err)
	}
	last, err := ParseUTC(lastReceivedAt)
	if err != nil {
		return false, fmt.Errorf("postpone a wake-up: %w", err)
	}
	if minutesSince(last, now, calmMinutes) {
		return false, nil
	}
	if postponedAt == "" {
		return true, nil
	}
	first, err := ParseUTC(postponedAt)
	if err != nil {
		return false, fmt.Errorf("postpone a wake-up: %w", err)
	}
	return !minutesSince(first, now, maxPostpone), nil
}

// The end must be strictly in the future; no end is no window.
func IsReactive(until, nowISO string) (bool, error) {
	if until == "" {
		return false, nil
	}
	return instantAfter(until, nowISO)
}

func ReactiveEnd(current, nowISO string, minutes int, tr *Translator) (string, error) {
	if minutes < 1 || minutes > ReactiveMaxMinutes {
		return "", fmt.Errorf("%s", tr.T("msg.regles.reactive_minutes_range",
			IntParam("max", ReactiveMaxMinutes), IntParam("defaut", ReactiveDefaultMinutes))) //nolint:misspell // catalogue parameter shared with Python
	}
	return extendedEnd(current, nowISO, minutes)
}

func extendedEnd(current, nowISO string, minutes int) (string, error) {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return "", err
	}
	end := now.Add(time.Duration(minutes) * time.Minute)
	if current == "" {
		return ToUTCISO(end), nil
	}
	standing, err := ParseUTC(current)
	if err != nil {
		return "", err
	}
	if standing.After(end) {
		return current, nil
	}
	return ToUTCISO(end), nil
}

// MentionsOwner is nil when nobody knows; PostponedAt is "" for a new one.
// An answered message no longer wakes on its own.
type WakeupMessage struct {
	ID               int64
	ChannelID        int64
	ChannelType      string
	ReceivedAt       string
	PostponedAt      string
	OwnerNotes       bool
	Owner            bool
	Answered         bool
	ReactedAfterSend bool
	Urgency          string
	AutoMandate      bool // covered by an automatic mandate AND the follow level wakes (visum#432, as assistant/collecte.py)
	Incoming         bool
	ToScope          bool
	MentionsOwner    *bool
	TopicsToQualify  []int64
}

// Wakes whatever the pace: outside a group, urgent, naming the owner, or when nobody knows.
func EscapesPace(m WakeupMessage) bool {
	return !containsString(GroupChannelTypes, m.ChannelType) || m.Urgency == urgencyImmediate ||
		m.MentionsOwner == nil || *m.MentionsOwner
}

// LastWakeupAt is "" when there was none.
type ConversationPace struct {
	Minutes      int
	LastWakeupAt string
}

func PaceHolds(pace ConversationPace, nowISO string) (bool, error) {
	if pace.LastWakeupAt == "" {
		return false, nil
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return false, err
	}
	last, err := ParseUTC(pace.LastWakeupAt)
	if err != nil {
		return false, err
	}
	return !minutesSince(last, now, pace.Minutes), nil
}

// "" for none.
func WakeupReasonOf(m WakeupMessage) string {
	switch {
	case m.AutoMandate:
		return WakeupAutoChannel
	case m.Urgency == urgencyImmediate:
		return WakeupUrgent
	case m.Incoming:
		return WakeupIncoming
	case m.ToScope:
		return WakeupTopicToScope
	}
	return ""
}

type IncomingMessage struct {
	Sender         string
	AuthorName     string
	AuthorMail     string
	AuthorNature   string
	Recipients     []MessageRecipient
	Classification string
	ChannelType    string
	OwnerAddresses []string
	GroupFollowed  bool
}

// Never from an automated person: the declared nature alone decides, never the name or address (visum#687).
func IncomingMessageWakes(m IncomingMessage) bool {
	if m.Sender != senderOther || containsString(AutomatedPersonNatures, m.AuthorNature) {
		return false
	}
	switch m.ChannelType {
	case ChannelTypeChat1a1:
		return true
	case ChannelTypeGroupChat, ChannelTypeTeam:
		return m.GroupFollowed
	case ChannelMail:
		return m.Classification != "other" && RecipientRole(m.Recipients, m.OwnerAddresses) == "to"
	}
	return false
}

// A number and a reason only, 200 characters at most: nothing of the messages themselves.
func WakeupSignalLine(number int64, reason string, tr *Translator) string {
	line := tr.T("msg.regles.wakeup_signal", IntParam("numero", number), StringParam("motif", tr.Value(reason))) //nolint:misspell // catalogue parameters shared with Python
	return searchRunesPrefix(line, wakeupSignalChars)
}

type TimedChannelMessage struct {
	ID         int64
	ChannelID  int64
	ReceivedAt string
}

func FollowsAgentSend(receivedAt string, agentSendInstants []string) (bool, error) {
	if len(agentSendInstants) == 0 {
		return false, nil
	}
	msgAt, err := ParseUTC(receivedAt)
	if err != nil {
		return false, fmt.Errorf("agent send reply window: %w", err)
	}
	for _, raw := range agentSendInstants {
		sendAt, err := ParseUTC(raw)
		if err != nil {
			continue
		}
		delta := msgAt.Sub(sendAt)
		if delta > 0 && delta < AgentSendReplyWindow {
			return true, nil
		}
	}
	return false, nil
}

func AgentSendReplyIDs(messages []TimedChannelMessage, agentSendsByChannel map[int64][]string) (map[int64]bool, error) {
	out := map[int64]bool{}
	for _, m := range messages {
		ok, err := FollowsAgentSend(m.ReceivedAt, agentSendsByChannel[m.ChannelID])
		if err != nil {
			return nil, err
		}
		if ok {
			out[m.ID] = true
		}
	}
	return out, nil
}
