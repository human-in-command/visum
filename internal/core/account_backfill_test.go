package core

import (
	"reflect"
	"testing"
)

func accountOf(id int64, provider string) BackfillAccount {
	return BackfillAccount{ID: id, Provider: provider}
}

func pointer(n int64) *int64 { return &n }

// A channel without an account whose system has exactly one account takes it; a channel that
// already names an account is never replaced, and its claim keeps the bare channels of the same
// system empty (the single account is contested).
func TestPlanAccountBackfillNeverReplacesANotedAccount(t *testing.T) {
	accounts := []BackfillAccount{accountOf(7, "m365")}
	channels := []BackfillChannel{
		{ID: 1, System: "m365", RefExterne: "fx-chat-a", CompteID: pointer(999)}, // already noted: untouched
		{ID: 2, System: "m365", RefExterne: "fx-chat-b"},                         // contested: stays empty
	}
	plan := PlanAccountBackfill(accounts, channels, nil, nil, nil)
	if len(plan.Channels) != 0 {
		t.Fatalf("channels: got %#v, want none", plan.Channels)
	}
	if plan.WithoutAccount["canaux"] != 1 {
		t.Fatalf("canaux without account: got %d, want 1", plan.WithoutAccount["canaux"])
	}

	// without the noted claim, the bare channel takes the single account of its system
	plan = PlanAccountBackfill(accounts, channels[1:], nil, nil, nil)
	want := []BackfillWrite{{ID: 2, CompteID: 7}}
	if !reflect.DeepEqual(plan.Channels, want) {
		t.Fatalf("channels: got %#v, want %#v", plan.Channels, want)
	}
}

// A system with two accounts is ambiguous: no channel of that system is assigned, and the rows
// that stay without one are counted.
func TestPlanAccountBackfillAmbiguousSystemStaysEmpty(t *testing.T) {
	accounts := []BackfillAccount{accountOf(7, "gmail"), accountOf(8, "gmail")}
	channels := []BackfillChannel{{ID: 1, System: "gmail", RefExterne: "fx-a"}}
	events := []BackfillLine{{ID: 5, CanalID: 1}}
	plan := PlanAccountBackfill(accounts, channels, events, nil, nil)
	if len(plan.Channels) != 0 || len(plan.Events) != 0 {
		t.Fatalf("ambiguous system must plan nothing: %#v %#v", plan.Channels, plan.Events)
	}
	if plan.WithoutAccount["canaux"] != 1 || plan.WithoutAccount["evenements"] != 1 {
		t.Fatalf("without account: %#v", plan.WithoutAccount)
	}
}

// An event or a send without an account takes the one of its channel, keeping its own space when
// it already has one.
func TestPlanAccountBackfillCompletesLinesFromTheirChannel(t *testing.T) {
	accounts := []BackfillAccount{{ID: 7, Provider: "m365", EspaceID: pointer(3)}}
	channels := []BackfillChannel{
		{ID: 1, System: "m365", RefExterne: "fx-a"}, // fixed to account 7, space 3
		{ID: 2, System: "gmail", RefExterne: "fx-b", CompteID: pointer(9), EspaceID: pointer(4)},
	}
	events := []BackfillLine{
		{ID: 10, CanalID: 1},                        // account 7, space 3 (from the fixed channel)
		{ID: 11, CanalID: 2},                        // account 9, space 4
		{ID: 12, CanalID: 2, EspaceID: pointer(5)},  // account 9, keeps its own space 5
		{ID: 13, CanalID: 2, CompteID: pointer(11)}, // already noted: untouched
		{ID: 14, CanalID: 42},                       // unknown channel: untouched
	}
	plan := PlanAccountBackfill(accounts, channels, events, nil, nil)
	want := []BackfillWrite{
		{ID: 1, CompteID: 7, EspaceID: pointer(3)},
		{ID: 10, CompteID: 7, EspaceID: pointer(3)},
		{ID: 11, CompteID: 9, EspaceID: pointer(4)},
		{ID: 12, CompteID: 9, EspaceID: pointer(5)},
	}
	if !reflect.DeepEqual(plan.Channels, want[:1]) {
		t.Fatalf("channels: got %#v, want %#v", plan.Channels, want[:1])
	}
	if !reflect.DeepEqual(plan.Events, want[1:]) {
		t.Fatalf("events: got %#v, want %#v", plan.Events, want[1:])
	}
}

