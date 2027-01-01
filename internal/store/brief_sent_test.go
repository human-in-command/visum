package store

import (
	"strings"
	"testing"
	"time"
)

func TestSentTodayFollowsTheDayOfTheConfiguredZone(t *testing.T) {
	zone := time.FixedZone("UTC+1", 3600)
	start, end, err := localDayBounds(time.Date(2026, 1, 15, 8, 0, 0, 0, time.UTC), zone)
	if err != nil {
		t.Fatal(err)
	}
	yesterday, today := "2026-01-14T22:59:00Z", "2026-01-14T23:00:00Z"
	if yesterday >= start || today < start || today >= end {
		t.Errorf("day bounds %s to %s", start, end)
	}
}

func TestSentTodayCountsOnlyWhatLeft(t *testing.T) {
	for _, want := range []string{"e.simule=0", "(e.http IS NULL AND e.ref_message IS NOT NULL) OR e.http<300"} {
		if !strings.Contains(briefSentSQL(), want) {
			t.Errorf("sent today misses %q", want)
		}
	}
}
