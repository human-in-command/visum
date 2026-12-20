// Pure wake-up closing rules (ported from `selectionner_messages_reveil_ouverts` in
// `assistant/services_etat.py`): selecting open messages of a wake-up to qualify when closing it,
// skipping terminal statuses and messages already carrying the target status unless `to_confirm`
// forces re-qualification at the store layer.

package core

// WakeupClosedReason is the `message_statut.raison` recorded when `wakeup close --messages` qualifies
// open messages (`RAISON_REVEIL_CLOS`).
const WakeupClosedReason = "wakeup_closed"

// AllMessageStatuses are every stored `message.statut` value accepted by `wakeup close --messages`.
var AllMessageStatuses = []string{"nouveau", "a_lire", "a_repondre", "propose", "envoye", "clos", "ignore"} //nolint:misspell // stored status values, shared with Python

// WakeupFollowUps are the stored `--follow-up` choices of `wakeup close` (`agi`, `rien`).
var WakeupFollowUps = []string{"agi", "rien"} //nolint:misspell // stored follow-up values, shared with Python

// WakeupMessageStatus is the minimal projection of one wake-up message needed to select open
// messages for qualification.
type WakeupMessageStatus struct {
	ID     int64
	Status string
}

// SelectOpenWakeupMessages picks the open messages of a wake-up (`selectionner_messages_reveil_ouverts`).
//
// - If `filterWakeupIDs` is true, only messages whose ID appears in `wakeupIDs` are kept.
// - Only messages whose status is in `OpenMessageStatuses` are kept (never `envoye`, `clos` or `ignore`).
// - If `targetStatus` is non-empty, messages already carrying that status are skipped.
// - Deduplicates by ID in arrival order; zero or negative IDs are ignored.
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

// RemainingOpenWakeupCount computes `messages_ouverts` after closing a wake-up: unchanged when
// `--messages` is omitted or stays within `OpenMessageStatuses`, 0 when `--messages` moves open
// messages to a terminal status.
func RemainingOpenWakeupCount(openCount int, targetStatus string) int {
	if targetStatus == "" || containsString(OpenMessageStatuses, targetStatus) {
		return openCount
	}
	return 0
}
