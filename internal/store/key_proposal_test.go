// What `proposal show` gives a key of the mandates of another (#797). Pure: the card is given, no database is opened.

package store

import "testing"

func TestAProposalCardHidesUnseenMandates(t *testing.T) {
	id := func(n int64) *int64 { return &n }
	reason := "automatic send covered by mandate #11"
	card := ProposalShowResult{
		Proposal: ProposalProfile{RuleID: id(21), JudgmentReason: &reason},
		Sends: []ProposalSend{
			{MandateID: id(11), RuleID: id(21)},
			{MandateID: id(10), RuleID: id(20)},
			{RuleID: id(1)},
		},
	}
	cutProposalMandates(&card, func(n int64) bool { return n == 10 }, map[int64]int64{20: 10, 21: 11})
	if card.Proposal.RuleID != nil || *card.Proposal.JudgmentReason != "automatic send covered by mandate" {
		t.Errorf("proposal: got %v %q", card.Proposal.RuleID, *card.Proposal.JudgmentReason)
	}
	if card.Sends[0].MandateID != nil || card.Sends[0].RuleID != nil {
		t.Errorf("unseen send: got %+v", card.Sends[0])
	}
	if *card.Sends[1].MandateID != 10 || *card.Sends[1].RuleID != 20 || *card.Sends[2].RuleID != 1 {
		t.Errorf("seen sends: got %+v", card.Sends[1:])
	}
}
