package core

import (
	"slices"
	"testing"
)

// The state of the seal × each write × the owner's approval, a mandate, or neither (#914).
func TestSealedWrites(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	writes := map[string]bool{"new message": true, "new mail": true, "reply": false, "forward": false,
		"reaction": false, "calendar": false}
	for name, newText := range writes {
		for seal, want := range map[TargetSeal]bool{SealNone: false, SealReading: !newText, SealFull: true} {
			if got := len(SealedWriteRefusals(seal, newText, tr)) > 0; got != want {
				t.Errorf("%s under seal %d: refused %v, want %v", name, seal, got, want)
			}
		}
	}
}

func TestSealedSendNeedsTheOwnersApproval(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	validated := ProposalDecision{Present: true, State: "validee"} //nolint:misspell // stored states shared with Python
	approval := ApprovalEvidence{Present: true, CheckStatus: ApprovalStatusVerified}
	mandate := int64(1)
	for name, c := range map[string]struct {
		proposal ProposalDecision
		approval ApprovalEvidence
		mandate  *int64
		leaves   bool
	}{
		"approval":          {proposal: validated, approval: approval, leaves: true},
		"mandate":           {mandate: &mandate},
		"neither":           {},
		"mandate, approval": {proposal: validated, approval: approval, mandate: &mandate, leaves: true},
	} {
		mode := SealedSendMode(SendMode{Send: SendAuto, MandateID: c.mandate}, SealReading)
		refusals := EvaluateSend(SendRequest{Mode: mode, Proposal: c.proposal, Approval: c.approval,
			TargetKind: TargetChat}, tr)
		missing := slices.ContainsFunc(refusals, func(r Refusal) bool { return r.Code == CodeProposalMissing })
		if missing == c.leaves {
			t.Errorf("%s: refusals %v, want leaves=%v", name, refusals, c.leaves)
		}
	}
}

func TestSealedSendModeLeavesTheOthers(t *testing.T) {
	for _, send := range []string{SendNever, SendProposal} {
		if got := SealedSendMode(SendMode{Send: send}, SealReading); got.Send != send {
			t.Errorf("%s became %s", send, got.Send)
		}
	}
	if got := SealedSendMode(SendMode{Send: SendAuto}, SealNone); got.Send != SendAuto {
		t.Errorf("auto without a seal became %s", got.Send)
	}
}
