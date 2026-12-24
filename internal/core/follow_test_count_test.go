package core

import (
	"slices"
	"testing"
)

func TestCountFollowTest(t *testing.T) {
	old, other := int64(1), int64(2)
	current := []FollowRule{
		{ID: &old, Axis: "domain", Target: "shop.example", Level: "watch"},
		{ID: &other, Axis: "domain", Target: "work.example", Level: "urgent"},
	}
	message := func(id int64, mail string, human bool) FollowTestMessage {
		return FollowTestMessage{ID: id, HumanAuthor: human, Input: IncomingFollowInput{
			AuthorMail: mail, ChannelType: ChannelMail, Known: true, ReceivedAt: "2026-12-01T10:00:00Z",
		}}
	}
	messages := []FollowTestMessage{
		message(10, "a@shop.example", true), message(11, "b@shop.example", false),
		message(12, "c@work.example", true), message(13, "d@else.example", true),
	}
	proposed := FollowConditionRule{Level: "mute", When: FollowCondition{FactDomain: {FollowText("shop.example")}}}
	got := CountFollowTest(current, proposed, messages)
	if got.Messages != 4 || got.Decided != 2 || got.DecidedHuman != 1 || !slices.Equal(got.Replaces, []int64{1}) {
		t.Fatalf("counts: %+v", got)
	}
	if len(got.Changes) != 1 || got.Changes[0].From != "watch" || got.Changes[0].To != "mute" ||
		got.Changes[0].Count != 2 || !slices.Equal(got.Changes[0].IDs, []int64{10, 11}) {
		t.Fatalf("changes: %+v", got.Changes)
	}
	many := []FollowTestMessage{}
	for id := range int64(25) {
		many = append(many, message(id+1, "a@shop.example", true))
	}
	got = CountFollowTest(nil, proposed, many)
	if len(got.Changes) != 1 || got.Changes[0].Count != 25 || len(got.Changes[0].IDs) != MaxFollowTestIDs {
		t.Fatalf("bounded ids: %+v", got.Changes)
	}
}

func TestCountFollowTestSenders(t *testing.T) {
	old := int64(1)
	current := []FollowRule{{ID: &old, Axis: "domain", Target: "shop.example", Level: "mute"}}
	proposed := FollowConditionRule{Level: "mute", When: FollowCondition{FactDomain: {FollowText("shop.example")}}}
	person := func(id int64, name, mail string) IncomingFollowInput {
		return IncomingFollowInput{AuthorPersonID: &id, AuthorName: name, AuthorMail: mail,
			ChannelType: ChannelMail, Known: true, ReceivedAt: "2026-12-01T10:00:00Z"}
	}
	messages := []FollowTestMessage{
		{ID: 10, HumanAuthor: true, Input: person(5, "Alex Example", "a@shop.example")},
		{ID: 11, HumanAuthor: true, Input: person(5, "Alex Example", "a@shop.example")},
		{ID: 12, Input: person(9, "Blair Sample", "b@shop.example")},
		{ID: 13, Input: IncomingFollowInput{AuthorMail: "C@Shop.example", ChannelType: ChannelMail,
			ReceivedAt: "2026-12-01T10:00:00Z"}},
		{ID: 14, Input: person(7, "Case Example", "d@else.example")},
	}
	got := CountFollowTest(current, proposed, messages)
	if len(got.Changes) != 0 || got.Decided != 4 {
		t.Fatalf("no change expected, four decided: %+v", got)
	}
	want := []FollowTestSender{
		{PersonID: &[]int64{5}[0], Name: "Alex Example", Address: "a@shop.example", Messages: 2},
		{Address: "C@Shop.example", Messages: 1},
		{PersonID: &[]int64{9}[0], Name: "Blair Sample", Address: "b@shop.example", Messages: 1},
	}
	if got.SendersTotal != 3 || !slices.EqualFunc(got.Senders, want, sameFollowTestSender) {
		t.Fatalf("senders: %+v", got.Senders)
	}
}

func TestCountFollowTestSendersCapped(t *testing.T) {
	messages := []FollowTestMessage{}
	for id := range int64(MaxFollowTestSenders + 10) {
		sender := id + 100
		messages = append(messages, FollowTestMessage{ID: id + 1, Input: IncomingFollowInput{
			AuthorPersonID: &sender, ChannelType: ChannelMail, Known: true, AuthorMail: "x@shop.example",
			ReceivedAt: "2026-12-01T10:00:00Z"}})
	}
	proposed := FollowConditionRule{Level: "mute", When: FollowCondition{FactDomain: {FollowText("shop.example")}}}
	got := CountFollowTest(nil, proposed, messages)
	if len(got.Senders) != MaxFollowTestSenders || got.SendersTotal != MaxFollowTestSenders+10 {
		t.Fatalf("capped senders: %d of %d", len(got.Senders), got.SendersTotal)
	}
}

func sameFollowTestSender(a, b FollowTestSender) bool {
	samePerson := (a.PersonID == nil) == (b.PersonID == nil) && (a.PersonID == nil || *a.PersonID == *b.PersonID)
	return samePerson && a.Name == b.Name && a.Address == b.Address && a.Messages == b.Messages
}
