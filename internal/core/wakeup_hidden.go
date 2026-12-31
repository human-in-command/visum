package core

func SplitHiddenMessages(messages []WakeupMessage, hidden map[int64]bool) (shown, held []WakeupMessage) {
	for _, m := range messages {
		if hidden[m.ID] {
			held = append(held, m)
		} else {
			shown = append(shown, m)
		}
	}
	return shown, held
}
