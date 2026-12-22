package wire

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestPageCut(t *testing.T) {
	const from, newer, older = "2026-01-15T07:00:00Z", "2026-01-15T09:00:00Z", "2026-01-15T08:00:00Z"
	for _, c := range []struct {
		name, from, floor string
		answered          []string
		to, warning       string
	}{
		{"newest first", from, from, []string{newer, older}, older, "older messages were cut after the page limit"},
		{"unknown start", "", "", []string{newer, older}, older, "older messages were cut after the page limit"},
		{"oldest first", from, from, []string{older, newer}, "", "backlog longer than the page limit, the next pass reads on"},
		{"reached the cursor", older, older, []string{newer, older}, "", ""},
		{"nothing read", from, from, nil, "", ""},
	} {
		gap, warning := PageCut("chat", c.from, c.floor, c.answered)
		var want core.CollectionGap
		if c.to != "" {
			want = core.CollectionGap{Channel: "chat", From: c.from, To: c.to, Reason: core.GapPageLimit}
		}
		var got core.CollectionGap
		if gap != nil {
			got = *gap
		}
		if got != want || warning != c.warning {
			t.Errorf("%s: PageCut = %+v, %q; want %+v, %q", c.name, got, warning, want, c.warning)
		}
	}
}
