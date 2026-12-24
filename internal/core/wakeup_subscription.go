// The routing of planned wake-ups to client keys (visum#433). PlanWakeups decides whether a message wakes, as
// before; this decides which keys each wake-up goes to, by the subscriptions of each key to an account, a space, a
// topic or a reason. What no key takes stays with the main path, so nothing is lost, and with no subscription the
// plan comes out as it went in. A key never gets a message out of its reach (#721). Pure: the caller reads the keys,
// their subscriptions and the facts of the messages.

package core

import (
	"fmt"
	"slices"
)

// MainWakeupKey is the empty key: the single delivery path of an install, which takes what no key takes.
const MainWakeupKey int64 = 0

// The axes a key may subscribe on.
const (
	SubscriptionAccount = "account"
	SubscriptionSpace   = "space"
	SubscriptionTopic   = "topic"
	SubscriptionReason  = "reason"
)

// WakeupSubscription is one subscription of a key: TargetID names the account, space or topic; Reason, on the reason
// axis only, is the stored reason of a wake-up (WakeupOwner, WakeupUrgent, …).
type WakeupSubscription struct {
	KeyID    int64
	Axis     string
	TargetID int64
	Reason   string
}

// WakeupKey is a client key as the routing reads it. Reach is its reach resolved at this pass, not at the time it
// subscribed (nil is unrestricted). The open wake-ups are the key's own, which its new ones merge into.
type WakeupKey struct {
	ID                int64
	Label             string
	Role              string
	Revoked           bool
	Reach             *Reach
	OpenWakeupID      *int64
	OpenOwnerWakeupID *int64
}

// WakeupRouteMessage is what the routing knows of a message: the message as the planner reads it, its account and
// space (each possibly absent) and its topics, TopicsToQualify counting as topics too.
type WakeupRouteMessage struct {
	WakeupMessage
	AccountID *int64
	SpaceID   *int64
	TopicIDs  []int64
	// AutoForOthers are the keys to which the automatic channel of this message is another caller's (visum#797).
	AutoForOthers []int64
	// For each key with a rule of its own on this message, why it wakes that key, "" when it does not (visum#961).
	OwnReasons map[int64]string
}

// reasonFor is the reason of a wake-up as a key reads it for this message (ShownWakeupReason).
func (m WakeupRouteMessage) reasonFor(keyID int64, reason string) string {
	if reason == WakeupAutoChannel && slices.Contains(m.AutoForOthers, keyID) {
		return WakeupIncoming
	}
	return reason
}

// WakeupRouting is what a plan is routed by. Messages holds the facts of the planned messages by id: a message with
// no facts cannot be placed and stays with the main path.
type WakeupRouting struct {
	Keys          []WakeupKey
	Subscriptions []WakeupSubscription
	Messages      map[int64]WakeupRouteMessage
}

// RoutedWakeup is the share of one planned wake-up that one key gets. CardPrefix is the key's label, set on the
// owner's wake-ups only: every subscribed key's card lands in the owner's thread and says whose it is.
type RoutedWakeup struct {
	KeyID      int64
	CardPrefix string
	Wakeup     PlannedWakeup
}

// RouteWakeups splits each planned wake-up by key, the main path first and then the keys by id. A message two keys
// subscribe to counts once in the share of each; the main path gets the messages no key takes. A wake-up with no
// message (checkpoint, collection health) goes by its reason alone. A key with a reach gets no health one, whose text
// counts over the whole database; its checkpoint is planned from its reach (OwnCheckpoint) and takes nothing from the
// main path.
//
// A share holding all the messages of its wake-up keeps its text; a smaller one has its text rewritten from its own
// messages, so it counts and names nothing of the others.
func RouteWakeups(wakeups []PlannedWakeup, routing WakeupRouting, tr *Translator) ([]RoutedWakeup, error) {
	keys := subscribedKeys(routing)
	routed := []RoutedWakeup{}
	for _, wakeup := range wakeups {
		shares, err := splitWakeup(wakeup, keys, routing.Messages).routed(routing.Messages, tr)
		if err != nil {
			return nil, err
		}
		routed = append(routed, shares...)
	}
	return routed, nil
}

// wakeupSplit is who takes what of one planned wake-up: the share of each key, in the order of keys, and the messages
// left to the main path.
type wakeupSplit struct {
	wakeup PlannedWakeup
	keys   []subscribedKey
	takes  []bool
	shares [][]int64
	rest   []int64
	total  int // the distinct messages of the wake-up
}

// splitWakeup gives each message of a wake-up to the keys that subscribed to it, and a wake-up with none to the keys
// that subscribed to its reason.
func splitWakeup(wakeup PlannedWakeup, keys []subscribedKey, facts map[int64]WakeupRouteMessage) wakeupSplit {
	split := wakeupSplit{wakeup: wakeup, keys: keys, takes: make([]bool, len(keys)), shares: make([][]int64, len(keys)),
		rest: []int64{}}
	for i, key := range keys {
		split.takes[i] = len(wakeup.MessageIDs) == 0 && (key.Reach == nil || wakeup.Reason == WakeupCheckpoint) &&
			key.subscribes(wakeup.Reason, nil)
	}
	seen := map[int64]bool{}
	for _, id := range wakeup.MessageIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if message, known := facts[id]; !known || !split.give(id, message) {
			split.rest = append(split.rest, id)
		}
	}
	split.total = len(seen)
	return split
}

// give adds a message to the share of every key that subscribed to it and may see it; false when none did.
func (s *wakeupSplit) give(id int64, message WakeupRouteMessage) bool {
	taken := false
	for i, key := range s.keys {
		if key.takes(s.wakeup.Reason, &message) {
			s.shares[i] = append(s.shares[i], id)
			s.takes[i], taken = true, true
		}
	}
	return taken
}

