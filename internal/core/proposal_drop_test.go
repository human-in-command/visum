package core

import (
	"slices"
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
