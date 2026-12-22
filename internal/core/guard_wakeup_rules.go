// When a conversation may wake the agent (ported from the calm, reactive, pace and incoming-message rules of
// `assistant/noyau/regles.py`): the small decisions the wake-up planner of guard_wakeup.go puts together. Pure: the
// current instant is always a parameter. An instant that does not read is an error, never a wake-up silently held or
// dropped.

package core

import (
	"fmt"
	"time"
)

// The calm rules (`CALME_MIN`, `REPORT_MAX_MIN`): a wake-up waits for a conversation quiet for two minutes, and never
// waits more than four.
const (
	CalmMinutes        = 2
	MaxPostponeMinutes = 4
)

// The reactive window of a conversation, in minutes: beyond two hours it is a lasting setting, not a quick one.
const (
	ReactiveDefaultMinutes = 30
	ReactiveMaxMinutes     = 120
)

// The reasons of a wake-up, as stored. The owner's exchange (visum#416) leaves as `message_entrant`: the stored-reason
// set is fixed, so it carries no reason of its own — its text tells that only the owner's messages are requests.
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
	wakeupSignalChars  = 200 // the bridge signal says a number and a reason, nothing else
)

// wakeupPriority orders the reasons a message may have, the strongest first (`PRIORITE_MOTIFS_REVEIL`).
var wakeupPriority = []string{WakeupOwner, WakeupAutoChannel, WakeupUrgent, WakeupIncoming, WakeupTopicToScope}

// minutesSince reports whether at least that many minutes passed from one instant to another.
func minutesSince(from, to time.Time, minutes int) bool {
	return to.Sub(from) >= time.Duration(minutes)*time.Minute
}

// ShouldPostpone says whether the wake-up of a conversation still waits (`doit_reporter`): not once its last message
// is calmMinutes old, and never past maxPostpone minutes after the first postponement ("" when there was none).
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

// IsReactive says whether the reactive window of a conversation is open (`est_reactif`): an end strictly in the
// future. No end is no window.
func IsReactive(until, nowISO string) (bool, error) {
	if until == "" {
		return false, nil
	}
	return instantAfter(until, nowISO)
}

// ReactiveEnd is the new end of a reactive window of that many minutes from now (`fin_mode_reactif`). It extends a
// window still open and never shortens it.
func ReactiveEnd(current, nowISO string, minutes int, tr *Translator) (string, error) {
	if minutes < 1 || minutes > ReactiveMaxMinutes {
		return "", fmt.Errorf("%s", tr.T("msg.regles.reactive_minutes_range",
			IntParam("max", ReactiveMaxMinutes), IntParam("defaut", ReactiveDefaultMinutes))) //nolint:misspell // catalogue parameter shared with Python
	}
	return extendedEnd(current, nowISO, minutes)
}

// extendedEnd is now plus some minutes, or the current end when it is later.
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

// WakeupMessage is one message waiting to wake the agent. MentionsOwner is nil when nobody knows; ToScope marks a
// topic or a case to scope; OwnerNotes a message of the owner in their notes chat; Owner a message of the owner in a
// conversation that may wake (visum#416, the exchange wake); Answered one the owner already answered (`owner_reply`,
// it no longer wakes on its own); PostponedAt is "" for a new one.
type WakeupMessage struct {
	ID              int64
	ChannelID       int64
	ChannelType     string
	ReceivedAt      string
	PostponedAt     string
	OwnerNotes      bool
	Owner           bool
	Answered        bool
	Urgency         string
	AutoMandate     bool // covered by an automatic mandate AND the follow level wakes (visum#432, as assistant/collecte.py)
	Incoming        bool
	ToScope         bool
	MentionsOwner   *bool
	TopicsToQualify []int64
}

// EscapesPace says whether a message wakes the agent whatever the pace of its conversation (`echappe_au_rythme`):
// outside a group, urgent, naming the owner, or when nobody knows whether it does.
func EscapesPace(m WakeupMessage) bool {
	return !containsString(GroupChannelTypes, m.ChannelType) || m.Urgency == urgencyImmediate ||
		m.MentionsOwner == nil || *m.MentionsOwner
}

// ConversationPace is the pace of a conversation and its last wake-up ("" when there was none).
type ConversationPace struct {
	Minutes      int
	LastWakeupAt string
}

// PaceHolds says whether a pace still holds the wake-ups of its conversation (`rythme_retient`).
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

// WakeupReasonOf is the reason a message of someone else wakes the agent for (`motif_message`), "" for none.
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

// IncomingMessage is a collected message and its surroundings, as the incoming rule reads them. GroupFollowed says
// that the follow-up rule of the group wakes the agent.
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

// IncomingMessageWakes says whether a message of someone else wakes the agent (`message_entrant_concerne`): in a
// one-to-one chat, in a mail addressed directly to the owner, or in a followed group; never from an
// automated person (visum#687: the declared nature alone decides, never the name or address).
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

// WakeupSignalLine is the line sent on the control bridge (`ligne_signe`): a number and a reason, 200 characters at
// most, nothing of the messages themselves. The reason is a stored code (`sante`, `point`, …): the line shows it in
// the language in force; the stored value never changes.
func WakeupSignalLine(number int64, reason string, tr *Translator) string {
	line := tr.T("msg.regles.wakeup_signal", IntParam("numero", number), StringParam("motif", tr.Value(reason))) //nolint:misspell // catalogue parameters shared with Python
	return searchRunesPrefix(line, wakeupSignalChars)
}
