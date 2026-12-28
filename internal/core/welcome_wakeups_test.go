package core

import (
	"slices"
	"testing"
	"time"
)

func TestPartitionWelcomeWakeups(t *testing.T) {
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)

	t.Run("no old wakeups yields nil summary", func(t *testing.T) {
		items := []WelcomeWakeupCandidate{
			{ID: 1, AtUTC: "2026-10-10T08:00:00Z", AcknowledgedAt: ""},
			{ID: 2, AtUTC: "2026-10-18T12:00:01Z", AcknowledgedAt: "2026-10-18T12:00:01Z"},
			{ID: 3, AtUTC: "2026-10-15T08:00:00Z", AcknowledgedAt: "not-a-timestamp"},
		}
		kept, old := PartitionWelcomeWakeups(items, now)
		if !slices.Equal(kept, []int64{1, 2, 3}) {
			t.Fatalf("kept = %v, want [1 2 3]", kept)
		}
		if old != nil {
			t.Fatalf("old = %+v, want nil", old)
		}
	})

	t.Run("acknowledged at or beyond 48h move to summary with oldest AtUTC", func(t *testing.T) {
		items := []WelcomeWakeupCandidate{
			{ID: 1, AtUTC: "2026-10-10T08:00:00Z", AcknowledgedAt: ""},
			{ID: 2, AtUTC: "2026-10-18T12:01:00Z", AcknowledgedAt: "2026-10-18T12:01:00Z"},
			{ID: 3, AtUTC: "2026-10-18T12:00:00Z", AcknowledgedAt: "2026-10-18T12:00:00Z"},
			{ID: 4, AtUTC: "2026-10-17T08:00:00Z", AcknowledgedAt: "2026-10-17T09:00:00Z"},
			{ID: 5, AtUTC: "2026-10-15T06:30:00Z", AcknowledgedAt: "2026-10-17T10:00:00Z"},
		}
		kept, old := PartitionWelcomeWakeups(items, now)
		if !slices.Equal(kept, []int64{1, 2}) {
			t.Fatalf("kept = %v, want [1 2]", kept)
		}
		if old == nil || old.Count != 3 || old.OldestAt != "2026-10-15T06:30:00Z" {
			t.Fatalf("old = %+v, want count=3 oldest=2026-10-15T06:30:00Z", old)
		}
	})

	t.Run("zero now keeps all wakeups", func(t *testing.T) {
		items := []WelcomeWakeupCandidate{
			{ID: 1, AtUTC: "2026-10-10T08:00:00Z", AcknowledgedAt: "2026-10-10T09:00:00Z"},
		}
		kept, old := PartitionWelcomeWakeups(items, time.Time{})
		if !slices.Equal(kept, []int64{1}) || old != nil {
			t.Fatalf("zero now: kept=%v old=%+v", kept, old)
		}
	})
}
