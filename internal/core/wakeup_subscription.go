// A key never gets a message out of its reach (#721).

package core

import (
	"fmt"
	"slices"
)

// 0 is the main path: it takes what no key takes.
const MainWakeupKey int64 = 0

const (
	SubscriptionAccount = "account"
	SubscriptionSpace   = "space"
	SubscriptionTopic   = "topic"
	SubscriptionReason  = "reason"
)

type WakeupSubscription struct {
	KeyID    int64
	Axis     string
	TargetID int64
	Reason   string
}

// Reach is resolved at this pass, not when the key subscribed; nil is unrestricted.
type WakeupKey struct {
	ID                int64
	Label             string
	Role              string
	Revoked           bool
	Reach             *Reach
	OpenWakeupID      *int64
	OpenOwnerWakeupID *int64
}

type WakeupRouteMessage struct {
	WakeupMessage
	AccountID *int64
	SpaceID   *int64
	TopicIDs  []int64
	// Keys whose automatic channel this message is another caller's (#797).
	AutoForOthers []int64
	// "" when the key's rule does not wake it (visum#961).
	OwnReasons map[int64]string
}

func (m WakeupRouteMessage) reasonFor(keyID int64, reason string) string {
	if reason == WakeupAutoChannel && slices.Contains(m.AutoForOthers, keyID) {
		return WakeupIncoming
	}
	return reason
}

// A message with no facts stays with the main path.
type WakeupRouting struct {
	Keys          []WakeupKey
	Subscriptions []WakeupSubscription
	Messages      map[int64]WakeupRouteMessage
}

// CardPrefix is the key's label, set on the owner's wake-ups only; empty otherwise.
type RoutedWakeup struct {
	KeyID      int64
	CardPrefix string
	Wakeup     PlannedWakeup
}

// A key with a reach gets no health wake-up: its text counts the whole database.
// A smaller share has its text rewritten from its own messages: it names nothing of the others.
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

type wakeupSplit struct {
	wakeup PlannedWakeup
	keys   []subscribedKey
	takes  []bool
	shares [][]int64
	rest   []int64
	total  int
}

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

func (s wakeupSplit) takenWhole() bool {
	for i, key := range s.keys {
		if s.takes[i] && key.Reach == nil {
			return true
		}
	}
	return false
}

type subscribedKey struct {
	WakeupKey
	subscriptions []WakeupSubscription
}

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

func (k subscribedKey) takes(reason string, message *WakeupRouteMessage) bool {
	if own, ruled := message.OwnReasons[k.ID]; ruled {
		if own == "" {
			return false
		}
		reason = own
	}
	return k.Reach.HoldsChannel(message.ChannelID) && k.subscribes(reason, message)
}

// The owner's wake-up goes by its reason alone: an account, space or topic does not call it.
// A key woken for automatic channels is not woken for those of another key.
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

// A cut share's text comes from its own messages only; the owner's exchange keeps its warning (visum#416).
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
