package imap

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestWindowSetsAsideOnlyAMailOfTheWindow(t *testing.T) {
	from := mustUTC(t, "2026-01-02T00:00:00Z")
	to := mustUTC(t, "2026-01-03T12:00:00Z")

	gap, within := unreadableInWindow("INBOX", "02-Jan-2026 11:00:00 +0100", from, to)
	want := core.CollectionGap{Channel: "INBOX", From: "2026-01-02T10:00:00Z", To: "2026-01-02T10:00:00Z",
		Reason: core.GapUnreadableMessage}
	if !within || gap != want {
		t.Errorf("a mail of the window = %+v, %v", gap, within)
	}
	// the day-granular search returns mails around the window: a refused one there is not this gap's
	if _, within := unreadableInWindow("INBOX", "01-Jan-2026 11:00:00 +0000", from, to); within {
		t.Error("a mail before the window must be left out")
	}
	// no date: it is not proven outside, and the store gives its gap the window of the fill
	gap, within = unreadableInWindow("INBOX", "", from, to)
	if !within || gap.From != "" || gap.To != "" {
		t.Errorf("an undated mail = %+v, %v", gap, within)
	}
}
