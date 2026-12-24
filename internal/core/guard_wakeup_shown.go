// wakeup close touches only the messages wakeup show rendered to the agent.
// A pass may link one more message to an open wake-up at any time.

package core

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

// Stays open while unshown messages remain, or the close would qualify messages a show missed.
func KeepWakeupOpen(unshown, shown int, messageStatus string) bool {
	return unshown > 0 && (messageStatus != "" || shown > 0)
}
