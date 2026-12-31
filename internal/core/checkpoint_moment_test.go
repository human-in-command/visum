package core

import (
	"testing"
	"time"
)

func TestNamedCheckpointMoment(t *testing.T) {
	morning := time.Date(2026, 1, 6, 7, 0, 0, 0, time.UTC)
	for point, want := range map[string]string{"17h": "2026-01-05 17h", "7h": "2026-01-06 7h", "6h30": "2026-01-06 6h30"} {
		if got := CheckpointKey(point, NamedCheckpointMoment(point, morning, time.UTC), time.UTC); got != want {
			t.Errorf("%s at 7h: got %q, want %q", point, got, want)
		}
	}
}

func TestClosingAtNightLeavesTheComingCheckpointOpen(t *testing.T) {
	week := &ScheduleTable{Default: DefaultSchedule()}
	paris := paris(t)
	for _, c := range []struct{ now, point, want string }{
		{"2026-01-05T23:25:00Z", "current", "2026-01-05 17h"},
		{"2026-01-05T23:25:00Z", "08:00", "2026-01-05 8h"},
		{"2026-01-06T07:00:00Z", "current", "2026-01-06 8h"},
		{"2026-01-06T06:00:00Z", "17h", "2026-01-05 17h"},
		{"2026-01-03T13:00:00Z", "current", "2026-01-03 13h"},
		{"2026-01-04T23:25:00Z", "current", "2026-01-04 17h"},
		{"2026-03-29T22:25:00Z", "current", "2026-03-29 17h"},
		{"2026-10-25T23:25:00Z", "current", "2026-10-25 17h"},
	} {
		now, err := ParseUTC(c.now)
		if err != nil {
			t.Fatal(err)
		}
		point, ok := ResolveCheckpointArg(week, c.point, now, paris)
		if got := CheckpointKey(point, NamedCheckpointMoment(point, now, paris), paris); !ok || got != c.want {
			t.Errorf("%s at %s: got %q, want %q", c.point, c.now, got, c.want)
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

func TestCheckpointKeyCovered(t *testing.T) {
	cases := []struct {
		name      string
		closed    string
		candidate string
		want      bool
	}{
		{"empty closed", "", "2026-01-06 8h", false},
		{"both empty", "", "", false},
		{"identical", "2026-01-06 13h", "2026-01-06 13h", true},
		{"same time mixed format", "2026-01-06 8h", "2026-01-06 08:00", true},
		{"same time reverse format", "2026-01-06 08:00", "2026-01-06 8h", true},
		{"earlier same day", "2026-01-06 13h", "2026-01-06 8h", true},
		{"earlier previous day", "2026-01-06 8h", "2026-01-05 17h", true},
		{"later same day", "2026-01-06 8h", "2026-01-06 13h", false},
		{"later next day", "2026-01-05 17h", "2026-01-06 8h", false},
		{"unreadable closed", "junk", "2026-01-06 8h", false},
		{"unreadable candidate", "2026-01-06 13h", "junk", false},
		{"missing day", " 13h", "2026-01-06 8h", false},
	}
	for _, c := range cases {
		if got := CheckpointKeyCovered(c.closed, c.candidate); got != c.want {
			t.Errorf("%s (%q vs %q): got %v, want %v", c.name, c.closed, c.candidate, got, c.want)
		}
	}
}
