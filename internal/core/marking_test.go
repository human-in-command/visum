package core

import "testing"

const markSince = "2026-12-01T00:00:00Z"

func markCandidate(id int64) MarkCandidate {
	return MarkCandidate{MessageID: id, Connector: "demo", ChannelType: ChannelMail, State: StateToHandle,
		CollectedAt: "2026-12-02T00:00:00Z"}
}

func openGate() MarkGate { return MarkGate{Enabled: true, Since: markSince, HourlyCap: 10} }

// With the setting off, the default, nothing is ever planned.
func TestPlanMarksSettingOff(t *testing.T) {
	setting, ok := SettingByName(SettingMarking)
	if !ok || setting.Default != "false" {
		t.Fatalf("marking must be a setting that is off by default")
	}
	gate := openGate()
	gate.Enabled = false
	plan := PlanMarks(gate, []MarkCandidate{markCandidate(1)})
	if len(plan.Mark) != 0 || len(plan.Held) != 0 {
		t.Fatalf("setting off planned %+v", plan)
	}
}

func TestPlanMarksOneMarkForAMailLeftToAHuman(t *testing.T) {
	validate := markCandidate(2)
	validate.State = StateToValidate
	plan := PlanMarks(openGate(), []MarkCandidate{markCandidate(1), validate})
	if len(plan.Mark) != 2 || plan.Mark[0] != (PlannedMark{MessageID: 1, Kind: MarkFlag}) {
		t.Fatalf("plan: %+v", plan)
	}
}

func TestPlanMarksSkips(t *testing.T) {
	cases := map[string]func(*MarkCandidate){
		"marked by the owner":   func(c *MarkCandidate) { c.OwnerMarked = true },
		"set by Visum":          func(c *MarkCandidate) { c.Record = MarkSet },
		"failed, not replayed":  func(c *MarkCandidate) { c.Record = MarkFailed },
		"uncertain":             func(c *MarkCandidate) { c.Record = MarkUncertain },
		"reserved":              func(c *MarkCandidate) { c.Record = MarkReserved },
		"removed":               func(c *MarkCandidate) { c.Record = MarkRemoved },
		"collected before":      func(c *MarkCandidate) { c.CollectedAt = "2026-11-30T00:00:00Z" },
		"not a mail":            func(c *MarkCandidate) { c.ChannelType = "chat_1a1" },
		"to read":               func(c *MarkCandidate) { c.State = StateToRead },
		"handled":               func(c *MarkCandidate) { c.State = StateHandledByOwner },
		"connector cannot mark": func(c *MarkCandidate) { c.Connector = "whatsapp" },
		"unknown connector":     func(c *MarkCandidate) { c.Connector = "other" },
	}
	for name, change := range cases {
		c := markCandidate(1)
		change(&c)
		if plan := PlanMarks(openGate(), []MarkCandidate{c}); len(plan.Mark) != 0 || len(plan.Held) != 0 {
			t.Errorf("%s: planned %+v", name, plan)
		}
	}
	gate := openGate()
	gate.Since = ""
	if plan := PlanMarks(gate, []MarkCandidate{markCandidate(1)}); len(plan.Mark) != 0 {
		t.Errorf("unknown turn-on instant planned %+v", plan)
	}
}

func TestPlanMarksKillSwitchAndCapHold(t *testing.T) {
	candidates := []MarkCandidate{markCandidate(1), markCandidate(2), markCandidate(3)}
	gate := openGate()
	gate.Suspended = true
	if plan := PlanMarks(gate, candidates); len(plan.Mark) != 0 || len(plan.Held) != 3 {
		t.Errorf("kill switch: %+v", plan)
	}
	gate = openGate()
	gate.HourlyCap, gate.SentLastHour = 3, 2
	if plan := PlanMarks(gate, candidates); len(plan.Mark) != 1 || len(plan.Held) != 2 {
		t.Errorf("hourly cap: %+v", plan)
	}
}

func TestPlanUnmarkOnlyRecordedBySelf(t *testing.T) {
	for _, state := range []MarkState{MarkNone, MarkReserved, MarkOwner, MarkRemoved, MarkFailed, MarkUncertain} {
		if PlanUnmark(state) {
			t.Errorf("unmark planned for %q", state)
		}
	}
	if !PlanUnmark(MarkSet) {
		t.Error("a mark Visum set can be removed")
	}
}

func TestMarkCommandNeverReplaysAnUnsureWrite(t *testing.T) {
	for state, want := range map[MarkState]MarkCommandAnswer{MarkNone: MarkWriteNow, MarkFailed: MarkWriteNow,
		MarkOwner: MarkWriteNow, MarkRemoved: MarkWriteNow, MarkSet: MarkAlreadyDone,
		MarkReserved: MarkRefuseUnsure, MarkUncertain: MarkRefuseUnsure} {
		if got := PlanMarkCommand(state); got != want {
			t.Errorf("%q: got %d, want %d", state, got, want)
		}
	}
}

func TestMarkOutcome(t *testing.T) {
	cases := []struct {
		name    string
		failure error
		already bool
		state   MarkState
		release bool
	}{
		{"set", nil, false, MarkSet, false},
		{"owner's", nil, true, MarkOwner, false},
		{"5xx", &ConnectorError{Status: 503}, false, MarkUncertain, false},
		{"refused", &ConnectorError{Status: 400}, false, MarkFailed, false},
		{"dead sign-in", &ConnectorError{Code: CodeAuthRequired}, false, MarkFailed, true},
	}
	for _, c := range cases {
		if state, release := MarkOutcome(c.failure, c.already); state != c.state || release != c.release {
			t.Errorf("%s: got %q %v", c.name, state, release)
		}
	}
}

func TestAuthorizeMarkIsForThisMailAndActionOnly(t *testing.T) {
	tr := testTranslator(t)
	authorization, err := AuthorizeMark(4, "demo", "ref-1", tr)
	if err != nil {
		t.Fatal(err)
	}
	if err := authorization.Permit(PreflightActionMark, "ref-1", tr); err != nil {
		t.Errorf("refused its own mark: %v", err)
	}
	if authorization.Permit(PreflightActionMail, "ref-1", tr) == nil ||
		authorization.Permit(PreflightActionMark, "ref-2", tr) == nil ||
		(WriteAuthorization{}).Permit(PreflightActionMark, "ref-1", tr) == nil {
		t.Error("an authorization for another write was permitted")
	}
	if _, err := AuthorizeMark(0, "demo", "ref-1", tr); err == nil {
		t.Error("authorized without a reservation")
	}
	for _, action := range PreflightActions {
		if action == PreflightActionMark {
			t.Error("mark is not a pre-flight action")
		}
	}
}

func TestAFlagVisumSetIsNeverStoredAsTheOwners(t *testing.T) {
	for record, kept := range map[MarkState]bool{
		MarkNone: true, MarkOwner: true, MarkRemoved: true, MarkFailed: true,
		MarkSet: false, MarkReserved: false, MarkUncertain: false,
	} {
		got := OwnerMailFacts(SourceMailFacts{Flagged: true, Kind: "k"}, record)
		if got.Flagged != kept || got.Kind != "k" {
			t.Errorf("%q: %+v", record, got)
		}
		if OwnerMailFacts(SourceMailFacts{}, record).Flagged {
			t.Errorf("%q: a flag appeared", record)
		}
	}
}
