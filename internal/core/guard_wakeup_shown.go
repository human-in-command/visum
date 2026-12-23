// What `wakeup close` may touch: only the messages `wakeup show` rendered to the agent that closes. A pass may link
// one more message to an open wake-up at any time, also while `show` is reading it.

package core

// SplitShownWakeupMessages separates the open messages of a wake-up into those shown and the others.
func SplitShownWakeupMessages(open []WakeupMessageStatus, shown map[int64]bool) (seen, unseen []WakeupMessageStatus) {
	for _, m := range open {
		if shown[m.ID] {
			seen = append(seen, m)
		} else {
			unseen = append(unseen, m)
		}
	}
	return seen, unseen
}

// KeepWakeupOpen says whether a close leaves the wake-up open: it still holds messages not shown, and the close would
// qualify messages or follows a show that missed them.
func KeepWakeupOpen(unshown, shown int, messageStatus string) bool {
	return unshown > 0 && (messageStatus != "" || shown > 0)
}
