package core

import (
	"strings"
	"testing"
	"time"
)

func TestUnreadAttachmentCount(t *testing.T) {
	cases := []struct {
		name string
		has  bool
		read []bool
		want int
	}{
		{"no attachment", false, nil, 0},
		{"flag without stored attachment counts for one", true, nil, 1},
		{"all read", true, []bool{true, true}, 0},
		{"some unread", true, []bool{true, false, false}, 2},
		{"stored attachments without the flag", false, []bool{false}, 0},
	}
	for _, c := range cases {
		if got := UnreadAttachmentCount(c.has, c.read); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestProposeRefusalsComeTogetherInPythonOrder(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	rule := int64(9)
	refusals := ProposeRefusals(ProposeChecks{Unread: 2, ToList: []string{"list them"}, Send: SendNever, ModeRuleID: &rule,
		OwnerReactions: []OwnerReaction{{MessageID: 5, Reaction: "like", At: "2026-01-02T10:00:00Z"}}}, time.UTC, tr)
	codes := []string{}
	for _, r := range refusals {
		codes = append(codes, r.Code)
	}
	if strings.Join(codes, ",") != "pieces_non_lues,mode_jamais,reaction_du_titulaire" {
		t.Fatalf("order of refusals: %v", codes)
	}
	if !strings.HasSuffix(refusals[0].Reason, ". list them") && !strings.Contains(refusals[0].Reason, ". list them") {
		t.Errorf("the notes follow the sentence: %q", refusals[0].Reason)
	}
	if !strings.Contains(refusals[1].Rule, "#9") {
		t.Errorf("the matrix rule is named: %q", refusals[1].Rule)
	}
}

func TestProposeRefusalsNone(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	reactions := []OwnerReaction{{MessageID: 5, Reaction: "like", At: "2026-01-02T10:00:00Z"}}
	if got := ProposeRefusals(ProposeChecks{Send: SendProposal, OwnerReactions: reactions, Despite: true}, time.UTC, tr); len(got) != 0 {
		t.Fatalf("--despite-reaction lifts the reaction refusal, got %+v", got)
	}
	if got := ProposeRefusals(ProposeChecks{Send: SendProposal}, time.UTC, tr); len(got) != 0 {
		t.Fatalf("nothing to refuse, got %+v", got)
	}
	if got := ProposeRefusals(ProposeChecks{Send: SendProposal, OwnerReactions: reactions}, time.UTC, tr); len(got) != 1 || got[0].Code != "reaction_du_titulaire" {
		t.Fatalf("an owner reaction without --despite-reaction refuses: %+v", got)
	}
}

func TestDespiteReactionWarning(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	if DespiteReactionWarning(nil, time.UTC, tr) != "" {
		t.Error("no reaction, no warning")
	}
	if got := DespiteReactionWarning([]OwnerReaction{{MessageID: 5, Reaction: "like", At: "2026-01-02T10:00:00Z"}}, time.UTC, tr); !strings.Contains(got, "like") {
		t.Errorf("the reaction is named: %q", got)
	}
	if got := DefaultProposalOptions(tr); len(got) != 3 || got[0] == "" {
		t.Errorf("three default options: %v", got)
	}
}

func TestProposeMessageModeNotesChatAlwaysMarked(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	sender := "autrui"
	mode := SendMode{Send: SendProposal, Mark: MarkNinja}
	got := ProposeMessageMode(mode, ChannelNotes, MessageForAuto{ID: 1, Status: "a_repondre", Sender: &sender}, false, nil, tr)
	if got.Mark != MarkMarquee || len(got.Explanation) != 1 || !strings.Contains(got.Explanation[0], DefaultMarkText) {
		t.Fatalf("the notes chat enforces the mark and says so: %+v", got)
	}
	if len(mode.Explanation) != 0 {
		t.Fatal("the mode given must not be changed in place")
	}
}

func TestProposeMessageModeMailNeverCarriesTheMark(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	sender := "autrui"
	got := ProposeMessageMode(SendMode{Send: SendProposal, Mark: MarkMarquee}, ChannelMail,
		MessageForAuto{ID: 1, Status: "a_repondre", Sender: &sender}, false, nil, tr)
	if got.Mark != MarkNinja {
		t.Fatalf("a mail is plain-marked: %+v", got)
	}
}

func TestProposeMessageModeAutomaticFallsBackForAnAnsweredMessage(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	sender := "autrui"
	topic, rule := int64(4), int64(7)
	auto := SendMode{Send: SendAuto, Mark: MarkNinja, RuleID: &rule, TopicID: &topic}
	got := ProposeMessageMode(auto, "chat_1a1", MessageForAuto{ID: 1, Status: "a_repondre", Sender: &sender}, true, nil, tr)
	if got.Send != SendProposal || got.OnOwnerAgreement == "" {
		t.Fatalf("a reply already came after the message: the mode falls back to a proposal: %+v", got)
	}
}

func TestProposeMessageModeNamesAnIgnoredTopic(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	sender := "autrui"
	msg := MessageForAuto{ID: 1, Status: "a_repondre", Sender: &sender}
	inherited := ProposeMessageMode(SendMode{Send: SendProposal, Mark: MarkNinja}, "chat_1a1", msg, false,
		&IgnoredTopic{ID: 12, Inherited: true}, tr)
	unknown := ProposeMessageMode(SendMode{Send: SendProposal, Mark: MarkNinja}, "chat_1a1", msg, false,
		&IgnoredTopic{ID: 12}, tr)
	if len(inherited.Explanation) != 1 || !strings.Contains(inherited.Explanation[0], "#12") ||
		!strings.Contains(inherited.Explanation[0], "inherited") {
		t.Fatalf("an inherited topic is named: %v", inherited.Explanation)
	}
	if len(unknown.Explanation) != 1 || !strings.Contains(unknown.Explanation[0], "unknown origin") {
		t.Fatalf("a topic of unknown origin is named: %v", unknown.Explanation)
	}
}

func TestProposeFirstMessageMode(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	rule := int64(5)
	auto := SendMode{Send: SendAuto, Mark: MarkMarquee, RuleID: &rule, Explanation: []string{"matrix rule"}}
	got := ProposeFirstMessageMode(auto, ChannelTypeChat1a1, "Camille Dupont", tr)
	if got.Send != SendProposal || got.OnOwnerAgreement == "" {
		t.Fatalf("first message without an origin message cannot send automatically: %+v", got)
	}
	if len(got.Explanation) < 2 || !strings.Contains(got.Explanation[1], "Camille Dupont") {
		t.Fatalf("first-message explanation missing: %v", got.Explanation)
	}
	if len(auto.Explanation) != 1 {
		t.Fatal("input mode explanation must not be mutated in place")
	}

	never := SendMode{Send: SendNever, Mark: MarkMarquee, RuleID: &rule}
	gotNever := ProposeFirstMessageMode(never, ChannelTypeGroupChat, "Claire, Daniel", tr)
	if gotNever.Send != SendNever || len(gotNever.Explanation) != 1 {
		t.Fatalf("never mode stays never with first-message explanation: %+v", gotNever)
	}
}

func TestProposePersonModeRefusal(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	rule := int64(11)
	if got := ProposePersonModeRefusal(SendMode{Send: SendProposal, RuleID: &rule}, "Camille Dupont", tr); len(got) != 0 {
		t.Fatalf("proposal mode must not refuse: %+v", got)
	}
	got := ProposePersonModeRefusal(SendMode{Send: SendNever, RuleID: &rule}, "Camille Dupont", tr)
	if len(got) != 1 || got[0].Code != codeModeNeverPropose || got[0].Rule != "regle_mode 11" ||
		!strings.Contains(got[0].Reason, "Camille Dupont") {
		t.Fatalf("unexpected mode never refusal: %+v", got)
	}
	gotNil := ProposePersonModeRefusal(SendMode{Send: SendNever}, "Camille Dupont", tr)
	if len(gotNil) != 1 || gotNil[0].Rule != "regle_mode None" {
		t.Fatalf("absent rule id formats as None: %+v", gotNil)
	}
}
