// Each conversation is counted at a checkpoint by one key (visum#928): the main path and keys with no reach
// take what no other key claims, so none is left to nobody.
package core

type ClaimChannel struct {
	ID        int64
	AccountID *int64
	SpaceID   *int64
	TopicIDs  []int64
}

func CheckpointClaims(keys []WakeupKey, subscriptions []WakeupSubscription,
	channels []ClaimChannel) map[int64]map[int64]bool {
	claims := map[int64]map[int64]bool{}
	for _, key := range subscribedKeys(WakeupRouting{Keys: keys, Subscriptions: subscriptions}) {
		if !key.subscribes(WakeupCheckpoint, nil) {
			continue
		}
		claimed := map[int64]bool{}
		for _, c := range channels {
			named := &WakeupRouteMessage{AccountID: c.AccountID, SpaceID: c.SpaceID, TopicIDs: c.TopicIDs}
			if key.Reach != nil && key.Reach.Channels[c.ID] || key.Reach == nil && key.subscribes("", named) {
				claimed[c.ID] = true
			}
		}
		claims[key.ID] = claimed
	}
	return claims
}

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
