// Follow-ups and hot conversations (ported from the end of `assistant/noyau/regles.py`): when a message without an
// answer is due again, and how long a chat stays hot after an exchange or a send. Pure. A message already
// handled, or of a case the owner said never to chase, is never due. FollowUpDue gives no date to the
// messages of a closed case; DueFollowUps trusts the dates it is given and does not look at the case, as in Python.

package core

import (
	"fmt"
	"sort"
	"time"
)

const (
	// FollowUpWorkingDays is the delay before a message without an answer is due again.
	FollowUpWorkingDays = 2
	// HotChatMinutes is how long a chat stays hot after its last message (`DUREE_CHAUD_MIN`).
	HotChatMinutes = 15
)

// FollowUpMessage is a message that waits for an answer, with what its case says. DueAt is a date set by hand or
// already computed, "" for none.
type FollowUpMessage struct {
	ID         int64
	Status     string
	ReceivedAt string
	DueAt      string
	NeverChase bool
	CaseState  string
}

// neverDue says whether a message is out of follow-ups for good.
func neverDue(m FollowUpMessage) bool {
	return m.NeverChase || containsString(TerminalMessageStatuses, m.Status)
}

// FollowUpDue is when a message is due again (`echeance_relance`), "" for never. A date set by hand wins; otherwise it
// is some working days after the reception, in loc.
func FollowUpDue(m FollowUpMessage, nowISO string, delayDays int, loc *time.Location, workingDays []time.Weekday) (string, error) {
	if neverDue(m) || m.CaseState == CaseStateClosed || m.CaseState == CaseStateAbandoned {
		return "", nil
	}
	if m.DueAt != "" {
		return m.DueAt, nil
	}
	from := m.ReceivedAt
	if from == "" {
		from = nowISO
	}
	due, err := AddWorkingDays(from, delayDays, loc, workingDays)
	if err != nil {
		return "", fmt.Errorf("follow-up date of message %d: %w", m.ID, err)
	}
	return due, nil
}

// DueFollowUps lists the messages whose date is reached, the oldest date first (`relances_dues`). It
// reads NeverChase and Status, not CaseState.
func DueFollowUps(messages []FollowUpMessage, nowISO string) ([]FollowUpMessage, error) {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return nil, fmt.Errorf("due follow-ups: %w", err)
	}
	type dated struct {
		message FollowUpMessage
		due     time.Time
	}
	due := []dated{}
	for _, m := range messages {
		if neverDue(m) || m.DueAt == "" {
			continue
		}
		at, err := ParseUTC(m.DueAt)
		if err != nil {
			return nil, fmt.Errorf("due follow-ups: message %d: %w", m.ID, err)
		}
		if !at.After(now) {
			due = append(due, dated{m, at})
		}
	}
	sort.SliceStable(due, func(i, j int) bool { return due[i].due.Before(due[j].due) })
	out := []FollowUpMessage{}
	for _, d := range due {
		out = append(out, d.message)
	}
	return out, nil
}

// canBeHot says whether a channel type is a chat that may become hot: never a mail, a team channel or the notes.
func canBeHot(channelType string) bool {
	return channelType == ChannelTypeChat1a1 || channelType == ChannelTypeGroupChat
}

// HotMessage is a recent message of a chat.
type HotMessage struct {
	ReceivedAt string
	FromOwner  bool
}

// HotUntil is until when a chat is hot because an exchange is going on (`mode_conversation`), "" when it is not: a
// message of the owner in the last minutes, or one of someone else in a chat an automatic mandate covers.
func HotUntil(channelType string, autoMandate bool, recent []HotMessage, nowISO string) (string, error) {
	if !canBeHot(channelType) {
		return "", nil
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return "", fmt.Errorf("hot conversation: %w", err)
	}
	live := false
	var last time.Time
	for _, m := range recent {
		at, err := ParseUTC(m.ReceivedAt)
		if err != nil {
			return "", fmt.Errorf("hot conversation: %w", err)
		}
		if at.After(now) || minutesSince(at, now, HotChatMinutes) {
			continue
		}
		live = live || m.FromOwner || autoMandate
		if at.After(last) {
			last = at
		}
	}
	if !live {
		return "", nil
	}
	return ToUTCISO(last.Add(HotChatMinutes * time.Minute)), nil
}

// HotAfterSend is the new end of the hot window of a chat after a send (`chaud_apres_envoi`). It never shortens a
// window that ends later, and changes nothing outside a chat or without a positive duration.
func HotAfterSend(channelType, current, nowISO string, minutes int) (string, error) {
	if !canBeHot(channelType) || minutes <= 0 {
		return current, nil
	}
	end, err := extendedEnd(current, nowISO, minutes)
	if err != nil {
		return "", fmt.Errorf("hot conversation after a send: %w", err)
	}
	return end, nil
}
