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

func TestDroppedDraftReasonKeepsItsWordsOutOfEveryCode(t *testing.T) {
	words := "settled by phone: covered_by_reply #9, burst_of_send #3\ncase_closed #2, proposal #7, seen_per_owner"
	reason := Settlement{Code: ReasonProposalDropped, Words: words}.Reason(5)
	if reason != "proposal_dropped #5: "+words {
		t.Fatalf("composed reason = %q", reason)
	}
	id, coded, ok := DroppedReasonWords(reason)
	if !ok || id != 5 || coded != "proposal_dropped #5" {
		t.Errorf("read back = %d, %q, %v", id, coded, ok)
	}
	for name, read := range map[string]func(string) (int64, bool){"covered": CoveringIDFromReason,
		"case": CaseIDFromReason, "burst": BurstSendIDFromReason, "proposal": ProposalIDFromReason} {
		if got, found := read(reason); found {
			t.Errorf("%s: the words are read as a code (#%d)", name, got)
		}
	}
	if bare := (Settlement{Code: ReasonProposalDropped}).Reason(5); bare != "proposal_dropped #5" {
		t.Errorf("without words = %q", bare)
	}
	for _, other := range []string{"proposal_dropped #5", "proposal_refused #5", "my note: proposal_dropped #5: x"} {
		if _, _, ok := DroppedReasonWords(other); ok {
			t.Errorf("%q holds no dropped draft words", other)
		}
	}
}
