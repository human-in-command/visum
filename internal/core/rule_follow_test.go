// Pure unit tests of the follow-up resolution and the wake-up pace (ported from the follow and pace
// cases of the Python suite): each axis touches, the urgent and most-specific wins, the implicit
// perimeter, wake rules, participation, and the pace parsing and bounds.
package core

import "testing"

func followPtr(id int64) *int64 { return &id }

func TestFollowRuleTouchesEachAxis(t *testing.T) {
	features := FollowMessageFeatures{
		AuthorPersonID: followPtr(3), ChannelID: followPtr(5), TopicID: followPtr(7), AccountID: followPtr(9),
		AuthorMail: "someone@fixture.example", ChannelType: "canal_equipe", ExternalRef: "team-a/chat-1",
		SourceClass: "primary",
	}
	cases := []struct {
		rule FollowRule
		want bool
	}{
		{FollowRule{Axis: "sender", PersonID: followPtr(3)}, true},
		{FollowRule{Axis: "sender", PersonID: followPtr(4)}, false},
		{FollowRule{Axis: "conversation", ConversationID: followPtr(5)}, true},
		{FollowRule{Axis: "topic", TopicID: followPtr(7)}, true},
		{FollowRule{Axis: "account", AccountID: followPtr(9)}, true},
		{FollowRule{Axis: "domain", Target: "fixture.example"}, true},
		{FollowRule{Axis: "domain", Target: "@Fixture.Example"}, true},
		{FollowRule{Axis: "team", Target: "team-a"}, true},
		{FollowRule{Axis: "team", Target: "team-b"}, false},
		{FollowRule{Axis: "source_type", Target: "canal_equipe"}, true},
		{FollowRule{Axis: "source_type", Target: "primary"}, true},
		{FollowRule{Axis: "source_type", Target: "instant_messaging"}, true},
		{FollowRule{Axis: "keyword", Target: "fixture"}, false},
	}
	for _, tc := range cases {
		if got := FollowRuleTouches(tc.rule, features); got != tc.want {
			t.Errorf("axis %s target %q: got %v want %v", tc.rule.Axis, tc.rule.Target, got, tc.want)
		}
	}
	if team, ok := FollowTeamOf("chat_1a1", "team-a/chat-1"); ok || team != "" {
		t.Fatal("only a team channel derives a team")
	}
	if domain, ok := FollowDomainOf("no-at-sign"); ok || domain != "" {
		t.Fatal("no @ means no domain")
	}
	agenda := FollowMessageFeatures{EventType: "agenda_annule"}
	if !FollowRuleTouches(FollowRule{Axis: "event_change", Target: "any"}, agenda) {
		t.Fatal("any covers a cancellation")
	}
	if FollowRuleTouches(FollowRule{Axis: "event_change", Target: "modified"}, agenda) {
		t.Fatal("modified does not cover a cancellation")
	}
	if FollowRuleTouches(FollowRule{Axis: "event_change", Target: "unknown"}, agenda) {
		t.Fatal("an unknown event target covers nothing")
	}
}

func TestResolveFollowRuleSpecificityAndUrgent(t *testing.T) {
	features := FollowMessageFeatures{AuthorPersonID: followPtr(3), ChannelID: followPtr(5)}
	senderWatch := FollowRule{ID: followPtr(1), Axis: "sender", PersonID: followPtr(3), Level: "watch"}
	convFollow := FollowRule{ID: followPtr(2), Axis: "conversation", ConversationID: followPtr(5), Level: "follow"}
	got := ResolveFollowRule([]FollowRule{convFollow, senderWatch}, features, "mute")
	if got.Rule == nil || *got.Rule.ID != 1 || got.Level != "watch" {
		t.Fatalf("the most specific axis wins: %+v", got)
	}
	urgentTopic := FollowRule{ID: followPtr(3), Axis: "topic", TopicID: followPtr(7), Level: "urgent"}
	features.TopicID = followPtr(7)
	got = ResolveFollowRule([]FollowRule{senderWatch, urgentTopic}, features, "mute")
	if got.Level != "urgent" {
		t.Fatalf("urgent always wins: %+v", got)
	}
	narrow := FollowRule{ID: followPtr(4), Axis: "source_type", Target: "chat_1a1", Level: "watch"}
	kind := FollowRule{ID: followPtr(5), Axis: "source_type", Target: "instant_messaging", Level: "follow"}
	chat := FollowMessageFeatures{ChannelType: "chat_1a1"}
	got = ResolveFollowRule([]FollowRule{kind, narrow}, chat, "mute")
	if got.Rule == nil || *got.Rule.ID != 4 {
		t.Fatalf("a narrow source type beats the kind at equal axis: %+v", got.Rule)
	}
	none := ResolveFollowRule(nil, features, "checkpoint")
	if none.Rule != nil || none.Level != "checkpoint" {
		t.Fatalf("no rule: the default with no rule: %+v", none)
	}
}

