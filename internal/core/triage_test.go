// Pure unit tests of the derived processing state (ported from the triage cases of
// tests/test_services_lecture.py and tests/test_cases_triage.py): precedence of proposal, explicit
// status, case, urgency, follow-up level and code defaults, terminal closures, coverage by a reply.
package core

import "testing"

func triageMsg(status string) TriageMessage {
	return TriageMessage{
		ID: 7, Status: status, ReceivedAt: "2026-10-20T08:00:00Z",
		Sender: "autrui", HasSender: true, AuthorName: "Nadia Essai",
		AuthorMail: "nadia.essai@fixture.example", AuthorNature: "humain",
		Urgency: "aucune",
	}
}

func TestRecipientRole(t *testing.T) {
	owners := []string{"Owner@Fixture.Example"}
	recipients := []MessageRecipient{
		{Mail: "nadia@fixture.example", Role: "to"},
		{Mail: "owner@fixture.example", Role: "cc"},
	}
	if got := RecipientRole(recipients, owners); got != "cc" {
		t.Fatalf("cc expected, got %q", got)
	}
	recipients[1].Role = "to"
	if got := RecipientRole(recipients, owners); got != "to" {
		t.Fatalf("to expected, got %q", got)
	}
	if got := RecipientRole(nil, owners); got != "" {
		t.Fatalf("empty expected, got %q", got)
	}
}

func TestReasonIDs(t *testing.T) {
	if id, ok := BurstSendIDFromReason("burst_of_send #12"); !ok || id != 12 {
		t.Fatalf("burst send: %d %v", id, ok)
	}
	if id, ok := CaseIDFromReason("case_closed #3"); !ok || id != 3 {
		t.Fatalf("case: %d %v", id, ok)
	}
	if id, ok := CoveringIDFromReason("covered_by_reply #9"); !ok || id != 9 {
		t.Fatalf("covering: %d %v", id, ok)
	}
	if _, ok := BurstSendIDFromReason("something else #9"); ok {
		t.Fatal("an unrelated reason must name no send")
	}
}

func TestProcessingStateOwnerNoteAndOwnMessage(t *testing.T) {
	m := triageMsg("nouveau")
	m.Sender = "titulaire"
	ctx := TriageContext{ChannelType: "notes"}
	if got := ProcessingStateOf(m, nil, ctx); got.State != StateToHandle || got.Cause != "owner_note" {
		t.Fatalf("owner note: %+v", got)
	}
	ctx.ChannelType = "chat_1a1"
	if got := ProcessingStateOf(m, nil, ctx); got.State != StateHandledByOwner || got.Cause != "own_message" {
		t.Fatalf("own message: %+v", got)
	}
	m.Sender = "assistant"
	if got := ProcessingStateOf(m, nil, ctx); got.State != StateHandledAuto {
		t.Fatalf("agent message must read handled auto: %+v", got)
	}
}

func TestProcessingStateProposalAndExplicit(t *testing.T) {
	m := triageMsg("propose")
	if got := ProcessingStateOf(m, nil, TriageContext{}); got.State != StateToValidate || got.Cause != "proposal" {
		t.Fatalf("proposal: %+v", got)
	}
	m = triageMsg("a_repondre")
	m.StatusBy = ptr("titulaire")
	if got := ProcessingStateOf(m, nil, TriageContext{}); got.State != StateToHandle || got.Cause != "explicit_to_reply" {
		t.Fatalf("explicit to reply: %+v", got)
	}
	m = triageMsg("a_lire")
	m.StatusBy = ptr("code")
	got := ProcessingStateOf(m, nil, TriageContext{Known: map[int64]bool{}})
	if got.Cause == "explicit_to_read" {
		t.Fatalf("a status written by code is not explicit: %+v", got)
	}
}

func TestProcessingStateTerminal(t *testing.T) {
	ctx := TriageContext{SendModes: map[int64]string{4: "auto"}}
	cases := []struct {
		reason string
		state  string
		cause  string
	}{
		{"covered_by_reply #9", StateHandledByOwner, "covered_by_reply"},
		{"case_closed #3", StateClosed, "case_closed"},
		{"burst_of_send #4", StateHandledAuto, "burst_of_send"},
		{"seen_per_owner", StateClosed, "seen_per_owner"},
	}
	for _, tc := range cases {
		m := triageMsg("clos")
		m.StatusReason = tc.reason
		got := ProcessingStateOf(m, nil, ctx)
		if got.State != tc.state || got.Cause != tc.cause {
			t.Fatalf("%s: got %+v", tc.reason, got)
		}
	}
	m := triageMsg("clos")
	m.StatusBy = ptr("code")
	if got := ProcessingStateOf(m, nil, ctx); got.Cause != "closed_by_code" {
		t.Fatalf("closed by code: %+v", got)
	}
	m = triageMsg("envoye")
	if got := ProcessingStateOf(m, nil, TriageContext{SendModesByMessage: map[int64]string{7: "auto"}}); got.State != StateHandledAuto || got.Cause != "sent" {
		t.Fatalf("sent auto: %+v", got)
	}
}

