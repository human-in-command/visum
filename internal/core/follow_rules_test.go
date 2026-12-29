package core

import "testing"

func followRuleInt64Ptr(v int64) *int64 { return &v }

func TestFollowRuleIsDefaultAndLabel(t *testing.T) {
	if !(FollowRule{Origin: FollowOriginDefault}).IsDefault() {
		t.Fatal("expected default origin without priority to be default")
	}
	if !(FollowRule{Origin: FollowOriginConfirmed}).IsDefault() {
		t.Fatal("expected confirmed default origin without priority to be default")
	}
	if (FollowRule{Origin: FollowOriginDefault, Priority: followRuleInt64Ptr(1)}).IsDefault() {
		t.Fatal("expected rule with priority not to be default")
	}
	if (FollowRule{}).IsDefault() {
		t.Fatal("expected rule without origin not to be default")
	}

	emptyLabel := (FollowRule{Axis: "topic", Implicit: "always"}).Label()
	if emptyLabel.ID != nil || emptyLabel.Axis != "topic" || emptyLabel.Target.Kind != ValueNull || emptyLabel.Implicit != "always" {
		t.Fatalf("unexpected empty label: %+v", emptyLabel)
	}

	targetLabel := (FollowRule{ID: followRuleInt64Ptr(7), Axis: "domain", Target: "example.test"}).Label()
	if targetLabel.ID == nil || *targetLabel.ID != 7 || targetLabel.Target.Kind != ValueString || targetLabel.Target.Text != "example.test" {
		t.Fatalf("unexpected target label: %+v", targetLabel)
	}

	idLabel := (FollowRule{
		ID:             followRuleInt64Ptr(9),
		Axis:           "person",
		Target:         "ignored",
		PersonID:       followRuleInt64Ptr(1),
		ConversationID: followRuleInt64Ptr(2),
		TopicID:        followRuleInt64Ptr(3),
		AccountID:      followRuleInt64Ptr(4),
	}).Label()
	if idLabel.Target.Kind != ValueInt || idLabel.Target.Int != 4 {
		t.Fatalf("expected last non-nil ID to win, got %+v", idLabel.Target)
	}
}

func TestChannelKind(t *testing.T) {
	cases := []struct {
		channelType string
		social      bool
		wantKind    string
		wantOK      bool
	}{
		{"agenda", false, "calendar", true},
		{"agenda", true, "calendar", true},
		{"chat_1a1", false, "instant_messaging", true},
		{"chat_groupe", false, "instant_messaging", true},
		{"canal_equipe", false, "instant_messaging", true},
		{"conversation_mail", false, "mailbox", true},
		{"chat_1a1", true, "social_network", true},
		{"chat_groupe", true, "social_network", true},
		{"canal_equipe", true, "social_network", true},
		{"conversation_mail", true, "social_network", true},
		{"unknown", false, "", false},
	}
	for _, tc := range cases {
		got, ok := ChannelKind(tc.channelType, tc.social)
		if got != tc.wantKind || ok != tc.wantOK {
			t.Fatalf("ChannelKind(%q, %v) = (%q, %v), want (%q, %v)", tc.channelType, tc.social, got, ok, tc.wantKind, tc.wantOK)
		}
	}
}

