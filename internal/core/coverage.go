// Covering a message by a reply of the owner (ported from `assistant/noyau/regles.py`, visum#22
// and #132), pure: why a reply may cover a message — a direct reply soon after, a late reply, an
// interleaved group exchange, an agent message without a traced send. It never closes anything:
// the agent reads the reply and decides.

package core

import (
	"sort"
	"time"
)

// sortTriageMessages orders a conversation by (received instant, id).
func sortTriageMessages(msgs []TriageMessage) {
	sort.SliceStable(msgs, func(i, j int) bool {
		ti, idi := orderKey(msgs[i])
		tj, idj := orderKey(msgs[j])
		return beforeKey(ti, idi, tj, idj)
	})
}

// CoverageResult is why a reply may cover a message, and the reply that may cover it.
type CoverageResult struct {
	Cause      string
	CoveringID int64
}

// Coverage causes, stable codes.
const (
	CoverageOwnerReply       = "owner_reply"
	CoverageLateReply        = "late_reply"
	CoverageGroupInterleaved = "group_interleaved"
	CoverageAgentWithoutSend = "agent_without_send"
	coverageDirectDays       = 7
	coverageGroupMinutes     = 60
)

var coverageDirectChannels = []string{"chat_1a1", "conversation_mail"}
var coverageGroupChannels = []string{"chat_groupe", "canal_equipe"}

// orderKey is (received instant, id): the order of a conversation.
func orderKey(m TriageMessage) (time.Time, int64) {
	if at, ok := canonicalUTC(m.ReceivedAt); ok {
		return at, m.ID
	}
	at, err := ParseUTC(m.ReceivedAt)
	if err != nil {
		at = time.Time{}
	}
	return at, m.ID
}

// canonicalUTC reads the one form the base stores, `2006-01-02T15:04:05Z`, as ParseUTC does and far faster: a
// conversation is dated once per open message. False for any other text, which ParseUTC then reads.
func canonicalUTC(s string) (time.Time, bool) {
	const shape = "0000-00-00T00:00:00Z"
	if len(s) != len(shape) {
		return time.Time{}, false
	}
	for i := 0; i < len(shape); i++ {
		if shape[i] == '0' && (s[i] < '0' || s[i] > '9') || shape[i] != '0' && s[i] != shape[i] {
			return time.Time{}, false
		}
	}
	two := func(i int) int { return int(s[i]-'0')*10 + int(s[i+1]-'0') }
	year, month, day := two(0)*100+two(2), two(5), two(8)
	hour, minute, second := two(11), two(14), two(17)
	if month < 1 || month > 12 || day < 1 || hour > 23 || minute > 59 || second > 59 {
		return time.Time{}, false
	}
	at := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC)
	return at, at.Day() == day // a day past the end of its month is not a date
}

// beforeKey reports whether order key a sorts strictly before b.
func beforeKey(aTime time.Time, aID int64, bTime time.Time, bID int64) bool {
	if !aTime.Equal(bTime) {
		return aTime.Before(bTime)
	}
	return aID < bID
}

// replySender is who wrote a reply: the stored sender, or the owner for an older owner flag row.
func replySender(m TriageMessage) string {
	if !m.HasSender {
		if m.FromOwner {
			return "titulaire" //nolint:misspell // stored sender value, shared with Python
		}
		return ""
	}
	if containsString(ReplySenders, m.Sender) {
		return m.Sender
	}
	return ""
}

// CoverageByReply is why reply may cover message, or false when it does not. It never closes
// anything: the agent reads the reply and decides.
func CoverageByReply(message, reply TriageMessage, channelType string, discussion []TriageMessage) (string, bool) {
	if !coverable(message, channelType) {
		return "", false
	}
	mTime, mID := orderKey(message)
	rTime, rID := orderKey(reply)
	if !beforeKey(mTime, mID, rTime, rID) {
		return "", false
	}
	interleaved := false
	for _, other := range discussion {
		if !interleaves(message, other) {
			continue
		}
		oTime, oID := orderKey(other)
		if beforeKey(mTime, mID, oTime, oID) && beforeKey(oTime, oID, rTime, rID) {
			interleaved = true
			break
		}
	}
	return coverageCause(message, replySender(reply), mTime, rTime, channelType, interleaved)
}

