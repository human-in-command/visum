// Pure tests of what a key with a reach keeps of the people and accounts it does not see: the owner's rules on a
// recipient still hold, and a trial database routes through an account of the reach.
package core

import "testing"

func TestHeldByUnseenKeepsTheStricterMode(t *testing.T) {
	mandate := int64(4)
	seen := SendMode{Send: SendAuto, Mark: MarkNinja, MandateID: &mandate, CommitmentMandateID: &mandate,
		Explanation: []string{"seen"}}
	cases := []struct {
		name, whole, want string
	}{
		{"never wins", SendNever, SendNever},
		{"proposal over auto", SendProposal, SendProposal},
		{"no looser", SendAuto, SendAuto},
	}
	for _, c := range cases {
		got := HeldByUnseen(seen, SendMode{Send: c.whole, CommitmentMandateID: &mandate, Explanation: []string{"contact 9"}})
		if got.Send != c.want {
			t.Errorf("%s: send %q, want %q", c.name, got.Send, c.want)
		}
		for _, line := range got.Explanation {
			if line == "contact 9" {
				t.Errorf("%s: the answer explains a contact it does not see", c.name)
			}
		}
		if c.want != SendAuto && got.MandateID != nil {
			t.Errorf("%s: a stricter mode carries no mandate", c.name)
		}
	}
	looser := HeldByUnseen(SendMode{Send: SendNever}, SendMode{Send: SendProposal})
	if looser.Send != SendNever {
		t.Errorf("an unseen contact never loosens the mode: %q", looser.Send)
	}
	if got := HeldByUnseen(seen, SendMode{Send: SendAuto}); got.CommitmentMandateID != nil {
		t.Error("a commitment the whole set of contacts does not allow is not allowed")
	}
}

func TestTrialReachAccountIsOneOfTheReach(t *testing.T) {
	accounts := []ReachAccount{{ID: 1, SpaceID: 1, Slug: "first"}, {ID: 2, SpaceID: 2, Slug: "second"},
		{ID: 3, SpaceID: 2, Slug: "third"}}
	r := &Reach{Accounts: map[int64]bool{2: true, 3: true}}
	for asked, want := range map[string]int64{"": 2, "third": 3, "2": 2, "first": 0, "nope": 0} {
		got, found := TrialReachAccount(r, accounts, asked)
		if got.ID != want || found != (want != 0) {
			t.Errorf("asked %q: account %d found=%v, want %d", asked, got.ID, found, want)
		}
	}
}