func TestProcessingStateCaseEchoAndBareMeeting(t *testing.T) {
	m := triageMsg("nouveau")
	m.CaseID = ptr(int64(5))
	m.CaseState = "ouvert"
	got := ProcessingStateOf(m, nil, TriageContext{})
	if got.Cause != "case" || got.CaseID == nil || *got.CaseID != 5 || got.CaseState != "ouvert" {
		t.Fatalf("case: %+v", got)
	}
	m = triageMsg("nouveau")
	got = ProcessingStateOf(m, nil, TriageContext{EchoOf: ptr(int64(11))})
	if got.State != StateInformational || got.Cause != "notification_echo" || got.EchoOf == nil || *got.EchoOf != 11 {
		t.Fatalf("notification repeat: %+v", got)
	}
	m = triageMsg("nouveau")
	m.MeetingResponse = "accepted"
	got = ProcessingStateOf(m, nil, TriageContext{ChannelType: "conversation_mail", Level: "urgent"})
	if got.State != StateInformational || got.Cause != "meeting_response" {
		t.Fatalf("bare meeting answer beats urgency: %+v", got)
	}
}

func TestProcessingStateUrgencyAndLevels(t *testing.T) {
	m := triageMsg("nouveau")
	m.Urgency = "immediate"
	got := ProcessingStateOf(m, nil, TriageContext{})
	if got.State != StateToHandle || got.Cause != "urgent" || got.Level != "urgent" || !got.HasLevel {
		t.Fatalf("stored urgency: %+v", got)
	}
	m = triageMsg("nouveau")
	got = ProcessingStateOf(m, nil, TriageContext{Level: "mute"})
	if got.State != StateInformational || got.Cause != "mute" || got.Level != "mute" {
		t.Fatalf("mute level: %+v", got)
	}
	got = ProcessingStateOf(m, nil, TriageContext{Level: "watch"})
	if got.State != StateToRead || got.Cause != "watch" {
		t.Fatalf("watch level: %+v", got)
	}
}

func TestProcessingStateDefaults(t *testing.T) {
	ctx := TriageContext{ChannelType: "conversation_mail", Known: map[int64]bool{}}
	m := triageMsg("nouveau")
	m.AuthorNature = "machine"
	if got := ProcessingStateOf(m, nil, ctx); got.State != StateInformational || got.Cause != "automated_sender" {
		t.Fatalf("automated sender: %+v", got)
	}
	// visum#687: a declared list is automated, a technical-looking address alone is not.
	m = triageMsg("nouveau")
	m.AuthorNature = "liste" //nolint:misspell // stored nature, shared with Python
	if got := ProcessingStateOf(m, nil, ctx); got.State != StateInformational || got.Cause != "automated_sender" {
		t.Fatalf("declared list: %+v", got)
	}
	m = triageMsg("nouveau")
	m.AuthorMail = "no-reply@example.com"
	if got := ProcessingStateOf(m, nil, ctx); got.Cause == "automated_sender" || got.State == StateInformational {
		t.Fatalf("technical address must stay a person: %+v", got)
	}
	m = triageMsg("nouveau")
	m.OwnerRole = "cc"
	if got := ProcessingStateOf(m, nil, ctx); got.State != StateInformational || got.Cause != "copy_unknown_sender" {
		t.Fatalf("copy from unknown: %+v", got)
	}
	ctx.Known = map[int64]bool{42: true}
	m.AuthorPersonID = ptr(int64(42))
	if got := ProcessingStateOf(m, nil, ctx); got.State != StateToRead || got.Cause != "copy" {
		t.Fatalf("copy from known: %+v", got)
	}
	m.OwnerRole = ""
	if got := ProcessingStateOf(m, nil, ctx); got.State != StateToHandle || got.Cause != "known_sender" {
		t.Fatalf("known sender: %+v", got)
	}
	m = triageMsg("nouveau")
	got := ProcessingStateOf(m, nil, TriageContext{ChannelType: "chat_1a1", Known: map[int64]bool{}})
	if got.Cause != "first_contact" || got.Level != "follow" {
		t.Fatalf("first contact in 1a1: %+v", got)
	}
	got = ProcessingStateOf(m, nil, TriageContext{ChannelType: "conversation_mail", Known: map[int64]bool{}})
	if got.Cause != "first_contact" || got.Level != "checkpoint" {
		t.Fatalf("first contact by mail: %+v", got)
	}
}

