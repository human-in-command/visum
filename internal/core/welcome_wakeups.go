package core

import "time"

const OldWakeupAge = 48 * time.Hour

type WelcomeWakeupCandidate struct {
	ID             int64
	AtUTC          string
	AcknowledgedAt string
}

type OldWakeupsSummary struct {
	Count    int
	OldestAt string
}

func PartitionWelcomeWakeups(items []WelcomeWakeupCandidate, now time.Time) (kept []int64, old *OldWakeupsSummary) {
	kept = make([]int64, 0, len(items))
	var count int
	var oldest time.Time
	var oldestRaw string
	var hasOldestTime bool
	for _, item := range items {
		if isOldAcknowledgedWakeup(item.AcknowledgedAt, now) {
			count++
			if item.AtUTC != "" {
				if at, err := ParseUTC(item.AtUTC); err == nil {
					if !hasOldestTime || at.Before(oldest) {
						oldest = at
						oldestRaw = item.AtUTC
						hasOldestTime = true
					}
				} else if oldestRaw == "" {
					oldestRaw = item.AtUTC
				}
			}
			continue
		}
		kept = append(kept, item.ID)
	}
	if count == 0 {
		return kept, nil
	}
	return kept, &OldWakeupsSummary{Count: count, OldestAt: oldestRaw}
}

func isOldAcknowledgedWakeup(acknowledgedAt string, now time.Time) bool {
	if acknowledgedAt == "" || now.IsZero() {
		return false
	}
	ack, err := ParseUTC(acknowledgedAt)
	if err != nil {
		return false
	}
	return now.UTC().Sub(ack) >= OldWakeupAge
}
