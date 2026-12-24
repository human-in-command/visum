package core

const WakeupClosedReason = "wakeup_closed"

var AllMessageStatuses = []string{"nouveau", "a_lire", "a_repondre", "propose", "envoye", "clos", "ignore"} //nolint:misspell // stored status values, shared with Python

var WakeupFollowUps = []string{"agi", "rien"} //nolint:misspell // stored follow-up values, shared with Python

type WakeupMessageStatus struct {
	ID     int64
	Status string
}

func SelectOpenWakeupMessages(messages []WakeupMessageStatus, wakeupIDs []int64, filterWakeupIDs bool, targetStatus string) []WakeupMessageStatus {
	var allowed map[int64]bool
	if filterWakeupIDs {
		allowed = make(map[int64]bool, len(wakeupIDs))
		for _, id := range wakeupIDs {
			allowed[id] = true
		}
	}
	seen := make(map[int64]bool, len(messages))
	out := []WakeupMessageStatus{}
	for _, m := range messages {
		if m.ID <= 0 || seen[m.ID] {
			continue
		}
		if filterWakeupIDs && !allowed[m.ID] {
			continue
		}
		seen[m.ID] = true
		if !containsString(OpenMessageStatuses, m.Status) {
			continue
		}
		if targetStatus != "" && m.Status == targetStatus {
			continue
		}
		out = append(out, m)
	}
	return out
}

func RemainingOpenWakeupCount(openCount int, targetStatus string) int {
	if targetStatus == "" || containsString(OpenMessageStatuses, targetStatus) {
		return openCount
	}
	return 0
}