// coverable says whether a reply may cover message at all.
func coverable(message TriageMessage, channelType string) bool {
	return !IsTriageReplyMessage(message) &&
		containsString([]string{"nouveau", "a_lire", "a_repondre"}, message.Status) && //nolint:misspell // stored status values, shared with Python
		(containsString(coverageDirectChannels, channelType) || containsString(coverageGroupChannels, channelType))
}

// interleaves says whether other, standing between message and a reply in a group, may be what the reply answers.
func interleaves(message, other TriageMessage) bool {
	return !IsTriageReplyMessage(other) &&
		(message.AuthorPersonID == nil || other.AuthorPersonID == nil || *other.AuthorPersonID != *message.AuthorPersonID)
}

// coverageCause is the cause of a reply of sender, sent at rTime after a coverable message of mTime.
func coverageCause(message TriageMessage, sender string, mTime, rTime time.Time, channelType string,
	interleaved bool) (string, bool) {
	if message.StatusBy != nil && *message.StatusBy != "code" && message.StatusAt != "" {
		if decided, err := ParseUTC(message.StatusAt); err == nil && decided.After(rTime) {
			return "", false // a decision after the reply: that reply no longer covers
		}
	}
	if sender == "" || sender == "assistant" {
		return "", false
	}
	if sender == "assistant_presume" { //nolint:misspell // stored sender value, shared with Python
		return CoverageAgentWithoutSend, true
	}
	delay := rTime.Sub(mTime)
	if containsString(coverageDirectChannels, channelType) {
		if delay >= coverageDirectDays*24*time.Hour {
			return CoverageLateReply, true
		}
		return CoverageOwnerReply, true
	}
	if interleaved {
		return CoverageGroupInterleaved, true
	}
	if delay >= coverageGroupMinutes*time.Minute {
		return CoverageLateReply, true
	}
	return CoverageOwnerReply, true
}

// Coverage is the reply of discussion that may cover message: the first direct owner reply, else the
// first reply of any other cause, first in the order of the conversation. discussion needs no order: it is
// read twice and never sorted, one call being made per open message of a conversation.
func Coverage(message TriageMessage, discussion []TriageMessage, channelType string) (CoverageResult, bool) {
	if !coverable(message, channelType) {
		return CoverageResult{}, false
	}
	mTime, mID := orderKey(message)
	// the first message after this one that a later reply of a group may be answering instead
	var oTime time.Time
	var oID int64
	other := false
	if containsString(coverageGroupChannels, channelType) {
		for _, m := range discussion {
			if !interleaves(message, m) {
				continue
			}
			at, id := orderKey(m)
			if beforeKey(mTime, mID, at, id) && (!other || beforeKey(at, id, oTime, oID)) {
				oTime, oID, other = at, id, true
			}
		}
	}
	var owner, first coveringReply
	for _, r := range discussion {
		sender := replySender(r)
		if sender == "" {
			continue
		}
		at, id := orderKey(r)
		if !beforeKey(mTime, mID, at, id) {
			continue
		}
		cause, ok := coverageCause(message, sender, mTime, at, channelType, other && beforeKey(oTime, oID, at, id))
		if !ok {
			continue
		}
		first.keepEarlier(at, id, cause)
		if cause == CoverageOwnerReply {
			owner.keepEarlier(at, id, cause)
		}
	}
	switch {
	case owner.found:
		return CoverageResult{Cause: owner.cause, CoveringID: owner.id}, true
	case first.found:
		return CoverageResult{Cause: first.cause, CoveringID: first.id}, true
	}
	return CoverageResult{}, false
}

// coveringReply is the earliest reply seen so far.
type coveringReply struct {
	at    time.Time
	id    int64
	cause string
	found bool
}

func (c *coveringReply) keepEarlier(at time.Time, id int64, cause string) {
	if !c.found || beforeKey(at, id, c.at, c.id) {
		*c = coveringReply{at: at, id: id, cause: cause, found: true}
	}
}
