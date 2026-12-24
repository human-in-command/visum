package core

import (
	"errors"
	"strings"
	"testing"
)

// Which check weighs a given approval (#909): a key with a reach follows `[approval] verify` like any other, and only a
// verified approval gets the stricter check.
func TestApprovalControlFollowsTheSettingAndTheReach(t *testing.T) {
	tr := testTranslator(t)
	for _, c := range []struct {
		limited           bool
		verify, reference string
		want              ApprovalControl
	}{
		{false, ApprovalVerifyNone, "yes, send it", ControlDeclared},
		{true, ApprovalVerifyNone, "yes, send it", ControlDeclared},
		{true, "", "notes 4", ControlDeclared},
		{false, ApprovalVerifyNotes, "notes 4", ControlNotes},
		{true, ApprovalVerifyNotes, "notes 4", ControlScopedNotes},
		{false, ApprovalVerifyBridge, "notes 4", ControlNotes},
		{true, ApprovalVerifyBridge, "notes 4", ControlScopedNotes},
		{false, ApprovalVerifyBridge, "thread 3 msg 8", ControlBridge},
		{true, ApprovalVerifyBridge, "thread 3 msg 8", ControlScopedBridge},
	} {
		reference := c.reference
		plan, err := PlanApproval(c.verify, "bridge", &reference, tr)
		if err != nil {
			t.Fatalf("limited=%v verify=%q %q: %v", c.limited, c.verify, c.reference, err)
		}
		if got := ApprovalControlFor(c.limited, plan.Step); got != c.want {
			t.Errorf("limited=%v verify=%q %q: control %d, want %d", c.limited, c.verify, c.reference, got, c.want)
		}
	}
	// `notes` still takes no thread reference, from any key
	reference := "thread 3 msg 8"
	if _, err := PlanApproval(ApprovalVerifyNotes, "bridge", &reference, tr); err == nil {
		t.Error("verify = notes accepted a thread reference")
	}
}

func TestScopedBridgeApprovalAnswersOneRefusal(t *testing.T) {
	tr := testTranslator(t)
	const now = "2026-03-02T12:00:00Z"
	verified := func(saidAt string) ApprovalCheck {
		return ApprovalCheck{Status: ApprovalStatusVerified, SaidAt: saidAt, Quote: "secret words", Author: "7"}
	}
	if err := VerifyScopedBridgeApproval(verified("2026-03-02T11:00:00Z"), false, now, tr); err != nil {
		t.Fatalf("a recent, unused approval of the owner: %v", err)
	}
	want := ScopedApprovalRefusal(ApprovalAskBridge, tr).Error()
	var one *RefusalsError
	if !errors.As(ScopedApprovalRefusal(ApprovalAskBridge, tr), &one) || one.Refusals[0].Fix == nil || *one.Refusals[0].Fix == "" {
		t.Error("the one refusal carries its fix")
	}
	for name, err := range map[string]error{
		"another author": VerifyScopedBridgeApproval(ApprovalCheck{Status: ApprovalStatusWrongAuthor, Author: "8",
			SaidAt: "2026-03-02T11:00:00Z", Quote: "secret words"}, false, now, tr),
		"missing":    VerifyScopedBridgeApproval(ApprovalCheck{Status: ApprovalStatusNotFound}, false, now, tr),
		"old":        VerifyScopedBridgeApproval(verified("2026-03-01T11:59:59Z"), false, now, tr),
		"no instant": VerifyScopedBridgeApproval(verified(""), false, now, tr),
		"used":       VerifyScopedBridgeApproval(verified("2026-03-02T11:00:00Z"), true, now, tr),
	} {
		if err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
}

func TestOnlyAnUnlimitedGoverningCallDecidesAnothersProposal(t *testing.T) {
	sender := KeyCaller{ID: 7, Role: RoleSender}
	owner := KeyCaller{ID: 8, Role: RoleOwner}
	for _, c := range []struct {
		name    string
		creator int64
		by      KeyCaller
		limited bool
		want    bool
	}{
		{"open mode", 3, KeyCaller{}, false, true},
		{"unlimited owner", 3, owner, false, true},
		{"unlimited admin, no creator", 0, KeyCaller{ID: 9, Role: RoleAdmin}, false, true},
		{"sender, its own", 7, sender, false, true},
		{"limited sender, its own", 7, sender, true, true},
		{"sender, another's", 3, sender, false, false},
		{"limited sender, no creator", 0, sender, true, false},
		{"limited owner, another's", 3, owner, true, false},
		{"limited owner, its own", 8, owner, true, true},
	} {
		if got := MayDecideProposal(c.creator, c.by, c.limited); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAFailureOfTheBridgeIsNotToldFromARefusalUnderAReach(t *testing.T) {
	if !IsBridgeFailure(&AppError{Code: codeBridgeFailed, Reason: "no such message"}) {
		t.Error("a failed read is a bridge failure")
	}
	if IsBridgeFailure(&AppError{Code: codeConfigInvalid}) || IsBridgeFailure(nil) {
		t.Error("a configuration error is told as it stands")
	}
}

func TestTheFixOfTheOneRefusalFollowsTheSetting(t *testing.T) {
	tr := testTranslator(t)
	fix := func(step ApprovalStep) string {
		var one *RefusalsError
		if !errors.As(ScopedApprovalRefusal(step, tr), &one) || one.Refusals[0].Fix == nil {
			t.Fatalf("no fix for step %v", step)
		}
		return *one.Refusals[0].Fix
	}
	declared, notes, bridge := fix(ApprovalDeclare), fix(ApprovalCheckNotes), fix(ApprovalAskBridge)
	for name, text := range map[string]string{"declared": declared, "notes": notes, "bridge": bridge} {
		if !strings.Contains(text, "--proposal") {
			t.Errorf("%s: a decided proposal is sent with --proposal: %q", name, text)
		}
	}
	for _, word := range []string{"bridge", "recent"} {
		if strings.Contains(declared, word) {
			t.Errorf("with verify = none the fix names no %s: %q", word, declared)
		}
	}
	if strings.Contains(notes, "bridge") || !strings.Contains(bridge, "approval verify") {
		t.Errorf("notes %q, bridge %q", notes, bridge)
	}
}

func TestADecisionRefusedUnderAReachSendsToAKeyWithoutOne(t *testing.T) {
	tr := testTranslator(t)
	row := Designation{Table: OwnedProposal, ID: 4}
	for _, creator := range []RowCreator{{KeyID: 3, Label: "Alpha"}, {}} {
		limited := DecisionRefusal(row, creator, true, tr)
		if limited.Code != CodeCreatedByAnotherKey || !strings.Contains(*limited.Fix, "without a reach") {
			t.Errorf("creator %d, limited: %q", creator.KeyID, *limited.Fix)
		}
		open := DecisionRefusal(row, creator, false, tr)
		if strings.Contains(*open.Fix, "without a reach") {
			t.Errorf("creator %d, no reach: %q", creator.KeyID, *open.Fix)
		}
	}
}
