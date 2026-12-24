package core

import (
	"reflect"
	"testing"
)

func accountOf(id int64, provider string) BackfillAccount {
	return BackfillAccount{ID: id, Provider: provider}
}

func pointer(n int64) *int64 { return &n }

func TestPlanAccountBackfillNeverReplacesANotedAccount(t *testing.T) {
	accounts := []BackfillAccount{accountOf(7, "m365")}
	channels := []BackfillChannel{
		{ID: 1, System: "m365", RefExterne: "fx-chat-a", CompteID: pointer(999)},
		{ID: 2, System: "m365", RefExterne: "fx-chat-b"},
	}
	plan := PlanAccountBackfill(accounts, channels, nil, nil, nil)
	if len(plan.Channels) != 0 {
		t.Fatalf("channels: got %#v, want none", plan.Channels)
	}
	if plan.WithoutAccount["canaux"] != 1 {
		t.Fatalf("canaux without account: got %d, want 1", plan.WithoutAccount["canaux"])
	}

	plan = PlanAccountBackfill(accounts, channels[1:], nil, nil, nil)
	want := []BackfillWrite{{ID: 2, CompteID: 7}}
	if !reflect.DeepEqual(plan.Channels, want) {
		t.Fatalf("channels: got %#v, want %#v", plan.Channels, want)
	}
}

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

func TestPlanAccountBackfillCompletesLinesFromTheirChannel(t *testing.T) {
	accounts := []BackfillAccount{{ID: 7, Provider: "m365", EspaceID: pointer(3)}}
	channels := []BackfillChannel{
		{ID: 1, System: "m365", RefExterne: "fx-a"},
		{ID: 2, System: "gmail", RefExterne: "fx-b", CompteID: pointer(9), EspaceID: pointer(4)},
	}
	events := []BackfillLine{
		{ID: 10, CanalID: 1},
		{ID: 11, CanalID: 2},
		{ID: 12, CanalID: 2, EspaceID: pointer(5)},
		{ID: 13, CanalID: 2, CompteID: pointer(11)},
		{ID: 14, CanalID: 42},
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
		{ID: 20, System: &gmail},
		{ID: 21, System: nil},
		{ID: 25, System: &gmail},
	}
	if !reflect.DeepEqual(plan.Links, want) {
		t.Fatalf("links: got %#v, want %#v", plan.Links, want)
	}
}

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

func TestPlanAccountBackfillBareChannelCollidingWithAClaim(t *testing.T) {
	accounts := []BackfillAccount{accountOf(7, "m365")}
	channels := []BackfillChannel{
		{ID: 1, System: "m365", RefExterne: "fx-a", CompteID: pointer(7)},
		{ID: 2, System: "m365", RefExterne: "fx-a"},
	}
	plan := PlanAccountBackfill(accounts, channels, nil, nil, nil)
	if len(plan.Channels) != 0 {
		t.Fatalf("channels: got %#v, want none (the claim already exists)", plan.Channels)
	}
	if plan.WithoutAccount["canaux"] != 1 {
		t.Fatalf("canaux without account: got %d, want 1", plan.WithoutAccount["canaux"])
	}
}
