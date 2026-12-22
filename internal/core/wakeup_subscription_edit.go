// The change of the wake-up subscriptions of a client key (visum#433): which axes and reasons exist, how a stored value
// reads, what a subscription adds or an unsubscription leaves, and which ones the key's reach keeps from ever matching.
// Pure: the store writes the result, `client-key subscribe|unsubscribe` words it.

package core

import (
	"slices"
	"strconv"
)

// SubscriptionReasons are the wake-up reasons a key may subscribe to: every one the planner gives.
var SubscriptionReasons = WakeupReasonPriority

// Value is a subscription's target as stored: the id of the account, space or topic, or the stored reason.
func (s WakeupSubscription) Value() string {
	if s.Axis == SubscriptionReason {
		return s.Reason
	}
	return strconv.FormatInt(s.TargetID, 10)
}

// SubscriptionOf reads a stored subscription; false for an axis, an id or a reason that is none.
func SubscriptionOf(keyID int64, axis, value string) (WakeupSubscription, bool) {
	out := WakeupSubscription{KeyID: keyID, Axis: axis}
	switch axis {
	case SubscriptionReason:
		out.Reason = value
		return out, slices.Contains(SubscriptionReasons, value)
	case SubscriptionAccount, SubscriptionSpace, SubscriptionTopic:
		id, err := strconv.ParseInt(value, 10, 64)
		out.TargetID = id
		return out, err == nil && id > 0
	}
	return WakeupSubscription{}, false
}

// AddSubscriptions is what a key is subscribed to after asked, and which of them are new, each once, in order.
func AddSubscriptions(have, asked []WakeupSubscription) (all, added []WakeupSubscription) {
	all = slices.Clone(have)
	for _, s := range asked {
		if !slices.Contains(all, s) {
			all, added = append(all, s), append(added, s)
		}
	}
	return all, added
}

// RemoveSubscriptions is what a key stays subscribed to without asked, and which of them were removed.
func RemoveSubscriptions(have, asked []WakeupSubscription) (left, removed []WakeupSubscription) {
	for _, s := range have {
		if slices.Contains(asked, s) {
			removed = append(removed, s)
		} else {
			left = append(left, s)
		}
	}
	return left, removed
}

// SubscriptionsOutOfReach are the subscriptions that wake nothing under a key's reach: an account or a space the
// reach does not hold, and the reasons whose wake-ups carry no message, which count over the whole database. A nil
// reach holds everything; a topic has no place of its own and is not told apart.
func SubscriptionsOutOfReach(subscriptions []WakeupSubscription, reach *Reach) []WakeupSubscription {
	if reach == nil {
		return nil
	}
	var out []WakeupSubscription
	for _, s := range subscriptions {
		held := true
		switch s.Axis {
		case SubscriptionAccount:
			held = reach.Accounts[s.TargetID]
		case SubscriptionSpace:
			held = reach.Spaces[s.TargetID]
		case SubscriptionReason:
			held = s.Reason != WakeupCheckpoint && s.Reason != WakeupHealth
		}
		if !held {
			out = append(out, s)
		}
	}
	return out
}
