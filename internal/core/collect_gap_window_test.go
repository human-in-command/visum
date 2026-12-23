package core

import (
	"slices"
	"testing"
)

func TestPlanGapFillsWidensARenumberedWindowOnly(t *testing.T) {
	const from, to = "2026-10-19T10:00:00Z", "2026-10-19T11:00:00Z"
	cases := []struct{ reason, wantFrom, wantTo string }{
		{GapUIDValidityReset, "2026-10-19T09:00:00Z", "2026-10-19T12:00:00Z"},
		{GapUnreadableMessage, from, to},
	}
	for _, c := range cases {
		candidate := gapCandidate(1, "imap", "2026-10-19T11:00:00Z", from, to)
		candidate.Gap.Reason = c.reason
		plan := PlanGapFills(gapFillInput(candidate))
		if len(plan.Fills) != 1 || plan.Fills[0].From != c.wantFrom || plan.Fills[0].To != c.wantTo {
			t.Errorf("%s: fills = %+v, want %s .. %s", c.reason, plan.Fills, c.wantFrom, c.wantTo)
		}
	}
}

func TestSetAsideGapsOfAFill(t *testing.T) {
	const from, to = "2026-03-02T09:00:00Z", "2026-03-02T12:00:00Z"
	dated := CollectionGap{Channel: "INBOX", From: "2026-03-02T10:00:00Z", To: "2026-03-02T10:00:00Z",
		Reason: GapUnreadableMessage}
	undated := CollectionGap{Channel: "INBOX", Reason: GapUnreadableMessage}
	fill := GapFill{Gap: RecordedGap{Reason: GapUIDValidityReset}, From: from, To: to}

	got := SetAsideGaps(fill, []CollectionGap{dated, undated})
	want := []CollectionGap{dated, {Channel: "INBOX", From: from, To: to, Reason: GapUnreadableMessage}}
	if !slices.Equal(got, want) {
		t.Errorf("gaps left = %+v, want %+v", got, want)
	}
	// the gap of one unreadable mail never leaves another in its place: it fails, and is given up in the end
	fill.Gap.Reason = GapUnreadableMessage
	if got := SetAsideGaps(fill, []CollectionGap{dated}); len(got) != 0 {
		t.Errorf("an unreadable_message fill left %+v", got)
	}
}

func TestAFillThatReadNothingSaysSo(t *testing.T) {
	folder := GapFill{}
	if got := GapFillReservation(folder, 0, 0); got != GapFillNothingRead {
		t.Errorf("nothing read = %q", got)
	}
	for name, got := range map[string]string{
		"one mail read":      GapFillReservation(folder, 1, 0),
		"one mail set aside": GapFillReservation(folder, 0, 1),
		"a resumed fill":     GapFillReservation(GapFill{Cursor: "2026-03-02T10:00:00Z"}, 0, 0),
		"a chat":             GapFillReservation(GapFill{Chat: true}, 0, 0),
	} {
		if got != "" {
			t.Errorf("%s = %q, want no reservation", name, got)
		}
	}
}