// routed writes the shares, the main path first and then the keys.
func (s wakeupSplit) routed(facts map[int64]WakeupRouteMessage, tr *Translator) ([]RoutedWakeup, error) {
	out := []RoutedWakeup{}
	nobody := len(s.wakeup.MessageIDs) == 0 && !s.takenWhole()
	if len(s.rest) > 0 || nobody {
		share, err := wakeupShare(s.wakeup, s.rest, s.total, facts, tr)
		if err != nil {
			return nil, err
		}
		out = append(out, RoutedWakeup{KeyID: MainWakeupKey, Wakeup: share})
	}
	for i, key := range s.keys {
		if !s.takes[i] {
			continue
		}
		share, err := wakeupShare(s.wakeup, s.shares[i], s.total, facts, tr)
		if err != nil {
			return nil, err
		}
		entry := RoutedWakeup{KeyID: key.ID, Wakeup: share}
		if s.wakeup.Reason == WakeupOwner {
			entry.CardPrefix = key.Label
			entry.Wakeup.MergeInto = cloneInt64Ptr(key.OpenOwnerWakeupID)
		} else {
			entry.Wakeup.MergeInto = cloneInt64Ptr(key.OpenWakeupID)
		}
		out = append(out, entry)
	}
	return out, nil
}

// takenWhole says whether a key without a reach takes a wake-up with no message: the main path then has none.
func (s wakeupSplit) takenWhole() bool {
	for i, key := range s.keys {
		if s.takes[i] && key.Reach == nil {
			return true
		}
	}
	return false
}

// subscribedKey is a key that may receive, with its subscriptions.
type subscribedKey struct {
	WakeupKey
	subscriptions []WakeupSubscription
}

// subscribedKeys keeps the keys that may receive, by id: not revoked, not the main one, with a subscription.
func subscribedKeys(routing WakeupRouting) []subscribedKey {
	keys := []subscribedKey{}
	for _, key := range routing.Keys {
		if key.Revoked || key.ID == MainWakeupKey {
			continue
		}
		own := []WakeupSubscription{}
		for _, s := range routing.Subscriptions {
			if s.KeyID == key.ID {
				own = append(own, s)
			}
		}
		if len(own) > 0 {
			keys = append(keys, subscribedKey{WakeupKey: key, subscriptions: own})
		}
	}
	slices.SortFunc(keys, func(a, b subscribedKey) int { return int(a.ID - b.ID) })
	return keys
}

// takes says whether a key takes a message of a wake-up from the main path: in its reach, and subscribed to what
// wakes it, which its own rules decide when one applies.
func (k subscribedKey) takes(reason string, message *WakeupRouteMessage) bool {
	if own, ruled := message.OwnReasons[k.ID]; ruled {
		if own == "" {
			return false
		}
		reason = own
	}
	return k.Reach.HoldsChannel(message.ChannelID) && k.subscribes(reason, message)
}

// subscribes says whether a key subscribed to a wake-up of this reason, or to this message of it (nil for a wake-up
// with none). The owner's wake-up goes by the owner reason alone: an account, space or topic does not call it.
// The reason is the one the key reads: a key woken for automatic channels is not woken for those of another key.
func (k subscribedKey) subscribes(reason string, message *WakeupRouteMessage) bool {
	if message != nil {
		reason = message.reasonFor(k.ID, reason)
	}
	for _, s := range k.subscriptions {
		if s.Axis == SubscriptionReason {
			if s.Reason == reason {
				return true
			}
			continue
		}
		if message == nil || reason == WakeupOwner {
			continue
		}
		switch s.Axis {
		case SubscriptionAccount:
			if message.AccountID != nil && *message.AccountID == s.TargetID {
				return true
			}
		case SubscriptionSpace:
			if message.SpaceID != nil && *message.SpaceID == s.TargetID {
				return true
			}
		case SubscriptionTopic:
			if slices.Contains(message.TopicIDs, s.TargetID) || slices.Contains(message.TopicsToQualify, s.TargetID) {
				return true
			}
		}
	}
	return false
}

// wakeupShare is a planned wake-up cut to some of its messages, out of total. Whole, it is the planned one. Cut, its
// text is written from the share alone, the owner's exchange (visum#416) keeping its warning; what only the planner
// knows of the whole (reactive window, already seen) is left out.
func wakeupShare(wakeup PlannedWakeup, ids []int64, total int, facts map[int64]WakeupRouteMessage,
	tr *Translator) (PlannedWakeup, error) {
	share := wakeup
	share.MergeInto = cloneInt64Ptr(wakeup.MergeInto)
	if len(ids) == total {
		share.MessageIDs = slices.Clone(wakeup.MessageIDs)
		return share, nil
	}
	share.MessageIDs = ids

	plain, exchange := &reasonBucket{}, &groupByChannel{}
	for _, id := range ids {
		message, known := facts[id]
		if known && wakeup.Reason == WakeupIncoming && isOwnerExchange(message.WakeupMessage) {
			exchange.add(message.WakeupMessage)
			continue
		}
		plain.add(message.ChannelID, []int64{id}, message.TopicsToQualify)
	}
	share.Detail = ""
	if len(plain.ids) > 0 {
		share.Detail = wakeupDetail(wakeup.Reason, plain, tr)
	}
	if len(exchange.groups) > 0 {
		told, err := exchangeWakeup(exchange.groups, nil, tr)
		if err != nil {
			return PlannedWakeup{}, fmt.Errorf("route the wake-ups: %w", err)
		}
		if share.Detail != "" {
			share.Detail += " ; "
		}
		share.Detail += told.Detail
	}
	return share, nil
}
