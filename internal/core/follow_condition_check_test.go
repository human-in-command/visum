package core

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The list is pinned: no fact read from a subject, a body, a display name or an address local part.
func TestFollowFactListIsClosed(t *testing.T) {
	want := []FollowFact{"person", "group", "event_change", "conversation", "domain", "team", "topic", "account",
		"space", "channel_type", "channel_kind", "nature", "known", "source_class", "owner_role",
		"owner_participates", "replies_to_owner", "has_attachments", "mentions_owner",
		"mail_kind", "auto_submitted", "precedence", "list_id", "unsubscribe", "importance", "read_receipt_requested",
		"dmarc", "notification_reason", "flagged"}
	if got := FollowFactList(); !slices.Equal(got, want) {
		t.Fatalf("facts: %v", got)
	}
}

func testFollowRef(_ FollowFact, ref FollowRuleRef) (int64, error) {
	if ref.ID != 0 {
		return ref.ID, nil
	}
	return int64(len(ref.Name)), nil
}

func checkFollowRule(text string, ctx FollowRuleContext, tr *Translator) error {
	rule, err := ParseFollowRule(text, testFollowRef, tr)
	if err != nil {
		return err
	}
	return ValidateFollowConditionRule(rule, ctx, tr)
}

func TestFollowRuleRefusals(t *testing.T) {
	ctx := FollowRuleContext{
		Conversations: map[int64]FollowConversationInfo{5: {ChannelType: "chat_1a1", AccountID: followPtr(1), SpaceID: followPtr(2)}},
		PersonNatures: map[int64]string{3: "machine"},
	}
	when := func(body string) string { return `{"when":{` + body + `},"level":"mute"}` }
	unless := func(body, clause string) string {
		return `{"when":{` + body + `},"unless":[{` + clause + `}],"level":"mute"}`
	}
	eleven := strings.TrimSuffix(strings.Repeat(`"a.example",`, MaxFollowValues+1), ",")
	cases := []struct {
		rule string
		key  string
		fact string
	}{
		{`[]`, "not_json", ""},
		{when(`"known":true`) + `{}`, "not_json", ""},
		{`{"when":{"known":true},"level":"mute","then":1}`, "unknown_key", "then"},
		{`{"level":"mute","level":"follow"}`, "duplicate_key", "level"},
		{when(`"known":true,"known":false`), "duplicate_key", "known"},
		{`{"when":[],"level":"mute"}`, "bad_shape", "when"},
		{`{"when":{"known":true},"unless":{},"level":"mute"}`, "bad_shape", "unless"},
		{`{"when":{"known":true},"level":"mute","priority":1.5}`, "bad_shape", "priority"},
		{when(`"subject":"x"`), "unknown_fact", "subject"},
		{when(``), "empty_condition", ""},
		{`{"level":"mute"}`, "empty_condition", ""},
		{unless(`"known":true`, ``), "empty_condition", ""},
		{when(`"domain":[]`), "no_value", "domain"},
		{when(`"known":true,"domain":"a.example","topic":1,"account":1,"space":1,"nature":"human"`), "too_many_facts", ""},
		{when(`"domain":[` + eleven + `]`), "too_many_values", "domain"},
		{`{"when":{"known":true},"unless":[{},{},{},{}],"level":"mute"}`, "too_many_unless", ""},
		{when(`"nature":"robot"`), "bad_value", "nature"},
		{when(`"event_change":"any"`), "bad_value", "event_change"},
		{when(`"known":"yes"`), "not_bool", "known"},
		{when(`"team":4`), "not_text", "team"},
		{when(`"person":true`), "bad_ref", "person"},
		{when(`"person":-1`), "bad_ref", "person"},
		{when(`"domain":"a@a.example"`), "bad_domain", "domain"},
		{when(`"domain":"*.example"`), "bad_domain", "domain"},
		{when(`"team":"*"`), "bad_team", "team"},
		{when(`"channel_type":"chat_1a1","event_change":"cancelled"`), "never_matches", "channel_type"},
		{when(`"team":"team-a","channel_type":"chat_1a1"`), "never_matches", "channel_type"},
		{when(`"owner_role":"cc","channel_kind":"instant_messaging"`), "never_matches", "owner_role"},
		{when(`"channel_type":"chat_1a1","owner_participates":true`), "never_matches", "owner_participates"},
		{when(`"channel_type":"agenda","channel_kind":"mailbox"`), "never_matches", "channel_kind"},
		{when(`"conversation":5,"channel_type":"agenda"`), "never_matches", "channel_type"},
		{when(`"conversation":5,"channel_kind":"social_network"`), "never_matches", "channel_kind"},
		{when(`"conversation":5,"account":9`), "never_matches", "account"},
		{when(`"conversation":5,"space":9`), "never_matches", "space"},
		{when(`"person":3,"nature":"human"`), "never_matches", "nature"},
		{unless(`"person":3`, `"person":[3,4]`), "unless_always", "person"},
		{unless(`"channel_type":"agenda"`, `"channel_kind":"calendar"`), "unless_always", "channel_kind"},
		{unless(`"event_change":"cancelled"`, `"channel_type":"agenda"`), "unless_always", "channel_type"},
		{unless(`"team":"team-a"`, `"channel_type":"canal_equipe"`), "unless_always", "channel_type"},
		{unless(`"conversation":5`, `"channel_type":"chat_1a1"`), "unless_always", "channel_type"},
		{unless(`"conversation":5`, `"channel_kind":"instant_messaging"`), "unless_always", "channel_kind"},
		{unless(`"person":3`, `"person":4`), "unless_never", "person"},
		{unless(`"team":"team-a"`, `"channel_kind":"mailbox"`), "unless_never", "channel_kind"},
	}
	for _, lang := range []string{"en", "fr"} {
		tr := mustTranslator(t, lang)
		for _, tc := range cases {
			err := checkFollowRule(tc.rule, ctx, tr)
			if err == nil {
				t.Errorf("%s: %s accepted", lang, tc.rule)
				continue
			}
			template := tr.T("msg.follow_rule." + tc.key)
			start, _, _ := strings.Cut(template, "{")
			if !strings.HasPrefix(err.Error(), start) || strings.HasPrefix(template, "msg.") ||
				!strings.Contains(err.Error(), tc.fact) {
				t.Errorf("%s: %s: want %s %s, got %q", lang, tc.rule, tc.key, tc.fact, err)
			}
		}
		if err := checkFollowRule(`{"when":{"known":true},"level":"loud"}`, ctx, tr); err == nil {
			t.Errorf("%s: unknown level accepted", lang)
		}
	}
}

