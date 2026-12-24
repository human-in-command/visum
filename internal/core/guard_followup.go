// A message already handled, or of a case the owner said never to chase, is never due.
// FollowUpDue gives no date to a closed case; DueFollowUps trusts the dates it is given, as in Python.

package core

import (
	"fmt"
	"sort"
	"time"
)

const (
	// In working days: the delay before a message without an answer is due again.
	FollowUpWorkingDays = 2
	// In minutes: how long a chat stays hot after its last message.
	HotChatMinutes = 15
)

// DueAt is a date set by hand or already computed; "" for none.
type FollowUpMessage struct {
	ID         int64
	Status     string
	ReceivedAt string
	DueAt      string
	NeverChase bool
	CaseState  string
}

func neverDue(m FollowUpMessage) bool {
	return m.NeverChase || containsString(TerminalMessageStatuses, m.Status)
}

// "" for never. A date set by hand wins; otherwise working days after the reception, in loc.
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

// Reads NeverChase and Status, not CaseState.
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

// Never a mail, a team channel or the notes: only a chat can be hot.
func canBeHot(channelType string) bool {
	return channelType == ChannelTypeChat1a1 || channelType == ChannelTypeGroupChat
}

type HotMessage struct {
	ReceivedAt string
	FromOwner  bool
}

// "" when the chat is not hot: the owner's recent message, or someone else's in a chat an automatic mandate covers.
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

// Never shortens a window that ends later; changes nothing outside a chat or without a positive duration.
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
