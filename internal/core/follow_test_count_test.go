// The counts of a follow rule's dry run (visum#809). Pure.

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