func TestDefaultFollowLevel(t *testing.T) {
	cases := []struct {
		name string
		f    FollowFeatures
		want string
	}{
		{"meeting answer", FollowFeatures{MeetingAnswer: true, Automated: true}, "checkpoint"},
		{"automated", FollowFeatures{Automated: true, Known: true}, "watch"},
		{"machine author", FollowFeatures{AuthorNature: "machine", Known: true}, "watch"},
		{"list author", FollowFeatures{AuthorNature: "liste", Known: true}, "watch"},
		{"unknown other source", FollowFeatures{Known: false, SourceClass: "other"}, "checkpoint"},
		{"unknown cc", FollowFeatures{Known: false, OwnerRole: "cc"}, "watch"},
		{"unknown silent group", FollowFeatures{Known: false, ChannelType: "chat_groupe", OwnerParticipates: false}, "watch"},
		{"unknown direct chat", FollowFeatures{Known: false, ChannelType: "chat_1a1", SocialNetwork: false}, "follow"},
		{"unknown direct social chat", FollowFeatures{Known: false, ChannelType: "chat_1a1", SocialNetwork: true}, "checkpoint"},
		{"unknown mail", FollowFeatures{Known: false, ChannelType: "conversation_mail"}, "checkpoint"},
		{"known cc", FollowFeatures{Known: true, OwnerRole: "cc"}, "watch"},
		{"known silent group", FollowFeatures{Known: true, ChannelType: "chat_groupe", OwnerParticipates: false}, "watch"},
		{"known active group", FollowFeatures{Known: true, ChannelType: "chat_groupe", OwnerParticipates: true}, "follow"},
		{"known direct mail", FollowFeatures{Known: true, ChannelType: "conversation_mail", OwnerRole: "to"}, "follow"},
	}
	for _, tc := range cases {
		if got := DefaultFollowLevel(tc.f); got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFollowUrgency(t *testing.T) {
	cases := []struct {
		level   string
		hasRule bool
		want    string
	}{
		{"urgent", false, "aucune"},
		{"checkpoint", false, "aucune"},
		{"urgent", true, "immediate"},
		{"checkpoint", true, "point"},
		{"follow", true, "aucune"},
		{"watch", true, "aucune"},
		{"mute", true, "aucune"},
	}
	for _, tc := range cases {
		if got := FollowUrgency(tc.level, tc.hasRule); got != tc.want {
			t.Fatalf("FollowUrgency(%q, %v) = %q, want %q", tc.level, tc.hasRule, got, tc.want)
		}
	}
}

func TestRuleCarriesUrgency(t *testing.T) {
	direct := FollowRule{ID: followRuleInt64Ptr(10), Level: "checkpoint"}
	if !ruleCarriesUrgency(direct, 10, "point") {
		t.Fatal("expected matching ID checkpoint rule to carry point urgency")
	}
	if ruleCarriesUrgency(direct, 10, "immediate") {
		t.Fatal("expected checkpoint rule not to carry immediate urgency")
	}
	if ruleCarriesUrgency(direct, 99, "point") {
		t.Fatal("expected non-matching ID not to carry urgency")
	}
	replaced := FollowRule{ID: followRuleInt64Ptr(20), ReplacedIDs: []int64{11, 12}, Level: "urgent"}
	if !ruleCarriesUrgency(replaced, 12, "immediate") {
		t.Fatal("expected replaced ID urgent rule to carry immediate urgency")
	}
	if !ruleCarriesUrgency(replaced, 12, "point") {
		t.Fatal("expected urgent level rule to carry any urgency")
	}
}

func TestFollowRuleUrgencyActive(t *testing.T) {
	if got := UrgencyActive(TriageMessage{Urgency: "aucune"}, "follow", nil); got != "aucune" {
		t.Fatalf("expected aucune unchanged, got %q", got)
	}
	if got := UrgencyActive(TriageMessage{Urgency: "immediate"}, "urgent", nil); got != "immediate" {
		t.Fatalf("expected urgent level to preserve immediate, got %q", got)
	}
	if got := UrgencyActive(TriageMessage{Urgency: "point"}, "checkpoint", nil); got != "point" {
		t.Fatalf("expected checkpoint level to preserve point, got %q", got)
	}

	agendaMsg := TriageMessage{Urgency: "point", ChannelType: "agenda", FollowRuleID: followRuleInt64Ptr(5)}
	if got := UrgencyActive(agendaMsg, "follow", []FollowRule{{ID: followRuleInt64Ptr(5), Level: "checkpoint"}}); got != "point" {
		t.Fatalf("expected matching agenda follow rule to preserve point, got %q", got)
	}
	if got := UrgencyActive(agendaMsg, "follow", []FollowRule{{ID: followRuleInt64Ptr(5), Level: "follow"}}); got != "aucune" {
		t.Fatalf("expected non-urgent agenda follow rule to clear urgency, got %q", got)
	}

	urgMsg := TriageMessage{Urgency: "immediate", ChannelType: "conversation_mail", UrgencyRuleID: followRuleInt64Ptr(8)}
	if got := UrgencyActive(urgMsg, "follow", []FollowRule{{UrgencyRuleID: followRuleInt64Ptr(8), Level: "follow"}}); got != "immediate" {
		t.Fatalf("expected matching urgency rule ID to preserve immediate, got %q", got)
	}
	if got := UrgencyActive(urgMsg, "follow", []FollowRule{{UrgencyRuleID: followRuleInt64Ptr(9), Level: "urgent"}}); got != "aucune" {
		t.Fatalf("expected unmatched urgency rule ID to clear urgency, got %q", got)
	}

	eventMsg := TriageMessage{Urgency: "point", ChannelType: "agenda"}
	if got := UrgencyActive(eventMsg, "follow", []FollowRule{{Axis: "event_change", Level: "checkpoint"}}); got != "point" {
		t.Fatalf("expected event_change rule to preserve agenda urgency, got %q", got)
	}
	if got := UrgencyActive(eventMsg, "follow", []FollowRule{{Axis: "event_change", Level: "follow"}}); got != "aucune" {
		t.Fatalf("expected non-urgent event_change rule to clear urgency, got %q", got)
	}
	if got := UrgencyActive(TriageMessage{Urgency: "immediate", ChannelType: "conversation_mail"}, "follow", []FollowRule{{Axis: "event_change", Level: "urgent"}}); got != "aucune" {
		t.Fatalf("expected mail without rule ID to clear urgency, got %q", got)
	}
}
