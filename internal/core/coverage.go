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
	at, err := ParseUTC(m.ReceivedAt)
	if err != nil {
		at = time.Time{}
	}
	return at, m.ID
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
	if IsTriageReplyMessage(message) || !containsString([]string{"nouveau", "a_lire", "a_repondre"}, message.Status) { //nolint:misspell // stored status values, shared with Python
		return "", false
	}
	mTime, mID := orderKey(message)
	rTime, rID := orderKey(reply)
	if !beforeKey(mTime, mID, rTime, rID) {
		return "", false
	}
	if !containsString(coverageDirectChannels, channelType) && !containsString(coverageGroupChannels, channelType) {
		return "", false
	}
	if message.StatusBy != nil && *message.StatusBy != "code" && message.StatusAt != "" {
		if decided, err := ParseUTC(message.StatusAt); err == nil && decided.After(rTime) {
			return "", false // a decision after the reply: that reply no longer covers
		}
	}
	sender := replySender(reply)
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
	for _, other := range discussion {
		oTime, oID := orderKey(other)
		between := beforeKey(mTime, mID, oTime, oID) && beforeKey(oTime, oID, rTime, rID)
		if between && !IsTriageReplyMessage(other) &&
			(message.AuthorPersonID == nil || other.AuthorPersonID == nil || *other.AuthorPersonID != *message.AuthorPersonID) {
			return CoverageGroupInterleaved, true
		}
	}
	if delay >= coverageGroupMinutes*time.Minute {
		return CoverageLateReply, true
	}
	return CoverageOwnerReply, true
}

// Coverage is the reply of discussion that may cover message: the first direct owner reply, else the
// first reply of any other cause.
func Coverage(message TriageMessage, discussion []TriageMessage, channelType string) (CoverageResult, bool) {
	ordered := append([]TriageMessage(nil), discussion...)
	sortTriageMessages(ordered)
	var first *CoverageResult
	for _, r := range ordered {
		if replySender(r) == "" {
			continue
		}
		cause, ok := CoverageByReply(message, r, channelType, ordered)
		if !ok {
			continue
		}
		if cause == CoverageOwnerReply {
			return CoverageResult{Cause: cause, CoveringID: r.ID}, true
		}
		if first == nil {
			candidate := CoverageResult{Cause: cause, CoveringID: r.ID}
			first = &candidate
		}
	}
	if first == nil {
		return CoverageResult{}, false
	}
	return *first, true
}
