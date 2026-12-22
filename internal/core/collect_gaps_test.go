package core

import (
	"strings"
	"testing"
)

func TestCompleteGap(t *testing.T) {
	for _, c := range []struct {
		name string
		gap  CollectionGap
		want CollectionGap
		ok   bool
	}{
		{"known bounds kept", CollectionGap{Channel: "gm:1", From: "2026-10-16T08:00:00Z", To: "2026-10-16T09:00:00Z", Reason: GapPageLimit},
			CollectionGap{Channel: "gm:1", From: "2026-10-16T08:00:00Z", To: "2026-10-16T09:00:00Z", Reason: GapPageLimit}, true},
		{"unknown bounds completed", CollectionGap{Channel: " INBOX ", Reason: GapUIDValidityReset},
			CollectionGap{Channel: "INBOX", From: "2026-10-16T07:55:00Z", To: "2026-10-16T08:00:00Z", Reason: GapUIDValidityReset}, true},
		{"reversed bounds put in order", CollectionGap{Channel: "gm:1", From: "2026-10-16T09:00:00Z", To: "2026-10-16T08:30:00Z", Reason: GapPageLimit},
			CollectionGap{Channel: "gm:1", From: "2026-10-16T08:30:00Z", To: "2026-10-16T09:00:00Z", Reason: GapPageLimit}, true},
		{"unknown start before a cut older than the last pass", CollectionGap{Channel: "wa:1", To: "2026-10-16T06:00:00Z", Reason: GapPageLimit},
			CollectionGap{Channel: "wa:1", To: "2026-10-16T06:00:00Z", Reason: GapPageLimit}, true},
		{"no channel refused", CollectionGap{Reason: GapPageLimit}, CollectionGap{}, false},
		{"unknown reason refused", CollectionGap{Channel: "gm:1", Reason: "lost"}, CollectionGap{}, false},
	} {
		got, ok := CompleteGap(c.gap, "2026-10-16T07:55:00Z", "2026-10-16T08:00:00Z")
		if ok != c.ok || got != c.want {
			t.Errorf("%s: CompleteGap = %+v, %v; want %+v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
	if w := InvalidGapWarning(CollectionGap{Channel: "gm:1", Reason: "lost"}); !strings.Contains(w, "gm:1") || !strings.Contains(w, "lost") {
		t.Errorf("InvalidGapWarning = %q", w)
	}
}

func TestGapWindowIsLocal(t *testing.T) {
	gap := RecordedGap{From: "2026-10-16T08:00:00Z", To: ""}
	if got := GapWindow(gap, parisZone(t)); got != "2026-10-16T10:00+02:00 → ?" {
		t.Errorf("GapWindow = %q", got)
	}
}

func gapsFixture(n int) []RecordedGap {
	gaps := make([]RecordedGap, n)
	for i := range gaps {
		gaps[i] = RecordedGap{ID: int64(i + 1), Connector: "gmessages", Account: "phone", Channel: "gm:" + string(rune('a'+i)),
			From: "2026-10-16T08:00:00Z", To: "2026-10-16T09:00:00Z", Reason: GapPageLimit}
	}
	return gaps
}

func TestHealthWakeupTellsEachNewGap(t *testing.T) {
	tr := mustTranslator(t, "en")
	state := WakeupState{Now: wakeAt(0), Zone: parisZone(t), Health: CollectionHealth{
		Account: "phone", Connector: "gmessages", Gaps: gapsFixture(2)}}
	wakeup, told, err := healthPlan(state, tr)
	if err != nil || wakeup == nil {
		t.Fatalf("healthPlan = %+v, %v", wakeup, err)
	}
	for _, want := range []string{"account phone, connector gmessages", "gm:a", "gm:b", "2026-10-16T10:00+02:00 → 2026-10-16T11:00+02:00",
		GapPageLimit, "collection state"} {
		if !strings.Contains(wakeup.Detail, want) {
			t.Errorf("detail %q misses %q", wakeup.Detail, want)
		}
	}
	if told.alerted || len(told.gaps) != 2 || told.gaps[0] != 1 || told.gaps[1] != 2 {
		t.Errorf("told = %+v, want the two gaps and no alert of the day", told)
	}
}

func TestHealthWakeupGapIgnoresTheAlertOfTheDay(t *testing.T) {
	tr := mustTranslator(t, "en")
	state := WakeupState{Now: wakeAt(0), Zone: parisZone(t), Health: CollectionHealth{
		TokenInvalid: true, LastAlertAt: wakeAt(-600), Gaps: gapsFixture(1)}}
	wakeup, told, err := healthPlan(state, tr)
	if err != nil || wakeup == nil {
		t.Fatalf("healthPlan = %+v, %v", wakeup, err)
	}
	if strings.Contains(wakeup.Detail, "invalid token") || told.alerted {
		t.Errorf("the token already told today is told again: %q", wakeup.Detail)
	}
	if len(told.gaps) != 1 {
		t.Errorf("the gap is not told: %+v", told)
	}
}

func TestHealthWakeupGapsWaitForTheWindow(t *testing.T) {
	tr := mustTranslator(t, "en")
	state := WakeupState{Now: wakeAt(0), Zone: parisZone(t), OutsideHours: true, Health: CollectionHealth{Gaps: gapsFixture(1)}}
	if wakeup, told, err := healthPlan(state, tr); err != nil || wakeup != nil || len(told.gaps) != 0 {
		t.Errorf("a gap is told outside hours: %+v, %+v, %v", wakeup, told, err)
	}
	state.Health.ConsecutiveFailures = 3
	wakeup, told, err := healthPlan(state, tr)
	if err != nil || wakeup == nil || len(told.gaps) != 0 || !told.alerted {
		t.Errorf("a dead collection outside hours: %+v, %+v, %v", wakeup, told, err)
	}
}

func TestHealthWakeupCapsTheGapsTold(t *testing.T) {
	tr := mustTranslator(t, "en")
	state := WakeupState{Now: wakeAt(0), Zone: parisZone(t), Health: CollectionHealth{Gaps: gapsFixture(GapToldLimit + 2)}}
	wakeup, told, err := healthPlan(state, tr)
	if err != nil || wakeup == nil {
		t.Fatalf("healthPlan = %+v, %v", wakeup, err)
	}
	if !strings.Contains(wakeup.Detail, "and 2 more gaps") || strings.Contains(wakeup.Detail, "gm:f") {
		t.Errorf("detail %q does not cap the gaps", wakeup.Detail)
	}
	if len(told.gaps) != GapToldLimit+2 {
		t.Errorf("every gap counted is marked told: %d", len(told.gaps))
	}
}

func TestPlanWakeupsCarriesTheGapsTold(t *testing.T) {
	tr := mustTranslator(t, "en")
	plan, err := PlanWakeups(WakeupState{Now: wakeAt(0), Zone: parisZone(t), Health: CollectionHealth{Gaps: gapsFixture(1)}}, tr)
	if err != nil || len(plan.GapsTold) != 1 || plan.HealthAlerted {
		t.Errorf("PlanWakeups = %+v, %v", plan, err)
	}
}

func TestPassFailureText(t *testing.T) {
	for _, c := range []struct {
		code   string
		status int
		want   string
	}{
		{CodeAuthRequired, 401, "auth_required (auth, exit 7, HTTP 401)"},
		{CodeExternal, 0, "external (external, exit 4)"},
		{"auth_requise", 0, "auth_required (auth, exit 7)"},
		{"no_such_code", 0, "external (external, exit 4)"},
	} {
		if got := PassFailureText(c.code, c.status); got != c.want {
			t.Errorf("PassFailureText(%q, %d) = %q, want %q", c.code, c.status, got, c.want)
		}
	}
	if GapWarningMark("gmessages", []int64{3, 4}) != "gmessages : gap 3,4" {
		t.Errorf("GapWarningMark = %q", GapWarningMark("gmessages", []int64{3, 4}))
	}
}
