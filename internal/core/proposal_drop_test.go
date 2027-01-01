package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestDedupeProposalIDsPreservesFirstSeenOrder(t *testing.T) {
	cases := []struct {
		name string
		in   []int64
		want []int64
	}{
		{"empty", nil, []int64{}},
		{"single", []int64{4}, []int64{4}},
		{"distinct", []int64{4, 1, 7}, []int64{4, 1, 7}},
		{"duplicates preserve first occurrence", []int64{4, 1, 4, 2, 1, 4}, []int64{4, 1, 2}},
	}
	for _, c := range cases {
		got := DedupeProposalIDs(c.in)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: DedupeProposalIDs(%v) = %v, want %v", c.name, c.in, got, c.want)
		}
	}
}

func TestResolveDropMessageStatus(t *testing.T) {
	if got := ResolveDropMessageStatus(""); got != MessageStatusToReply {
		t.Errorf("empty choice must default to %q, got %q", MessageStatusToReply, got)
	}
	if got := ResolveDropMessageStatus(MessageStatusClosed); got != MessageStatusClosed {
		t.Errorf("closed choice: got %q, want %q", got, MessageStatusClosed)
	}
	if got := ResolveDropMessageStatus(MessageStatusToReply); got != MessageStatusToReply {
		t.Errorf("to_reply choice: got %q, want %q", got, MessageStatusToReply)
	}
}

func TestProposalDroppedSettlementReason(t *testing.T) {
	if got := SettlementReason(ReasonProposalDropped, 42); got != "proposal_dropped #42" {
		t.Errorf("got %q, want %q", got, "proposal_dropped #42")
	}
}

func TestDroppedProposalIDReadsTheExactCodeOnly(t *testing.T) {
	if id, ok := DroppedProposalID("proposal_dropped #42"); !ok || id != 42 {
		t.Errorf("exact code = %d, %v", id, ok)
	}
	for _, other := range []string{"", "proposal_dropped", "proposal_dropped #", "proposal_dropped #5: words",
		"proposal_dropped #5\n", " proposal_dropped #5", "proposal_refused #5", "proposal #5",
		"my note: proposal_dropped #5", "proposal_dropped #99999999999999999999"} {
		if id, ok := DroppedProposalID(other); ok {
			t.Errorf("%q is read as the drop of #%d", other, id)
		}
	}
}

func TestProposalDroppable(t *testing.T) {
	for _, c := range []struct {
		name, state, answer string
		want                bool
	}{
		{"open draft", ProposalStateOpen, "", true},
		{"yes as is, not sent", ProposalStateDecided, AnswerValidatedAsIs, true},
		{"yes corrected, not sent", ProposalStateDecided, AnswerCorrected, true},
		{"refused: taking it back would widen what may leave", ProposalStateDecided, AnswerRefused, false},
		{"no follow up", ProposalStateDecided, AnswerNoFollowUp, false},
		{"sent", ProposalStateSent, AnswerValidatedAsIs, false},
		{"already dropped", ProposalStateDropped, AnswerValidatedAsIs, false},
	} {
		if got := ProposalDroppable(c.state, proposalActionPropose, c.answer); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if ProposalDroppable(ProposalStateDecided, "rien", AnswerValidatedAsIs) {
		t.Error("an entry never asked to the owner has no yes to take back")
	}
}

func TestProposalAlreadyDecidedNamesTheWayBack(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		mayDrop bool
		want    string
	}{{true, "`visum proposal drop 7`"}, {false, "this key cannot"}} {
		var failure *AppError
		got := ProposalAlreadyDecided(7, ProposalStateDecided, proposalActionPropose, c.mayDrop, tr)
		if !errors.As(got, &failure) || !strings.Contains(failure.Fix, c.want) {
			t.Errorf("may drop %v: %v", c.mayDrop, got)
		}
	}
}