func TestImplicitLineageWakeAndParticipation(t *testing.T) {
	rules := ImplicitFollowRules([]int64{4, 5})
	if len(rules) != 2 || rules[0].Implicit != "do_not_handle" || rules[0].Level != "mute" || rules[0].ID != nil {
		t.Fatalf("the perimeter reads as implicit mute rules: %+v", rules)
	}
	parents := map[int64]int64{3: 2, 2: 1, 1: 3}
	lineage := FollowLineage(3, parents)
	if len(lineage) != 2 || lineage[0] != 2 || lineage[1] != 1 {
		t.Fatalf("the lineage stops on the loop: %v", lineage)
	}
	if !FollowWakeAllowed(FollowResolution{Level: "follow"}, "chat_groupe", false) {
		t.Fatal("a follow level wakes")
	}
	if FollowWakeAllowed(FollowResolution{Level: "watch", Rule: &FollowRule{Level: "watch"}}, "chat_groupe", true) {
		t.Fatal("watch stays silent even when mentioned")
	}
	if !FollowWakeAllowed(FollowResolution{Level: "checkpoint"}, "chat_groupe", true) {
		t.Fatal("a mention under a checkpoint rule wakes in a group")
	}
	if !FollowWakeAllowed(FollowResolution{Level: ""}, "chat_groupe", true) {
		t.Fatal("a mention with no rule wakes in a group")
	}
	if FollowWakeAllowed(FollowResolution{Level: ""}, "chat_1a1", true) {
		t.Fatal("the mention exception is for groups")
	}
	if !FollowOwnerParticipates("2026-11-25T09:00:00Z", "2026-11-25T10:00:00Z", 120) {
		t.Fatal("writing an hour ago is taking part")
	}
	if FollowOwnerParticipates("2026-01-01T09:00:00Z", "2026-11-25T10:00:00Z", 120) {
		t.Fatal("writing long before the window is not taking part")
	}
	if FollowOwnerParticipates("", "2026-11-25T10:00:00Z", 120) {
		t.Fatal("never writing is not taking part")
	}
	// Urgency from a resolution: a default never sets one.
	if FollowResolutionUrgency(FollowResolution{Level: "urgent"}) != "aucune" { //nolint:misspell // stored urgency value, shared with Python
		t.Fatal("no rule, no urgency")
	}
	urgentRule := FollowRule{ID: followPtr(9), Level: "urgent"}
	resolution := FollowResolution{Level: "urgent", Rule: &urgentRule}
	if FollowResolutionUrgency(resolution) != "immediate" || *FollowRuleIDOfResolution(resolution) != 9 {
		t.Fatal("an urgent rule gives its urgency and records its id")
	}
}

func TestPaceParsingResolutionAndEnd(t *testing.T) {
	for text, want := range map[string]int{"2h": 120, "90m": 90, "1h30": 90, "45min": 45, "5m": 5, "4h": 240} {
		got, err := ParsePaceMinutes(text)
		if err != nil || got != want {
			t.Fatalf("pace minutes %q: got %d err %v want %d", text, got, err, want)
		}
	}
	for _, text := range []string{"", "soon", "4m", "5h", "1234m"} {
		if _, err := ParsePaceMinutes(text); err == nil {
			t.Fatalf("pace minutes %q must be refused", text)
		}
	}
	loc := parisZone(t)
	now := "2026-11-25T10:00:00Z" // 11:00 in Paris (winter)
	end, err := PaceEnd("20:00", now, loc)
	if err != nil || end != "2026-11-25T19:00:00Z" {
		t.Fatalf("an hour alone is the next such hour: %s err %v", end, err)
	}
	end, err = PaceEnd("09:00", now, loc)
	if err != nil || end != "2026-11-26T08:00:00Z" {
		t.Fatalf("a past hour alone rolls to tomorrow: %s err %v", end, err)
	}
	end, err = PaceEnd("2026-11-27", now, loc)
	if err != nil || end != "2026-11-27T23:00:00Z" {
		t.Fatalf("a date alone runs to its end of day: %s err %v", end, err)
	}
	end, err = PaceEnd("", now, loc)
	if err != nil || end != "2026-11-25T23:00:00Z" {
		t.Fatalf("no text ends today: %s err %v", end, err)
	}
	if _, err := PaceEnd("2026-12-20", now, loc); err == nil {
		t.Fatal("an end past seven days is refused")
	}
	if _, err := PaceEnd("2026-11-20", now, loc); err == nil {
		t.Fatal("a past end is refused")
	}
	// Resolution: most specific axis, latest at equal axis; stopped and ended paces are inactive.
	features := FollowMessageFeatures{ChannelID: followPtr(5), TopicID: followPtr(7)}
	byChannel := WakePace{ID: 1, Axis: "conversation", ChannelID: followPtr(5), Minutes: 30, EndsAt: "2027-01-01T00:00:00Z"}
	byTopic := WakePace{ID: 2, Axis: "topic", TopicID: followPtr(7), Minutes: 60, EndsAt: "2027-01-01T00:00:00Z"}
	byTopicNewer := WakePace{ID: 3, Axis: "topic", TopicID: followPtr(7), Minutes: 90, EndsAt: "2027-01-01T00:00:00Z"}
	got := PaceForChannel([]WakePace{byChannel, byTopic, byTopicNewer}, features)
	if got == nil || got.ID != 1 {
		t.Fatalf("the conversation axis precedes topic in the follow axis order: got %+v", got)
	}
	if got = PaceForChannel([]WakePace{byTopic, byTopicNewer}, features); got == nil || got.ID != 3 {
		t.Fatalf("at equal axis the latest pace wins: got %+v", got)
	}
	stopped := byTopicNewer
	stopped.StoppedAt = "2026-11-24T00:00:00Z"
	if PaceIsActive(stopped, now) {
		t.Fatal("a stopped pace is not active")
	}
	if PaceIsActive(byTopic, "2027-01-02T00:00:00Z") {
		t.Fatal("a pace past its end is not active")
	}
}
