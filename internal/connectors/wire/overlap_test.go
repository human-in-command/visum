package wire

import (
	"slices"
	"testing"
)

func TestReadFrom(t *testing.T) {
	const cursor = "2026-01-20T12:00:00Z"
	for name, c := range map[string]struct{ cursor, floor, want string }{
		"three days before":      {cursor, "2026-01-01T00:00:00Z", "2026-01-17T12:00:00Z"},
		"never before the floor": {cursor, "2026-01-19T08:00:00Z", "2026-01-19T08:00:00Z"},
		"never after the cursor": {cursor, "2026-01-25T00:00:00Z", cursor},
		"no floor yet":           {cursor, "", cursor},
		"no cursor":              {"", "2026-01-19T08:00:00Z", ""},
		"unreadable cursor":      {"yesterday", "2026-01-19T08:00:00Z", "yesterday"},
	} {
		if got := ReadFrom(c.cursor, c.floor); got != c.want {
			t.Errorf("%s: ReadFrom = %q, want %q", name, got, c.want)
		}
	}
}

func TestTrimSeenKeepsWhatWasJustRead(t *testing.T) {
	seen := []string{"a", "b", "c", "d", "e"}
	for name, c := range map[string]struct {
		read []string
		max  int
		want []string
	}{
		"under the cap":          {nil, 5, seen},
		"oldest dropped":         {nil, 2, []string{"d", "e"}},
		"read refs stay":         {[]string{"a", "b"}, 3, []string{"a", "b", "e"}},
		"a window above the cap": {[]string{"a", "b", "c"}, 2, []string{"a", "b", "c"}},
	} {
		if got := TrimSeen(seen, c.read, c.max); !slices.Equal(got, c.want) {
			t.Errorf("%s: TrimSeen = %v, want %v", name, got, c.want)
		}
	}
}

func TestRereadDue(t *testing.T) {
	const now = "2026-01-20T12:00:00Z"
	for name, c := range map[string]struct {
		last, rereadAt string
		want           bool
	}{
		"active today, never reread":      {"2026-01-20T10:00:00Z", "", true},
		"active today, read 30 min ago":   {"2026-01-20T10:00:00Z", "2026-01-20T11:30:00Z", false},
		"active today, read 90 min ago":   {"2026-01-20T10:00:00Z", "2026-01-20T10:30:00Z", true},
		"active 26 h ago, read 2 h ago":   {"2026-01-19T10:00:00Z", "2026-01-20T10:00:00Z", false},
		"active 26 h ago, read a day ago": {"2026-01-19T10:00:00Z", "2026-01-19T12:00:00Z", true},
		"quiet for over 3 days":           {"2026-01-17T11:00:00Z", "", false},
		"no message ever":                 {"", "", false},
	} {
		if got := RereadDue(now, c.last, c.rereadAt); got != c.want {
			t.Errorf("%s: RereadDue = %v", name, got)
		}
	}
	if RereadDue("", "2026-01-19T12:00:00Z", "") {
		t.Error("a pass with no clock rereads nothing")
	}
}
