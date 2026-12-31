// Nothing of one client key widens another (#797): a mandate naming a key serves that key alone,
// its caps add to the global ones, and the global suspension stays above every key.

package core

import "time"

// mandateKey is the key a mandate names, nil when it names none.
func (s KeyCaller) HoldsMandate(mandateKey *int64) bool {
	if mandateKey == nil {
		return s.Unrestricted()
	}
	return s.ID != 0 && s.ID == *mandateKey
}

func (s KeyCaller) SeesMandate(mandateKey *int64) bool {
	return s.Unrestricted() || s.HoldsMandate(mandateKey)
}

// The owner's never lines of the whole installation hold for a new key too; they only restrict.
func ScopeSendRules(rules []SendRule, s KeyCaller) []SendRule {
	out := make([]SendRule, 0, len(rules))
	for _, r := range rules {
		switch {
		case r.MandateID == nil || s.HoldsMandate(r.MandateKeyID):
		case r.MandateKeyID == nil && r.Send == SendNever:
			r.MandateCommitment = false
		default:
			continue
		}
		out = append(out, r)
	}
	return out
}

func AutoMandateInForce(rules []SendRule, s KeyCaller) bool {
	return len(AutoLinesInForce(rules, s)) > 0
}

func AutoLinesInForce(rules []SendRule, s KeyCaller) []SendRule {
	if !s.Unrestricted() {
		rules = ScopeSendRules(rules, s)
	}
	out := []SendRule{}
	for _, r := range rules {
		if r.Send == SendAuto && r.MandateID != nil && ruleActive(r) && !r.KeyStopped && !neverSendsAlone(r.ChannelType) {
			out = append(out, r)
		}
	}
	return out
}

func neverSendsAlone(channelType *string) bool {
	return channelType != nil && (*channelType == ChannelMail || *channelType == ChannelTypeTeam)
}

type AutoLine struct {
	ChannelType *string
	TopicID     *int64
}

func AutoLineCases(lines []AutoLine) (noMessageWithoutTopic, nothingAlone bool) {
	for _, l := range lines {
		switch {
		case neverSendsAlone(l.ChannelType):
			nothingAlone = true
		case l.TopicID != nil:
		case l.ChannelType == nil || (*l.ChannelType != ChannelNotes && *l.ChannelType != ChannelAgenda):
			noMessageWithoutTopic = true
		}
	}
	return noMessageWithoutTopic, nothingAlone
}

func AutoSwitchKey(suspended, mandateInForce bool) string {
	switch {
	case suspended:
		return "accueil.interrupteur_coupe"
	case mandateInForce:
		return "accueil.interrupteur_mandat"
	default:
		return "accueil.interrupteur_sans_mandat"
	}
}

// What restricts one key does not hide the automatic channel of another: the collection reads every key's.
func CollectionSendRules(rules []SendRule) []SendRule {
	out := make([]SendRule, 0, len(rules))
	for _, r := range rules {
		if r.MandateID == nil || r.MandateKeyID == nil || r.Send == SendAuto {
			out = append(out, r)
		}
	}
	return out
}

type WokenMessage struct {
	Send          SendContext
	PresumedTopic *int64
}

// Whether an automatic mandate covers the message, and the topics that would (visum#432).
func CoveredByAutoMandate(rules []SendRule, m WokenMessage, defaultMark string) (bool, []int64) {
	mode := ResolveSendMode(rules, m.Send, defaultMark)
	topics := []int64{}
	for _, topic := range AutoTopicsIfQualified(rules, m.Send, m.PresumedTopic, defaultMark) {
		topics = append(topics, topic.TopicID)
	}
	return len(topics) > 0 || (mode.Send == SendAuto && mode.MandateID != nil), topics
}

// canal_auto of another key's mandate reads as an incoming message to a caller whose own mandates
// cover none of its messages: the collection wakes for every key.
func ShownWakeupReason(reason string, rules []SendRule, by KeyCaller, messages []WokenMessage) string {
	if reason != WakeupAutoChannel {
		return reason
	}
	others := !by.Unrestricted()
	for _, r := range rules {
		others = others || (r.Send == SendAuto && r.MandateID != nil && !by.HoldsMandate(r.MandateKeyID))
	}
	if !others {
		return reason
	}
	own := ScopeSendRules(rules, by)
	for _, m := range messages {
		if covered, _ := CoveredByAutoMandate(own, m, ""); covered {
			return reason
		}
	}
	return WakeupIncoming
}

type AutoSuspension struct {
	Global bool
	Key    bool
}

func (s AutoSuspension) On() bool { return s.Global || s.Key }

// The key that made it is 0 without one.
type AutoSend struct {
	AtUTC string
	KeyID int64
}

type ScopedCaps struct {
	Global AutoSendCaps
	Key    AutoSendCaps
}

func (c ScopedCaps) Active() bool { return c.Global.Active() || c.Key.Active() }

func SendTimes(sends []AutoSend) []string {
	times := make([]string, len(sends))
	for i, send := range sends {
		times[i] = send.AtUTC
	}
	return times
}

// Empty for a call without a key.
func SendTimesOfKey(sends []AutoSend, keyID int64) []string {
	times := []string{}
	for _, send := range sends {
		if keyID != 0 && send.KeyID == keyID {
			times = append(times, send.AtUTC)
		}
	}
	return times
}

// A call without a key has no cap of its own.
func EvaluateScopedCaps(caps ScopedCaps, sends []AutoSend, keyID int64, now time.Time, loc *time.Location,
	tr *Translator) []Refusal {
	refusals := EvaluateAutoSendCaps(caps.Global, SendTimes(sends), now, loc, tr)
	if keyID == 0 {
		return refusals
	}
	return append(refusals, evaluateCaps(caps.Key, SendTimesOfKey(sends, keyID), now, loc, tr, keyCapTexts)...)
}

// A change that raises or removes a key's cap needs the owner's approval.
func KeyCapsRequireApproval(from, to AutoSendCaps) bool {
	return CapChangeRequiresApproval(from.Hourly, to.Hourly) || CapChangeRequiresApproval(from.Daily, to.Daily)
}

// Any other key, existing or not, gets the same refusal: the answer tells nothing of the other keys.
func KeySuspensionInReach(r *Reach, callerKey, named int64) error {
	if r == nil || (callerKey != 0 && named == callerKey) {
		return nil
	}
	return OutsideReachError("a client key with a reach suspends its own automatic sends (`--key` with its own id) or " +
		"those of every key (no `--key`), never those of another key by name")
}
