package core

import (
	"reflect"
	"testing"
	"time"
)

func TestSenderBackfillPlanSetsTheUnsetAndCorrectsTheSent(t *testing.T) {
	journal := "2026-10-16 09:58:00Z\tteams-chat\tProject Alpha\n"
	writes := ParseWriteJournal(journal)
	sent := map[string]bool{"m-sent": true}
	lines := []SenderBackfillLine{
		{ID: 1, Ref: "m-1", Sender: "", SenderSet: false, Body: "The dashboard draft is ready.",
			ReceivedAt: "2026-10-16T10:15:00Z", ChannelTitle: "Project Alpha", FromOwner: true},
		{ID: 2, Ref: "m-2", Sender: "", SenderSet: false, Body: "🤖 Assistant\nStatus sent.",
			ReceivedAt: "2026-10-16T10:01:00Z", ChannelTitle: "Project Alpha", FromOwner: true},
		{ID: 3, Ref: "m-3", Sender: "autrui", SenderSet: true, Body: "Question.",
			ReceivedAt: "2026-10-16T10:02:00Z", ChannelTitle: "Project Alpha", FromOwner: false},
		{ID: 4, Ref: "m-sent", Sender: "titulaire", SenderSet: true, Body: "Reply the app sent.",
			ReceivedAt: "2026-10-16T10:03:00Z", ChannelTitle: "Project Alpha", FromOwner: true},
		{ID: 5, Ref: "m-5", Sender: "assistant", SenderSet: true, Body: "Anything.",
			ReceivedAt: "2026-10-16T10:04:00Z", ChannelTitle: "Project Alpha", FromOwner: true},
		{ID: 6, Ref: "m-6", Sender: "", SenderSet: false, Body: "Near a traced write.",
			ReceivedAt: "2026-10-16T09:58:30Z", ChannelTitle: "Project Alpha", FromOwner: true},
	}
	plan, changes := SenderBackfillPlan(lines, sent, writes, "")
	wantPlan := []SenderBackfillChange{
		{ID: 1, Sender: SenderOwner},
		{ID: 2, Sender: SenderAgent},
		{ID: 4, Sender: SenderAgent},
		{ID: 6, Sender: SenderPresumedAgent},
	}
	if !reflect.DeepEqual(plan, wantPlan) {
		t.Fatalf("SenderBackfillPlan plan: got %+v, want %+v", plan, wantPlan)
	}
	wantChanges := map[string]int64{
		SenderOwner: 1, SenderAgent: 2, SenderPresumedAgent: 1, SenderOther: 0,
	}
	if !reflect.DeepEqual(changes, wantChanges) {
		t.Fatalf("SenderBackfillPlan changes: got %+v, want %+v", changes, wantChanges)
	}
}

func TestSenderBackfillPlanNeverOverwritesASetSender(t *testing.T) {
	lines := []SenderBackfillLine{
		{ID: 1, Ref: "m-1", Sender: "titulaire", SenderSet: true, Body: "🤖 Assistant\nwhatever",
			ReceivedAt: "2026-10-16T10:00:00Z", ChannelTitle: "Project Alpha", FromOwner: true},
	}
	plan, changes := SenderBackfillPlan(lines, map[string]bool{}, nil, "")
	if len(plan) != 0 {
		t.Fatalf("SenderBackfillPlan: a set sender must never be replanned, got %+v", plan)
	}
	for _, v := range SenderValues {
		if changes[v] != 0 {
			t.Fatalf("SenderBackfillPlan: changes must stay zeroed, got %+v", changes)
		}
	}
}

func TestMemberAttachWayNeverMatchesByName(t *testing.T) {
	ownerAddresses := map[string]bool{"nadia@example.test": true}
	cases := []struct {
		name       string
		accountRef string
		mail       string
		hasOwner   bool
		want       string
	}{
		{"noted account ref alone is certain", "acct-1", "", true, AttachWayTeam},
		{"owner address links to the owner", "", "nadia@example.test", true, AttachWayOwner},
		{"no owner row: the address falls back to identity", "", "nadia@example.test", false, AttachWayMail},
		{"unknown address links by identity", "", "camille@client.example", true, AttachWayMail},
		{"no address and no account ref: nothing can decide", "", "", true, ""},
	}
	for _, c := range cases {
		if got := MemberAttachWay(c.accountRef, c.mail, ownerAddresses, c.hasOwner); got != c.want {
			t.Fatalf("%s: MemberAttachWay(%q, %q) = %q, want %q", c.name, c.accountRef, c.mail, got, c.want)
		}
	}
}