func TestFollowRuleExampleAndUnknownConversation(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr := mustTranslator(t, lang)
		err := checkFollowRule(`nonsense`, FollowRuleContext{}, tr)
		if err == nil || !strings.HasSuffix(err.Error(), `{"when":{"domain":"shop.example"},"level":"mute"}`) ||
			strings.Contains(err.Error(), "{{") {
			t.Errorf("%s: %v", lang, err)
		}
		open := `{"when":{"conversation":7},"unless":[{"channel_type":"chat_1a1"}],"level":"mute"}`
		if err := checkFollowRule(open, FollowRuleContext{}, tr); err != nil {
			t.Errorf("%s: an unknown conversation implies nothing: %v", lang, err)
		}
	}
}

func TestFollowChannelTypePublicNames(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, name := range []string{"team_channel", "canal_equipe"} {
		rule, err := ParseFollowRule(`{"when":{"channel_type":"`+name+`"},"level":"mute"}`, testFollowRef, tr)
		if err != nil {
			t.Fatal(err)
		}
		if got := rule.When[FactChannelType]; len(got) != 1 || got[0].Text != "canal_equipe" { //nolint:misspell // stored type
			t.Fatalf("%s stored as %+v", name, got)
		}
		if text := FollowRuleText(rule, nil, tr); text != "mute · channel type team_channel" {
			t.Fatalf("shown as %q", text)
		}
	}
	err := checkFollowRule(`{"when":{"channel_type":"room"},"level":"mute"}`, FollowRuleContext{}, tr)
	if err == nil || !strings.Contains(err.Error(), "one_on_one_chat, group_chat, team_channel") {
		t.Fatalf("refusal: %v", err)
	}
}

func TestFollowRuleAcceptedAndCanonical(t *testing.T) {
	tr := mustTranslator(t, "en")
	first := `{"when":{"domain":["B.example","@a.example"],"nature":["human","list"]},` +
		`"unless":[{"group":1},{"group":2}],"level":"mute","priority":3}`
	second := `{"level":"watch","unless":[{"group":2},{"group":1},{"group":1}],` +
		`"when":{"nature":["list","human"],"domain":["a.example","b.example","a.example"]}}`
	keys := []string{}
	for _, text := range []string{first, second} {
		rule, err := ParseFollowRule(text, testFollowRef, tr)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateFollowConditionRule(rule, FollowRuleContext{}, tr); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, rule.TargetKey())
	}
	if keys[0] != keys[1] {
		t.Fatalf("the same rule: %q %q", keys[0], keys[1])
	}
	if err := checkFollowRule(`{"when":{"group":1},"unless":[{"group":2}],"level":"mute"}`, FollowRuleContext{}, tr); err != nil {
		t.Fatal(err)
	}
}

func followDomains(n int) string {
	values := make([]string, n)
	for i := range values {
		values[i] = `"d` + strconv.Itoa(i) + `.example"`
	}
	return strings.Join(values, ",")
}

func TestFollowValuesCapAcceptsOneHundredAndRefusesMore(t *testing.T) {
	tr := mustTranslator(t, "en")
	ctx := FollowRuleContext{}
	at := `{"when":{"domain":[` + followDomains(MaxFollowValues) + `]},"level":"mute"}`
	if err := checkFollowRule(at, ctx, tr); err != nil {
		t.Fatalf("%d distinct values refused: %v", MaxFollowValues, err)
	}
	over := `{"when":{"domain":[` + followDomains(MaxFollowValues+1) + `]},"level":"mute"}`
	if err := checkFollowRule(over, ctx, tr); err == nil {
		t.Fatalf("%d values accepted", MaxFollowValues+1)
	}
}
