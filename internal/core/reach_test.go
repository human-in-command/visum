package core

import (
	"reflect"
	"testing"
)

func reachID(v int64) *int64 { return &v }

// reachFixture: space 1 holds accounts 10 and 11, space 2 holds account 20. Conversations: 100 on account 10,
// 101 on account 11, 200 on account 20, 300 with no account in space 1, 301 with no account in space 2, 302 with
// neither. Events: 1 on conversation 100, 2 on account 20 without a conversation, 3 in space 1 with neither, 4 with
// nothing at all.
func reachFixture() ([]ReachAccount, []ReachChannel, []ReachEvent) {
	accounts := []ReachAccount{
		{ID: 10, SpaceID: 1, Slug: "work-mail", Identifier: "me@work.example"},
		{ID: 11, SpaceID: 1, Slug: "work-chat"},
		{ID: 20, SpaceID: 2, Slug: "home-mail", Identifier: "me@home.example"},
	}
	channels := []ReachChannel{
		{ID: 100, AccountID: reachID(10), SpaceID: reachID(1)},
		{ID: 101, AccountID: reachID(11), SpaceID: reachID(1)},
		{ID: 200, AccountID: reachID(20), SpaceID: reachID(2)},
		{ID: 300, SpaceID: reachID(1)},
		{ID: 301, SpaceID: reachID(2)},
		{ID: 302},
	}
	events := []ReachEvent{
		{ID: 1, ChannelID: reachID(100), AccountID: reachID(20), SpaceID: reachID(2)},
		{ID: 2, AccountID: reachID(20)},
		{ID: 3, SpaceID: reachID(1)},
		{ID: 4},
	}
	return accounts, channels, events
}

func TestResolveReachWithoutEntryIsUnrestricted(t *testing.T) {
	accounts, channels, events := reachFixture()
	r := ResolveReach(nil, accounts, channels, events)
	if r != nil {
		t.Fatalf("no entry must answer nil, got %+v", r)
	}
	if !r.HoldsChannel(999) || !r.HoldsEvent(nil, nil, nil) || !r.HoldsAccountSlug("anything") || !r.HoldsSource(nil) {
		t.Error("a nil reach holds everything")
	}
	targets := []ConnectionTarget{{Provider: "demo"}}
	if got := r.SourceTargetsInReach(targets); len(got) != 1 {
		t.Errorf("a nil reach keeps every target: %v", got)
	}
}

func TestResolveReachOfASpace(t *testing.T) {
	accounts, channels, events := reachFixture()
	r := ResolveReach([]ReachEntry{{SpaceID: 1}}, accounts, channels, events)
	if got := SortedIDs(r.Accounts); !reflect.DeepEqual(got, []int64{10, 11}) {
		t.Errorf("a space brings every account it holds: %v", got)
	}
	if got := SortedIDs(r.Spaces); !reflect.DeepEqual(got, []int64{1}) {
		t.Errorf("spaces: %v", got)
	}
	if got := SortedIDs(r.Channels); !reflect.DeepEqual(got, []int64{100, 101, 300}) {
		t.Errorf("conversations of space 1: %v", got)
	}
	if got := SortedIDs(r.Events); !reflect.DeepEqual(got, []int64{1, 3}) {
		t.Errorf("events of space 1 (by conversation first, then space): %v", got)
	}
	if !r.HoldsAccountSlug("work-chat") || r.HoldsAccountSlug("home-mail") {
		t.Errorf("account slugs: %v", r.AccountSlugs)
	}
}

func TestResolveReachOfAnAccount(t *testing.T) {
	accounts, channels, events := reachFixture()
	r := ResolveReach([]ReachEntry{{AccountID: 20}}, accounts, channels, events)
	if got := SortedIDs(r.Accounts); !reflect.DeepEqual(got, []int64{20}) {
		t.Errorf("accounts: %v", got)
	}
	if got := SortedIDs(r.Spaces); !reflect.DeepEqual(got, []int64{2}) {
		t.Errorf("an account makes its space visible: %v", got)
	}
	// 301 has no account and sits in space 2: the space is visible, not named, so the conversation stays out
	if got := SortedIDs(r.Channels); !reflect.DeepEqual(got, []int64{200}) {
		t.Errorf("conversations of account 20: %v", got)
	}
	// event 1 names account 20 but hangs from conversation 100, which is out of reach: the conversation decides
	if got := SortedIDs(r.Events); !reflect.DeepEqual(got, []int64{2}) {
		t.Errorf("events of account 20: %v", got)
	}
}

