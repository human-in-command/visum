package core

import (
	"slices"
	"strings"
	"testing"
)

func TestMemberLabelAndLabels(t *testing.T) {
	cases := []struct {
		person SourcePerson
		want   string
	}{
		{SourcePerson{Name: "Alex", Mail: "alex@example.com"}, "alex@example.com"},
		{SourcePerson{Name: "Alex", Mail: "alex@example.com", MailUncertain: true, AccountID: "acc-1"},
			"alex@example.com (unverified address) [acc-1]"},
		{SourcePerson{Mail: "alex@example.com", MailUncertain: true, MessagingID: "wa:123"},
			"alex@example.com (unverified address) [wa:123]"},
		{SourcePerson{Mail: "alex@example.com", MailUncertain: true},
			"alex@example.com (unverified address)"},
		{SourcePerson{Name: "Ida", AccountID: "acc-2"}, "Ida (sans adresse) [acc-2]"},                         //nolint:misspell // matches Python token
		{SourcePerson{Name: "Ida", MessagingID: "sms:+33600000001"}, "Ida (sans adresse) [sms:+33600000001]"}, //nolint:misspell // matches Python token
		{SourcePerson{}, "? (sans adresse)"},                                                                  //nolint:misspell // matches Python token
	}
	var people []SourcePerson
	var wants []string
	for _, c := range cases {
		if got := MemberLabel(c.person); got != c.want {
			t.Errorf("MemberLabel(%+v) = %q, want %q", c.person, got, c.want)
		}
		people = append(people, c.person)
		wants = append(wants, c.want)
	}
	if got := MemberLabels(people); !slices.Equal(got, wants) {
		t.Errorf("MemberLabels = %q, want %q", got, wants)
	}
}

func TestShouldConfirmMembers(t *testing.T) {
	cases := []struct {
		name     string
		action   string
		ctype    string
		ref      string
		hasChan  bool
		hasGuard bool
		want     bool
	}{
		{"message on existing group", PreflightActionMessage, ChannelTypeGroupChat, "chat-delivery", true, false, true},
		{"reaction on existing group", PreflightActionReaction, ChannelTypeGroupChat, "chat-delivery", true, false, true},
		{"group with exact-members guard", PreflightActionMessage, ChannelTypeGroupChat, "chat-delivery", true, true, false},
		{"new group pseudo-ref", PreflightActionMessage, ChannelTypeGroupChat, "chat-groupe-nouveau:2,9", true, false, false},
		{"1:1 chat", PreflightActionMessage, ChannelTypeChat1a1, "chat-daniel", true, false, false},
		{"missing channel", PreflightActionMessage, ChannelTypeGroupChat, "chat-delivery", false, false, false},
		{"mail action", PreflightActionMail, ChannelTypeGroupChat, "chat-delivery", true, false, false},
	}
	for _, c := range cases {
		if got := ShouldConfirmMembers(c.action, c.ctype, c.ref, c.hasChan, c.hasGuard); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestConfirmGroupMembers(t *testing.T) {
	tr := mustTranslator(t, "en")

	unchanged := ConfirmGroupMembers([]string{"b@example.com", "A@example.com"}, []string{"a@example.com", "B@example.com"}, tr)
	if !slices.Equal(unchanged.Confirmed, []string{"a@example.com", "b@example.com"}) ||
		unchanged.Fingerprint != SealMembers([]string{"a@example.com", "b@example.com"}) ||
		unchanged.Warning != "" {
		t.Errorf("unchanged members gave %+v", unchanged)
	}

	changed := ConfirmGroupMembers([]string{"a@example.com"}, []string{"a@example.com", "c@example.com"}, tr)
	if !slices.Equal(changed.Confirmed, []string{"a@example.com", "c@example.com"}) ||
		!strings.Contains(changed.Warning, "a@example.com, c@example.com") {
		t.Errorf("changed members gave %+v", changed)
	}

	firstTime := ConfirmGroupMembers(nil, []string{"a@example.com"}, tr)
	if firstTime.Warning != "" || firstTime.Fingerprint == "" {
		t.Errorf("first time should not warn: %+v", firstTime)
	}

	empty := ConfirmGroupMembers([]string{"a@example.com"}, nil, tr)
	if empty.Confirmed != nil || empty.Fingerprint != "" || empty.Warning != "" {
		t.Errorf("empty read should clear members: %+v", empty)
	}
}

func TestContextStringList(t *testing.T) {
	obj, _, ok := ParseConfirmContext(`{"membres_chat": ["a@example.com", 42, "b@example.com"], "empty": null}`)
	if !ok {
		t.Fatal("failed to parse test context")
	}
	if got := ContextStringList(obj, "membres_chat"); !slices.Equal(got, []string{"a@example.com", "b@example.com"}) {
		t.Errorf("ContextStringList(membres_chat) = %q", got)
	}
	if got := ContextStringList(obj, "empty"); got != nil {
		t.Errorf("ContextStringList(empty) = %q, want nil", got)
	}
	if got := ContextStringList(obj, "missing"); got != nil {
		t.Errorf("ContextStringList(missing) = %q, want nil", got)
	}
}
