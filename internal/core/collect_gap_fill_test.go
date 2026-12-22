package core

import (
	"slices"
	"testing"
)

const gapFillNow = "2026-10-20T12:00:00Z"

func gapCandidate(id int64, connector, recordedAt, from, to string) GapCandidate {
	return GapCandidate{Gap: RecordedGap{ID: id, Connector: connector, Account: "main", Channel: "c",
		From: from, To: to, Reason: GapPageLimit, RecordedAt: recordedAt}}
}

func gapFillInput(gaps ...GapCandidate) GapFillInput {
	return GapFillInput{Now: gapFillNow, Gaps: gaps,
		Read: map[string]GapReaders{"gmessages": {Chats: true}, "imap": {Folders: true}},
		Passed: map[GapSource]bool{{Connector: "gmessages", Account: "main"}: true,
			{Connector: "imap", Account: "main"}: true, {Connector: "sms_gateway", Account: "main"}: true}}
}

func TestPlanGapFillsWindow(t *testing.T) {
	const recorded = "2026-10-19T09:00:00Z"
	for _, c := range []struct {
		name     string
		gap      GapCandidate
		from, to string
		chat     bool
		assumed  bool
	}{
		{"eligible chat", gapCandidate(1, "gmessages", recorded, "2026-10-19T07:00:00Z", "2026-10-19T08:00:00Z"),
			"2026-10-19T07:00:00Z", "2026-10-19T08:00:00Z", true, false},
		{"eligible folder", gapCandidate(1, "imap", recorded, "2026-10-19T07:00:00Z", "2026-10-19T08:00:00Z"),
			"2026-10-19T07:00:00Z", "2026-10-19T08:00:00Z", false, false},
		{"unknown end is the record", gapCandidate(1, "gmessages", recorded, "2026-10-19T07:00:00Z", ""),
			"2026-10-19T07:00:00Z", recorded, true, false},
		{"unknown start is assumed", gapCandidate(1, "gmessages", recorded, "", "2026-10-19T08:00:00Z"),
			"2026-10-12T08:00:00Z", "2026-10-19T08:00:00Z", true, true},
		{"age at the limit", gapCandidate(1, "gmessages", recorded, "2026-10-06T11:00:00Z", "2026-10-06T12:00:00Z"),
			"2026-10-06T11:00:00Z", "2026-10-06T12:00:00Z", true, false},
	} {
		plan := PlanGapFills(gapFillInput(c.gap))
		if len(plan.Fills) != 1 || len(plan.LeftOut) != 0 || plan.BudgetSec != GapFillBudgetSec {
			t.Errorf("%s: plan = %+v", c.name, plan)
			continue
		}
		want := GapFill{Gap: c.gap.Gap, Chat: c.chat, From: c.from, To: c.to, AssumedStart: c.assumed}
		if plan.Fills[0] != want {
			t.Errorf("%s: fill = %+v, want %+v", c.name, plan.Fills[0], want)
		}
	}
}

func TestPlanGapFillsLeftOut(t *testing.T) {
	recent := func(connector string) GapCandidate {
		return gapCandidate(1, connector, "2026-10-19T09:00:00Z", "", "2026-10-19T08:00:00Z")
	}
	givenUp := recent("gmessages")
	givenUp.Attempts = GapFillMaxAttempts
	otherAccount := recent("gmessages")
	otherAccount.Gap.Account = "work"
	for _, c := range []struct {
		name, want string
		gap        GapCandidate
	}{
		{"too old", GapSkipTooOld, gapCandidate(1, "gmessages", "2026-10-06T11:00:00Z", "", "2026-10-06T11:59:59Z")},
		{"nothing dates it", GapSkipTooOld, gapCandidate(1, "gmessages", "", "", "")},
		{"given up", GapSkipGivenUp, givenUp},
		{"no chat reader", GapSkipNoReader, recent("sms_gateway")},
		{"no folder reader", GapSkipNoReader, recent("gmail")},
		{"unknown connector", GapSkipNoReader, recent("elsewhere")},
		{"pass failed", GapSkipAccountFailed, otherAccount},
	} {
		plan := PlanGapFills(gapFillInput(c.gap))
		if len(plan.Fills) != 0 || len(plan.LeftOut) != 1 || plan.LeftOut[0].Reason != c.want {
			t.Errorf("%s: plan = %+v, want %s", c.name, plan, c.want)
		}
	}
	filled := recent("gmessages")
	filled.Gap.FilledAt = gapFillNow
	if plan := PlanGapFills(gapFillInput(filled)); len(plan.Fills)+len(plan.LeftOut) != 0 {
		t.Errorf("a filled gap is planned: %+v", plan)
	}
}

func TestPlanGapFillsOrderLimitAndResume(t *testing.T) {
	gap := func(id int64, recordedAt string) GapCandidate {
		return gapCandidate(id, "gmessages", recordedAt, "", "2026-10-19T08:00:00Z")
	}
	resumed := gap(9, "2026-10-19T09:00:00Z")
	resumed.Cursor = "page-2"
	in := gapFillInput(gap(4, "2026-10-19T12:00:00Z"), gap(3, "2026-10-19T11:00:00Z"), resumed,
		gap(2, "2026-10-19T11:00:00Z"))
	plan := PlanGapFills(in)
	var ids []int64
	for _, fill := range plan.Fills {
		ids = append(ids, fill.Gap.ID)
	}
	if !slices.Equal(ids, []int64{9, 2, 3}) || plan.Fills[0].Cursor != "page-2" {
		t.Errorf("fills = %+v, want 9 (resumed), 2, 3", plan.Fills)
	}
	if len(plan.LeftOut) != 1 || plan.LeftOut[0].Gap.ID != 4 || plan.LeftOut[0].Reason != GapSkipBudget {
		t.Errorf("left out = %+v, want the fourth for the budget", plan.LeftOut)
	}
	if in.Gaps[0].Gap.ID != 4 {
		t.Errorf("the input is reordered: %+v", in.Gaps)
	}
}

func TestGapSkipReasonsAreStable(t *testing.T) {
	want := []string{"no_reader", "too_old", "given_up", "account_failed", "budget"}
	if !slices.Equal(gapSkipReasons, want) {
		t.Errorf("gapSkipReasons = %v, want %v", gapSkipReasons, want)
	}
}
