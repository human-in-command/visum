// Who counts a conversation at a checkpoint (visum#928): each key woken for checkpoints claims the conversations of its
// reach, or, with no reach, those its account, space and topic subscriptions name. A key with no reach and the main
// path count what they claim and what no other key claims, so a conversation is left to nobody.
package core

// ClaimChannel is what the claims read of a conversation.
type ClaimChannel struct {
	ID        int64
	AccountID *int64
	SpaceID   *int64
	TopicIDs  []int64 // of its open messages
}

// CheckpointClaims are the conversations claimed by each key subscribed to checkpoints, by id.
func CheckpointClaims(keys []WakeupKey, subscriptions []WakeupSubscription,
	channels []ClaimChannel) map[int64]map[int64]bool {
	claims := map[int64]map[int64]bool{}
	for _, key := range subscribedKeys(WakeupRouting{Keys: keys, Subscriptions: subscriptions}) {
		if !key.subscribes(WakeupCheckpoint, nil) {
			continue
		}
		claimed := map[int64]bool{}
		for _, c := range channels {
			// no reason: the reason subscriptions name no conversation
			named := &WakeupRouteMessage{AccountID: c.AccountID, SpaceID: c.SpaceID, TopicIDs: c.TopicIDs}
			if key.Reach != nil && key.Reach.Channels[c.ID] || key.Reach == nil && key.subscribes("", named) {
				claimed[c.ID] = true
			}
		}
		claims[key.ID] = claimed
	}
	return claims
}

// CountsAtCheckpoint says whether a key with no reach, or the main path (MainWakeupKey), counts a conversation: one it
// claims, or one no other key claims.
func CountsAtCheckpoint(keyID, channel int64, claims map[int64]map[int64]bool) bool {
	if claims[keyID][channel] {
		return true
	}
	for other, claimed := range claims {
		if other != keyID && claimed[channel] {
			return false
		}
	}
	return true
}