func TestProcessingStateCoveredByOwnerReply(t *testing.T) {
	m := triageMsg("nouveau")
	reply := triageMsg("nouveau")
	reply.ID = 8
	reply.Sender = "titulaire"
	reply.ReceivedAt = "2026-10-20T09:00:00Z"
	ctx := TriageContext{ChannelType: "chat_1a1", Known: map[int64]bool{}}
	got := ProcessingStateOf(m, []TriageMessage{reply}, ctx)
	if got.State != StateToConfirm || got.Cause != "owner_reply" || got.CoveredBy == nil || *got.CoveredBy != 8 {
		t.Fatalf("covered by reply: %+v", got)
	}
	// A status set after the reply is the agent's decision: no cover any more.
	m.StatusBy = ptr("assistant")
	m.StatusAt = "2026-10-20T10:00:00Z"
	got = ProcessingStateOf(m, []TriageMessage{reply}, ctx)
	if got.State == StateToConfirm {
		t.Fatalf("a decision after the reply must win: %+v", got)
	}
}

func TestCoverageGroupInterleaved(t *testing.T) {
	m := triageMsg("nouveau")
	m.AuthorPersonID = ptr(int64(1))
	other := triageMsg("nouveau")
	other.ID = 9
	other.AuthorPersonID = ptr(int64(2))
	other.ReceivedAt = "2026-10-20T08:30:00Z"
	reply := triageMsg("nouveau")
	reply.ID = 10
	reply.Sender = "titulaire"
	reply.ReceivedAt = "2026-10-20T08:45:00Z"
	got, ok := Coverage(m, []TriageMessage{other, reply}, "chat_groupe")
	if !ok || got.Cause != "group_interleaved" || got.CoveringID != 10 {
		t.Fatalf("interleaved: %+v ok=%v", got, ok)
	}
}

func TestUrgencyActive(t *testing.T) {
	m := triageMsg("nouveau")
	m.Urgency = "point"
	m.FollowRuleID = ptr(int64(3))
	m.ChannelType = "agenda"
	rules := []FollowRule{{ID: ptr(int64(3)), Axis: "event_change", Level: "follow"}}
	if got := UrgencyActive(m, "", rules); got != "aucune" {
		t.Fatalf("a follow rule no longer carries point urgency: %q", got)
	}
	if got := UrgencyActive(m, "checkpoint", rules); got != "point" {
		t.Fatalf("checkpoint level keeps point urgency: %q", got)
	}
	rules[0].Level = "checkpoint"
	if got := UrgencyActive(m, "", rules); got != "point" {
		t.Fatalf("the same rule at checkpoint level keeps it: %q", got)
	}
	m2 := triageMsg("nouveau")
	m2.Urgency = "aucune"
	if got := UrgencyActive(m2, "urgent", rules); got != "aucune" {
		t.Fatalf("no stored urgency stays none: %q", got)
	}
}

func TestCountStatesHasEveryState(t *testing.T) {
	counts := CountStates([]ProcessingState{{State: StateToHandle}, {State: StateToHandle}})
	if len(counts) != len(TriageStates) || counts[StateToHandle] != 2 || counts[StateClosed] != 0 {
		t.Fatalf("counts: %v", counts)
	}
}

func TestBareMeetingResponseBySubject(t *testing.T) {
	m := triageMsg("nouveau")
	m.ChannelType = "conversation_mail"
	m.Subject = "Accepted: quarterly budget"
	if !IsBareMeetingResponse(m) {
		t.Fatal("a bare accepted answer by subject must be recognized")
	}
	m.Subject = "Accepted: quarterly budget"
	m.Body = "Thanks, one comment follows."
	if IsBareMeetingResponse(m) {
		t.Fatal("an answer with a comment is an ordinary message")
	}
}

func TestFollowRuleLabelTargetWinsInOrder(t *testing.T) {
	rule := FollowRule{ID: ptr(int64(2)), Axis: "sender", Target: "fixture.example",
		PersonID: ptr(int64(9)), AccountID: ptr(int64(4))}
	label := rule.Label()
	if label.Target.Kind != ValueInt || label.Target.Int != 4 {
		t.Fatalf("account wins last: %+v", label.Target)
	}
}

func TestSettledByReplyTextNamesTheCoveringReply(t *testing.T) {
	if got := SettledByReplyText(201); got != "settled_by_reply #201" {
		t.Fatalf("text: %q", got)
	}
}
