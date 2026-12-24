package core

import (
	"testing"
	"time"
)

// A checkpoint named before its hour is the day before's, the last that rang (visum#924).
func TestNamedCheckpointMoment(t *testing.T) {
	morning := time.Date(2026, 1, 6, 7, 0, 0, 0, time.UTC)
	for point, want := range map[string]string{"17h": "2026-01-05 17h", "7h": "2026-01-06 7h", "6h30": "2026-01-06 6h30"} {
		if got := CheckpointKey(point, NamedCheckpointMoment(point, morning, time.UTC), time.UTC); got != want {
			t.Errorf("%s at 7h: got %q, want %q", point, got, want)
		}
	}
}

func TestLaterCheckpointKey(t *testing.T) {
	for _, c := range [][3]string{
		{"2026-01-06 13h", "2026-01-05 17h", "2026-01-06 13h"},
		{"2026-01-06 8h", "2026-01-06 13h", "2026-01-06 13h"},
		{"2026-01-06 13h", "2026-01-06 8h", "2026-01-06 13h"},
		{"", "2026-01-06 8h", "2026-01-06 8h"},
	} {
		if got := LaterCheckpointKey(c[0], c[1]); got != c[2] {
			t.Errorf("%q then %q: got %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
