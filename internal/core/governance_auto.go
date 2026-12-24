// Automatic answers as pure readings (ported from the automatic part of
// `assistant/noyau/regles.py`): when an automatic mode must still wait for an agreement,
// which topics would qualify a context, and how the signature mark is applied. Decisions
// only; nothing is sent or stored here.

package core

import (
	"fmt"
	"sort"
	"strings"
)

// ApplyMark puts the signature mark on a text once, when the mark is the marked one.
func ApplyMark(text, mark string, markedText *string) string {
	if mark != MarkMarquee {
		return text
	}
	m := DefaultMarkText
	if markedText != nil && *markedText != "" {
		m = *markedText
	}
	if strings.HasPrefix(strings.TrimLeftFunc(text, searchSpace), m) {
		return text
	}
	return m + "\n" + text
}

// QualifiedAutoTopic is one topic that, once declared, would make a context automatic under a
// mandate: what a wake-up may hint at, never a send by itself.
type QualifiedAutoTopic struct {
	TopicID   int64  `json:"topic_id"`
	Send      string `json:"send"`
	Mark      string `json:"mark"`
	MandateID *int64 `json:"mandate_id"`
	RuleID    *int64 `json:"mode_rule_id"`
}

// AutoTopicsIfQualified answers the topics that would make this context automatic under a
// mandate. Empty when the context already carries a topic, or is notes or agenda.
func AutoTopicsIfQualified(rules []SendRule, ctx SendContext, presumedTopicID *int64, defaultMark string) []QualifiedAutoTopic {
	out := []QualifiedAutoTopic{}
	if ctx.TopicID != nil || (ctx.ChannelType != nil && (*ctx.ChannelType == ChannelNotes || *ctx.ChannelType == ChannelAgenda)) {
		return out
	}
	seen := map[int64]bool{}
	candidates := []int64{}
	for _, r := range rules {
		if r.TopicID != nil && r.Send == SendAuto && r.MandateID != nil && !seen[*r.TopicID] {
			seen[*r.TopicID] = true
			candidates = append(candidates, *r.TopicID)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		pi := presumedTopicID != nil && candidates[i] == *presumedTopicID
		pj := presumedTopicID != nil && candidates[j] == *presumedTopicID
		if pi != pj {
			return pi
		}
		return candidates[i] < candidates[j]
	})
	for _, topicID := range candidates {
		next := ctx
		tid := topicID
		next.TopicID = &tid
		mode := ResolveSendMode(rules, next, defaultMark)
		if mode.Send == SendAuto && mode.MandateID != nil && !mode.HiddenRule {
			out = append(out, QualifiedAutoTopic{TopicID: topicID, Send: mode.Send, Mark: mode.Mark,
				MandateID: cloneInt64Ptr(mode.MandateID), RuleID: cloneInt64Ptr(mode.RuleID)})
		}
	}
	return out
}

// ClosedMessageStatuses are the message statuses that are done.
var ClosedMessageStatuses = []string{"clos", "ignore"} // the stored statuses shared with Python

// MessageForAuto is one message as the automatic-answer check reads it.
type MessageForAuto struct {
	ID        int64
	Status    string
	Sender    *string // nil when the sender column is not set
	FromOwner bool
}

// Auto obstacle codes, shared with the Python module byte for byte.
const (
	AutoObstacleNobodyWaiting   = "personne_n_attend" //nolint:misspell // stored code shared with Python
	AutoObstacleClosed          = "message_clos"      //nolint:misspell // stored code shared with Python
	AutoObstacleAlreadyAnswered = "deja_repondu"      //nolint:misspell // stored code shared with Python
	AutoObstacleNoTopic         = "sans_sujet"        //nolint:misspell // stored code shared with Python
	AutoObstacleTopicToDeclare  = "sujet_a_dire"      //nolint:misspell // stored code shared with Python
)

// AutoObstacle says why a message whose mode is automatic still waits for an agreement, or ""
// when nothing stands in the way: an automatic send only answers somebody, still open, nobody
// on our side wrote after it, on the topic the mode names and the declared ones.
func AutoObstacle(mode SendMode, channelType string, msg *MessageForAuto, answeredAfter bool, declaredTopicIDs []int64) string {
	if mode.Send != SendAuto || channelType == ChannelNotes || channelType == ChannelAgenda {
		return ""
	}
	if msg == nil || msg.FromOwner || (msg.Sender != nil && containsString(ReplySenders, *msg.Sender)) {
		return AutoObstacleNobodyWaiting
	}
	if containsString(ClosedMessageStatuses, msg.Status) {
		return AutoObstacleClosed
	}
	if answeredAfter {
		return AutoObstacleAlreadyAnswered
	}
	if mode.WithoutTopic {
		return AutoObstacleNoTopic
	}
	for _, id := range declaredTopicIDs {
		if mode.TopicID == nil || id != *mode.TopicID {
			return AutoObstacleTopicToDeclare
		}
	}
	return ""
}

// OnOwnerAgreement turns a mode into a proposal once an obstacle is met, with the reason.
func OnOwnerAgreement(mode SendMode, obstacle string, messageID *int64) SendMode {
	if obstacle == "" {
		return mode
	}
	suite := "show the owner the text and wait for their agreement: `visum propose`"
	if messageID != nil {
		suite = fmt.Sprintf("show the owner the text and wait for their agreement: `visum propose %d`", *messageID)
	}
	var reason string
	switch obstacle {
	case AutoObstacleNobodyWaiting:
		reason = "nobody asked for this message: " + suite
	case AutoObstacleClosed:
		reason = "this message is closed, nobody is waiting for an answer: " + suite
	case AutoObstacleAlreadyAnswered:
		reason = "someone on your side already wrote after this message: " + suite
	case AutoObstacleNoTopic:
		reason = "this topic is not one that gets automatic answers (the owner can allow it: `visum mandate topics`): " + suite
	case AutoObstacleTopicToDeclare:
		idText := "ID"
		if messageID != nil {
			idText = fmt.Sprintf("%d", *messageID)
		}
		reason = fmt.Sprintf("the message and the pre-flight do not name the same allowed topic. If it is this one, `visum message qualify %s --topic …` and the same `--topic` at the pre-flight; otherwise %s", idText, suite)
	default:
		reason = suite
	}
	out := mode
	out.Explanation = append(append([]string{}, mode.Explanation...), reason)
	out.Send = SendProposal
	out.OnOwnerAgreement = reason
	return out
}