func TestResolveReachJoinsAnAccountAddedLaterToASpace(t *testing.T) {
	accounts, channels, events := reachFixture()
	entries := []ReachEntry{{SpaceID: 2}}
	before := ResolveReach(entries, accounts, channels, events)
	accounts = append(accounts, ReachAccount{ID: 21, SpaceID: 2, Slug: "home-chat"})
	channels = append(channels, ReachChannel{ID: 210, AccountID: reachID(21), SpaceID: reachID(2)})
	after := ResolveReach(entries, accounts, channels, events)
	if before.HoldsChannel(210) || !after.HoldsChannel(210) || !after.HoldsAccountSlug("home-chat") {
		t.Error("an account added to a space in reach joins the reach at the next resolution")
	}
	if !after.HoldsChannel(301) {
		t.Error("a conversation with no account in a named space is in reach")
	}
	if after.HoldsChannel(302) || after.HoldsEvent(nil, nil, nil) {
		t.Error("a conversation or event with neither account nor space is out of every reach")
	}
}

func TestReachHoldsSourceOnlyThroughANamedAccount(t *testing.T) {
	accounts, channels, events := reachFixture()
	r := ResolveReach([]ReachEntry{{AccountID: 10}}, accounts, channels, events)
	work := &Compte{Slug: "work-mail"}
	home := &Compte{Slug: "home-mail"}
	if !r.HoldsSource(work) || r.HoldsSource(home) || r.HoldsSource(nil) {
		t.Error("a reach reads at the source only through an account it holds, never through no account")
	}
	got := r.SourceTargetsInReach([]ConnectionTarget{{Provider: "m365", Account: work},
		{Provider: "gmail", Account: home}, {Provider: "demo"}})
	if len(got) != 1 || got[0].Account != work {
		t.Errorf("targets kept: %+v", got)
	}
}

func TestResolveReachAccountRef(t *testing.T) {
	accounts, _, _ := reachFixture()
	cases := []struct {
		ref  string
		want []int64
	}{
		{"20", []int64{20}},
		{"work-mail", []int64{10}},
		{"WORK-MAIL", []int64{10}},
		{"me@home.example", []int64{20}},
		{"  work-chat ", []int64{11}},
		{"nowhere", nil},
		{"", nil},
	}
	for _, c := range cases {
		var got []int64
		for _, a := range ResolveReachAccountRef(accounts, c.ref) {
			got = append(got, a.ID)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %v, want %v", c.ref, got, c.want)
		}
	}
}

func TestReachSearchTypesOf(t *testing.T) {
	if got := ReachSearchTypesOf(nil); !reflect.DeepEqual(got, []string{"message", "evenement", "proposition"}) {
		t.Errorf("all types: %v", got)
	}
	if got := ReachSearchTypesOf([]string{"personne", "message", "note"}); !reflect.DeepEqual(got, []string{"message"}) {
		t.Errorf("mixed: %v", got)
	}
	if got := ReachSearchTypesOf([]string{"personne", "dossier"}); len(got) != 0 {
		t.Errorf("nothing in reach: %v", got)
	}
}

func TestOutsideReachErrorIsAnAuthRefusal(t *testing.T) {
	err := OutsideReachError("why")
	if err.Code != CodeOutsideReach || err.Reason != "why" || err.Exit() != ExitAuth {
		t.Errorf("outside_reach: %+v exit %d", err, err.Exit())
	}
}

func TestHoldsTrialSource(t *testing.T) {
	var none *Reach
	if !none.HoldsTrialSource("anything", "demo") {
		t.Error("no reach: every read goes")
	}
	work := &Reach{AccountSlugs: map[string]bool{"work": true}}
	for asked, want := range map[string]bool{"": true, "demo": true, "work": true, " work ": true, "home": false,
		"nowhere": false} {
		if got := work.HoldsTrialSource(asked, "demo"); got != want {
			t.Errorf("%q: got %v, want %v", asked, got, want)
		}
	}
	if (&Reach{AccountSlugs: map[string]bool{}}).HoldsTrialSource("", "demo") {
		t.Error("a reach without an account reads at no source")
	}
}

func TestAccountsInReach(t *testing.T) {
	accounts := []Compte{{Slug: "work"}, {Slug: "home"}}
	held := (&Reach{AccountSlugs: map[string]bool{"home": true}}).AccountsInReach(accounts)
	if len(held) != 1 || held[0].Slug != "home" {
		t.Errorf("got %v, want the held account alone", held)
	}
	var none *Reach
	if len(none.AccountsInReach(accounts)) != 2 {
		t.Error("no reach keeps every account")
	}
}