// Another channel of the same system already claiming a different account makes the single account
// uncertain: the bare channel stays empty.
func TestPlanAccountBackfillSingleAccountContestedByAnotherClaim(t *testing.T) {
	accounts := []BackfillAccount{accountOf(7, "m365")}
	channels := []BackfillChannel{
		{ID: 1, System: "m365", RefExterne: "fx-a"},
		{ID: 2, System: "m365", RefExterne: "fx-b", CompteID: pointer(999)},
	}
	plan := PlanAccountBackfill(accounts, channels, nil, nil, nil)
	if len(plan.Channels) != 0 {
		t.Fatalf("contested single account must plan nothing: %#v", plan.Channels)
	}
	if plan.WithoutAccount["canaux"] != 1 {
		t.Fatalf("canaux without account: got %d, want 1", plan.WithoutAccount["canaux"])
	}
}

// A link whose system differs from its channel's moves to the channel's system; when the right
// link already exists the wrong one is a duplicate to drop (nil system); manual link types and
// links of unknown systems stay untouched.
func TestPlanAccountBackfillLinks(t *testing.T) {
	channels := []BackfillChannel{
		{ID: 1, System: "gmail", RefExterne: "fx-a", CompteID: pointer(7)},
		{ID: 2, System: "m365", RefExterne: "fx-b", CompteID: pointer(9)},
	}
	links := []BackfillLink{
		{ID: 20, ObjetTable: "message", ObjetID: 100, Type: "message_id", Valeur: "x1", System: "m365", CanalID: 1},
		{ID: 21, ObjetTable: "message", ObjetID: 101, Type: "message_id", Valeur: "x2", System: "m365", CanalID: 1},
		{ID: 22, ObjetTable: "message", ObjetID: 101, Type: "message_id", Valeur: "x2", System: "gmail", CanalID: 1},
		{ID: 23, ObjetTable: "message", ObjetID: 102, Type: "personne", Valeur: "p", System: "m365", CanalID: 1},
		{ID: 24, ObjetTable: "message", ObjetID: 103, Type: "message_id", Valeur: "x3", System: "inconnu", CanalID: 1},
		{ID: 25, ObjetTable: "envoi", ObjetID: 200, Type: "message", Valeur: "s1", System: "m365", CanalID: 1},
		{ID: 26, ObjetTable: "message", ObjetID: 104, Type: "message_id", Valeur: "x4", System: "m365", CanalID: 42},
	}
	plan := PlanAccountBackfill(nil, channels, nil, nil, links)
	gmail := "gmail"
	want := []BackfillLinkWrite{
		{ID: 20, System: &gmail}, // moves to the channel's system
		{ID: 21, System: nil},    // 22 is the right link already: 21 is a duplicate to drop
		{ID: 25, System: &gmail}, // send links are corrected too
	}
	if !reflect.DeepEqual(plan.Links, want) {
		t.Fatalf("links: got %#v, want %#v", plan.Links, want)
	}
}

// The first duplicate met is kept and the later ones are dropped: two wrong links of the same
// object collapse into one correction plus one drop.
func TestPlanAccountBackfillDeduplicatesRepeatedWrongLinks(t *testing.T) {
	channels := []BackfillChannel{
		{ID: 1, System: "gmail", RefExterne: "fx-a", CompteID: pointer(7)},
		{ID: 2, System: "m365", RefExterne: "fx-b", CompteID: pointer(9)},
	}
	links := []BackfillLink{
		{ID: 30, ObjetTable: "message", ObjetID: 100, Type: "message_id", Valeur: "x1", System: "m365", CanalID: 1},
		{ID: 31, ObjetTable: "message", ObjetID: 100, Type: "message_id", Valeur: "x1", System: "m365", CanalID: 1},
	}
	plan := PlanAccountBackfill(nil, channels, nil, nil, links)
	gmail := "gmail"
	want := []BackfillLinkWrite{{ID: 30, System: &gmail}, {ID: 31, System: nil}}
	if !reflect.DeepEqual(plan.Links, want) {
		t.Fatalf("links: got %#v, want %#v", plan.Links, want)
	}
}

// A bare channel whose (system, single account, external ref) triple is already claimed by a
// noted channel is a collision: the bare one stays empty, even though the account is certain.
func TestPlanAccountBackfillBareChannelCollidingWithAClaim(t *testing.T) {
	accounts := []BackfillAccount{accountOf(7, "m365")}
	channels := []BackfillChannel{
		{ID: 1, System: "m365", RefExterne: "fx-a", CompteID: pointer(7)},
		{ID: 2, System: "m365", RefExterne: "fx-a"}, // same ref on the same account: collision
	}
	plan := PlanAccountBackfill(accounts, channels, nil, nil, nil)
	if len(plan.Channels) != 0 {
		t.Fatalf("channels: got %#v, want none (the claim already exists)", plan.Channels)
	}
	if plan.WithoutAccount["canaux"] != 1 {
		t.Fatalf("canaux without account: got %d, want 1", plan.WithoutAccount["canaux"])
	}
}
