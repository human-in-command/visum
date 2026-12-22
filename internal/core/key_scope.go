// What belongs to one client key (#797): the mandates it may act under, its own automatic-send caps and its own
// suspension. Pure. Nothing of a key ever widens another: a mandate that names a key serves that key alone, a cap of a
// key adds to the global one, and the global suspension stays above every key.

package core

import "time"

// HoldsMandate says the caller may act under a mandate, mandateKey being the key it names, nil for none: the mandates
// of before the keys had their own serve a call without a key and the roles that govern (Unrestricted).
func (s KeyCaller) HoldsMandate(mandateKey *int64) bool {
	if mandateKey == nil {
		return s.Unrestricted()
	}
	return s.ID != 0 && s.ID == *mandateKey
}

// SeesMandate says a listing shows the scope a mandate: its own, and all of them to who governs.
func (s KeyCaller) SeesMandate(mandateKey *int64) bool {
	return s.Unrestricted() || s.HoldsMandate(mandateKey)
}

// ScopeSendRules keeps the mode lines that count for a scope: the lines under no mandate, those of its own mandates,
// and every `never` of a mandate that names no key. The owner said those of the whole installation, so they hold a new
// key too; they only restrict, and carry no commitment for it. The lines given are not changed.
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

// CollectionSendRules keeps the mode lines the collection reads. It sends nothing: it looks for the automatic channels
// to read often and to wake for, whatever the key that collects. The automatic lines of every key count, and what
// restricts one key does not hide the automatic channel of another.
func CollectionSendRules(rules []SendRule) []SendRule {
	out := make([]SendRule, 0, len(rules))
	for _, r := range rules {
		if r.MandateID == nil || r.MandateKeyID == nil || r.Send == SendAuto {
			out = append(out, r)
		}
	}
	return out
}

// WokenMessage is a message of a wake-up as the mode lines weigh it: its conversation and its author, with no topic
// chosen, and the topic it is presumed to be about.
type WokenMessage struct {
	Send          SendContext
	PresumedTopic *int64
}

// CoveredByAutoMandate says whether the mode lines make a message one an automatic mandate covers, and the topics that
// would (visum#432): the rule of the collection, and of what a caller reads afterwards.
func CoveredByAutoMandate(rules []SendRule, m WokenMessage, defaultMark string) (bool, []int64) {
	mode := ResolveSendMode(rules, m.Send, defaultMark)
	topics := []int64{}
	for _, topic := range AutoTopicsIfQualified(rules, m.Send, m.PresumedTopic, defaultMark) {
		topics = append(topics, topic.TopicID)
	}
	return len(topics) > 0 || (mode.Send == SendAuto && mode.MandateID != nil), topics
}

// ShownWakeupReason is the reason of a wake-up as the caller reads it. The collection wakes for the automatic channels
// of every key, so `canal_auto` can come from the mandate of another: it reads as an incoming message to a caller whose
// own mandates cover none of its messages, whatever they cover elsewhere. rules are the active mode lines of every key.
// Where no mandate of another caller answers alone, the stored reason is read as before.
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

// AutoSuspension is what suspends the automatic sends of a call: the global switch, and the one of its key.
type AutoSuspension struct {
	Global bool
	Key    bool
}

// On says the automatic sends of the call are suspended.
func (s AutoSuspension) On() bool { return s.Global || s.Key }

// AutoSend is one automatic send counted by the caps: its instant and the key that made it, 0 without one.
type AutoSend struct {
	AtUTC string
	KeyID int64
}

// ScopedCaps are the caps a call sends under: the global ones, over every send, and those of its key, over its own.
type ScopedCaps struct {
	Global AutoSendCaps
	Key    AutoSendCaps
}

// Active says at least one cap is set.
func (c ScopedCaps) Active() bool { return c.Global.Active() || c.Key.Active() }

// SendTimes are the instants of the sends, all of them.
func SendTimes(sends []AutoSend) []string {
	times := make([]string, len(sends))
	for i, send := range sends {
		times[i] = send.AtUTC
	}
	return times
}

// SendTimesOfKey are the instants of the sends one key made, none for a call without a key.
func SendTimesOfKey(sends []AutoSend, keyID int64) []string {
	times := []string{}
	for _, send := range sends {
		if keyID != 0 && send.KeyID == keyID {
			times = append(times, send.AtUTC)
		}
	}
	return times
}

// EvaluateScopedCaps is EvaluateAutoSendCaps for a call: the global caps over every send, then the caps of its key
// over the sends of that key alone. A call without a key has no cap of its own.
func EvaluateScopedCaps(caps ScopedCaps, sends []AutoSend, keyID int64, now time.Time, loc *time.Location,
	tr *Translator) []Refusal {
	refusals := EvaluateAutoSendCaps(caps.Global, SendTimes(sends), now, loc, tr)
	if keyID == 0 {
		return refusals
	}
	return append(refusals, evaluateCaps(caps.Key, SendTimesOfKey(sends, keyID), now, loc, tr, keyCapTexts)...)
}

// KeyCapsRequireApproval says a change of a key's caps needs the owner's approval: when it raises or removes one.
func KeyCapsRequireApproval(from, to AutoSendCaps) bool {
	return CapChangeRequiresApproval(from.Hourly, to.Hourly) || CapChangeRequiresApproval(from.Daily, to.Daily)
}

// KeySuspensionInReach says a key with a reach may move the suspension of the key it names: its own only. Any other
// one, there or not, gets the same refusal, so the answer tells nothing of the other keys. Without a reach, any key.
func KeySuspensionInReach(r *Reach, callerKey, named int64) error {
	if r == nil || (callerKey != 0 && named == callerKey) {
		return nil
	}
	return OutsideReachError("a client key with a reach suspends its own automatic sends (`--key` with its own id) or " +
		"those of every key (no `--key`), never those of another key by name")
}