func TestMemberFallbackReasonsCoverEveryFallbackRefusal(t *testing.T) {
	reasons := map[string]bool{}
	for _, refusals := range []struct {
		authors []int64
		owner   int64
		linked  []int64
		free    int
	}{
		{nil, 1, nil, 1},
		{[]int64{2, 3}, 1, nil, 1},
		{[]int64{2}, 1, nil, 2},
		{[]int64{2}, 1, []int64{2}, 1},
	} {
		_, reason := DecideOneToOneFallback(refusals.authors, refusals.owner, refusals.linked, refusals.free)
		reasons[reason] = true
	}
	reasons["aucun_membre_enregistre"] = true //nolint:misspell // refusal code shared with Python
	reasons["aucun_membre_libre"] = true      //nolint:misspell // refusal code shared with Python
	for reason := range reasons {
		if _, ok := MemberFallbackReasons[reason]; !ok {
			t.Fatalf("MemberFallbackReasons: %q has no catalogue message key", reason)
		}
	}
	if len(MemberFallbackReasons) != len(reasons) {
		t.Fatalf("MemberFallbackReasons: unknown extra codes: %+v", MemberFallbackReasons)
	}
}

func TestSenderBackfillPlanWithUnexplainedWriteJournal(t *testing.T) {
	t0 := time.Date(2026, 10, 16, 9, 58, 0, 0, time.UTC)
	rawWrites := ParseWriteJournal("" +
		"2026-10-16 09:58:00Z\tteams-chat\tProject Alpha\n" +
		"2026-10-16 09:58:00Z\tteams-chat\tProject Beta\n")
	sends := []TracedSend{
		{Instant: t0, ChannelTitle: "Project Alpha", Ref: "m-sent", System: "m365"},
		{Instant: t0, ChannelTitle: "Project Beta", Ref: "", System: "m365"},
	}
	writes := UnexplainedWriteJournal(rawWrites, sends)
	sent := map[string]bool{"m-sent": true}
	lines := []SenderBackfillLine{
		{ID: 1, Ref: "m-alpha-owner", Sender: "", SenderSet: false, Body: "Owner note after known send.",
			ReceivedAt: "2026-10-16T09:58:30Z", ChannelTitle: "Project Alpha", FromOwner: true},
		{ID: 2, Ref: "m-beta-doubt", Sender: "", SenderSet: false, Body: "Owner note after unknown-ref send.",
			ReceivedAt: "2026-10-16T09:58:30Z", ChannelTitle: "Project Beta", FromOwner: true},
		{ID: 3, Ref: "m-already-presumed", Sender: SenderPresumedAgent, SenderSet: true, Body: "Already stored.",
			ReceivedAt: "2026-10-16T09:58:40Z", ChannelTitle: "Project Alpha", FromOwner: true},
		{ID: 4, Ref: "m-hand-owner", Sender: SenderOwner, SenderSet: true, Body: "Set by hand.",
			ReceivedAt: "2026-10-16T09:58:45Z", ChannelTitle: "Project Beta", FromOwner: true},
	}
	plan, changes := SenderBackfillPlan(lines, sent, writes, "")
	wantPlan := []SenderBackfillChange{
		{ID: 1, Sender: SenderOwner},
		{ID: 2, Sender: SenderPresumedAgent},
	}
	if !reflect.DeepEqual(plan, wantPlan) {
		t.Fatalf("SenderBackfillPlan plan: got %+v, want %+v", plan, wantPlan)
	}
	wantChanges := map[string]int64{
		SenderOwner: 1, SenderAgent: 0, SenderPresumedAgent: 1, SenderOther: 0,
	}
	if !reflect.DeepEqual(changes, wantChanges) {
		t.Fatalf("SenderBackfillPlan changes: got %+v, want %+v", changes, wantChanges)
	}
}
