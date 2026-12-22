// One pure test per follow fact built from stored values (visum#807).

package core

import (
	"slices"
	"testing"
)

func TestStoredFacts(t *testing.T) {
	yes, no := true, false
	space := int64(4)
	for _, c := range []struct {
		name    string
		channel string
		stored  FollowStoredFacts
		fact    FollowFact
		want    []FollowValue
	}{
		{"groups", ChannelMail, FollowStoredFacts{GroupIDs: []int64{2, 3}}, FactGroup, []FollowValue{FollowID(2), FollowID(3)}},
		{"space", ChannelMail, FollowStoredFacts{SpaceID: &space}, FactSpace, []FollowValue{FollowID(4)}},
		{"nature", ChannelMail, FollowStoredFacts{AuthorNature: "machine"}, FactNature, []FollowValue{FollowText("machine")}},
		{"known", ChannelMail, FollowStoredFacts{Known: &no}, FactKnown, []FollowValue{FollowBool(false)}},
		{"owner role", ChannelMail, FollowStoredFacts{
			Recipients:     []MessageRecipient{{Mail: "me@fixture.example", Role: "cc"}},
			OwnerAddresses: []string{"me@fixture.example"},
		}, FactOwnerRole, []FollowValue{FollowText("cc")}},
		{"owner role outside a mail", "chat_groupe", FollowStoredFacts{
			Recipients:     []MessageRecipient{{Mail: "me@fixture.example", Role: "to"}},
			OwnerAddresses: []string{"me@fixture.example"},
		}, FactOwnerRole, nil},
		{"participates", "chat_groupe", FollowStoredFacts{
			LastOwnerWriteISO: "2026-12-20T10:00:00Z", ReceivedAt: "2026-12-21T10:00:00Z",
		}, FactOwnerParticipates, []FollowValue{FollowBool(true)}},
		{"never wrote", ChannelTypeTeam, FollowStoredFacts{ReceivedAt: "2026-12-21T10:00:00Z"},
			FactOwnerParticipates, []FollowValue{FollowBool(false)}},
		{"participation outside a group", ChannelMail, FollowStoredFacts{ReceivedAt: "2026-12-21T10:00:00Z"},
			FactOwnerParticipates, nil},
		{"reply", ChannelMail, FollowStoredFacts{RepliesToOwner: &yes}, FactRepliesToOwner, []FollowValue{FollowBool(true)}},
		{"no reply link", ChannelMail, FollowStoredFacts{}, FactRepliesToOwner, nil},
		{"attachments", ChannelMail, FollowStoredFacts{HasAttachments: &yes}, FactHasAttachments, []FollowValue{FollowBool(true)}},
		{"mention", "chat_groupe", FollowStoredFacts{MentionsOwner: &no}, FactMentionsOwner, []FollowValue{FollowBool(false)}},
		{"mention not told", "chat_groupe", FollowStoredFacts{}, FactMentionsOwner, nil},
	} {
		got := FollowFactsOf(FollowMessageFeatures{ChannelType: c.channel}.WithStoredFacts(c.stored))[c.fact]
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
	}
}
