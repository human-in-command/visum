package core

import (
	"slices"
	"strconv"
)

var SubscriptionReasons = WakeupReasonPriority

func (s WakeupSubscription) Value() string {
	if s.Axis == SubscriptionReason {
		return s.Reason
	}
	return strconv.FormatInt(s.TargetID, 10)
}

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

func AddSubscriptions(have, asked []WakeupSubscription) (all, added []WakeupSubscription) {
	all = slices.Clone(have)
	for _, s := range asked {
		if !slices.Contains(all, s) {
			all, added = append(all, s), append(added, s)
		}
	}
	return all, added
}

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

// A key with a reach never gets the health reason: it counts the whole database.
// A nil reach holds everything.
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
			held = s.Reason != WakeupHealth
		}
		if !held {
			out = append(out, s)
		}
	}
	return out
}
