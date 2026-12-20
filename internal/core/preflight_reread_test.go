package core

import (
	"slices"
	"testing"
)

func TestSplitRereadSeparatesOthersFromTheOwner(t *testing.T) {
	messages := []RereadMessage{
		{Ref: "old", ReceivedAt: "2026-10-20T09:00:00Z", Body: "before the read"},
		{Ref: "new", ReceivedAt: "2026-10-20T10:30:00Z", Body: "hello"},
		{Ref: "shown", ReceivedAt: "2026-10-20T10:31:00Z", Body: "already shown"},
		{Ref: "mine", ReceivedAt: "2026-10-20T10:32:00Z", FromOwner: true, Body: "by hand"},
		{Ref: "sent", ReceivedAt: "2026-10-20T10:33:00Z", FromOwner: true, Body: "by the application"},
	}
	got := SplitReread(messages, "2026-10-20T09:50:00Z", "2026-10-20T10:00:00Z", []string{"shown"},
		map[string]string{"old": "2026-10-20T09:01:00Z"}, []string{"sent"})
	if refs := refsOf(got.New); !slices.Equal(refs, []string{"new"}) {
		t.Fatalf("messages to show = %v, want [new]", refs)
	}
	if refs := refsOf(got.Owner); !slices.Equal(refs, []string{"mine"}) {
		t.Fatalf("owner messages = %v, want [mine]", refs)
	}
}

func TestSplitRereadShowsACollectedMessageThatEnteredLate(t *testing.T) {
	messages := []RereadMessage{{Ref: "late", ReceivedAt: "2026-10-20T09:55:00Z", Body: "received before the opening"}}
	got := SplitReread(messages, "2026-10-20T09:50:00Z", "2026-10-20T10:00:00Z", nil,
		map[string]string{"late": "2026-10-20T10:05:00Z"}, nil)
	if refs := refsOf(got.New); !slices.Equal(refs, []string{"late"}) {
		t.Fatalf("a message collected after the opening must be shown, got %v", refs)
	}
}

func refsOf(messages []RereadMessage) []string {
	refs := []string{}
	for _, m := range messages {
		refs = append(refs, m.Ref)
	}
	return refs
}

func TestRereadFromSourceKeepsWhoWroteIt(t *testing.T) {
	got := RereadFromSource([]SourceMessage{{Ref: "r1", ReceivedAt: "t", FromOwner: true, Subject: "s", Body: "b",
		Author: SourcePerson{Name: "N", Mail: "n@example.org"}}})
	want := RereadMessage{Ref: "r1", ReceivedAt: "t", FromOwner: true, Subject: "s", Body: "b", AuthorName: "N", AuthorMail: "n@example.org"}
	if len(got) != 1 || !slices.EqualFunc(got, []RereadMessage{want}, func(a, b RereadMessage) bool {
		return a.Ref == b.Ref && a.FromOwner == b.FromOwner && a.AuthorName == b.AuthorName && a.AuthorMail == b.AuthorMail &&
			a.Body == b.Body && a.Subject == b.Subject && a.ReceivedAt == b.ReceivedAt
	}) {
		t.Fatalf("conversion = %+v", got)
	}
}

func TestRereadFailureDetailCutsAtTwoHundredCharacters(t *testing.T) {
	long := ""
	for range 250 {
		long += "é"
	}
	if got := []rune(RereadFailureDetail(long)); len(got) != 200 {
		t.Fatalf("detail has %d characters, want 200", len(got))
	}
}

func TestChooseSource(t *testing.T) {
	tr := testTranslator(t)
	accounts := []Compte{{Slug: "wa1", Provider: "whatsapp", Active: true}, {Slug: "wa2", Provider: "whatsapp", Active: true},
		{Slug: "gm", Provider: "gmessages", Active: true}}
	if got, err := ChooseSource(accounts, "whatsapp", "wa2", "whatsapp", "m365", tr); err != nil || got.Account == nil || got.Account.Slug != "wa2" {
		t.Fatalf("the stored account must be chosen, got %+v %v", got, err)
	}
	if got, err := ChooseSource(accounts, "gmessages", "", "", "m365", tr); err != nil || got.Account == nil || got.Account.Slug != "gm" {
		t.Fatalf("the only account of a provider must be chosen, got %+v %v", got, err)
	}
	if _, err := ChooseSource(accounts, "whatsapp", "", "", "m365", tr); err == nil {
		t.Fatal("two accounts and none designated must be refused, never read at someone else's")
	}
	if _, err := ChooseSource(accounts, "sms_gateway", "", "", "m365", tr); err == nil {
		t.Fatal("a system with no account that is not the default must be refused")
	}
	if got, err := ChooseSource(nil, "m365", "", "", "m365", tr); err != nil || got.Account != nil || got.Provider != "m365" {
		t.Fatalf("the default connector reads without an account, got %+v %v", got, err)
	}
}

func TestRereadFromActivityNamesTheChannelAndTheCommand(t *testing.T) {
	channel := int64(4)
	title := "Team chat"
	got := RereadFromActivity([]ActivityCandidate{{ID: 12, ChannelID: &channel, ChannelTitle: &title, TrackingRef: "msg:12",
		ReceivedAt: "2026-10-20T10:30:00Z", AuthorLabel: "Nadia", Reasons: []string{ActivityReasonSamePerson}}}, "visum")
	if len(got) != 1 || got[0].Channel != "Team chat" || got[0].Command != "visum message show 12" ||
		got[0].Ref != "msg:12" || got[0].AuthorName != "Nadia" {
		t.Fatalf("conversion = %+v", got)
	}
}
