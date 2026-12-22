package core

import (
	"slices"
	"strings"
	"testing"
)

func TestCalendarContradiction(t *testing.T) {
	tr := mustTranslator(t, "en")
	refused := map[string][]string{
		AgendaDecisionAttending:   {CalendarAnswerDecline},
		AgendaDecisionSkipNoReply: {CalendarAnswerAccept, CalendarAnswerDecline, CalendarAnswerTentative},
		AgendaDecisionDeclining:   {CalendarAnswerAccept, CalendarAnswerTentative},
		AgendaDecisionDelegating:  {CalendarAnswerAccept, CalendarAnswerTentative},
		AgendaDecisionToDecide:    {CalendarAnswerAccept, CalendarAnswerDecline, CalendarAnswerTentative},
		AgendaDecisionTentative:   {CalendarAnswerAccept, CalendarAnswerDecline},
		AgendaDecisionCalledOff:   {CalendarAnswerAccept, CalendarAnswerDecline, CalendarAnswerTentative},
	}
	for decision, answers := range refused {
		for _, answer := range CalendarAnswers {
			got := CalendarContradiction(CalendarReply, answer, &AgendaDecision{ID: 3, Decision: decision, Source: AgendaDecisionOwnerSource}, tr)
			if (got != "") != slices.Contains(answers, answer) {
				t.Errorf("%s, answer %s: %q", decision, answer, got)
			}
			if got != "" {
				checkSentence(t, decision, got)
			}
			// A note of the assistant binds nobody, but for a meeting that is called off.
			got = CalendarContradiction(CalendarReply, answer, &AgendaDecision{ID: 3, Decision: decision, Source: "assistant"}, tr)
			if (got != "") != (decision == AgendaDecisionCalledOff) {
				t.Errorf("note of the assistant, %s, answer %s: %q", decision, answer, got)
			}
		}
	}
	attending := &AgendaDecision{ID: 3, Decision: AgendaDecisionAttending, Source: AgendaDecisionOwnerSource, Reason: strPtr("key client")}
	const want = `The owner decided "The owner is attending" — key client (decision #3): replying "decline" contradicts it; expected reply: accept or tentative`
	if got := CalendarContradiction(CalendarReply, CalendarAnswerDecline, attending, tr); got != want {
		t.Errorf("contradiction %q, want %q", got, want)
	}
	if CalendarContradiction(CalendarReply, "", attending, tr) == "" {
		t.Error("an answer nobody knows does not contradict the owner")
	}
	if CalendarContradiction(CalendarDelete, "", attending, tr) != "" || CalendarContradiction(CalendarReply, CalendarAnswerAccept, nil, tr) != "" {
		t.Error("a contradiction without a reply or without a decision")
	}
}

func TestCalendarCommitmentOf(t *testing.T) {
	block, meeting := &AgendaEvent{Block: true}, &AgendaEvent{IsOrganizer: true}
	attending := &AgendaDecision{Decision: AgendaDecisionAttending, Source: AgendaDecisionOwnerSource}
	noted := &AgendaDecision{Decision: AgendaDecisionAttending, Source: "assistant"}
	ida := []CalendarInvitee{{"ida@example.com", InviteeRequired}}
	for _, c := range []struct {
		name     string
		write    CalendarWrite
		decision *AgendaDecision
		event    *AgendaEvent
		want     string
	}{
		{"accept", CalendarWrite{Operation: CalendarReply, Answer: CalendarAnswerAccept}, nil, nil, CommitmentYes},
		{"maybe", CalendarWrite{Operation: CalendarReply, Answer: CalendarAnswerTentative}, nil, nil, CommitmentYes},
		{"unknown answer", CalendarWrite{Operation: CalendarReply, Answer: "x"}, nil, nil, CommitmentYes},
		{"decline", CalendarWrite{Operation: CalendarReply, Answer: CalendarAnswerDecline}, nil, nil, CommitmentNo},
		{"decline what they attend", CalendarWrite{Operation: CalendarReply, Answer: CalendarAnswerDecline}, attending, nil, CommitmentYes},
		{"decline what the assistant noted", CalendarWrite{Operation: CalendarReply, Answer: CalendarAnswerDecline}, noted, nil, CommitmentNo},
		{"block", CalendarWrite{Operation: CalendarCreate}, nil, nil, CommitmentYes},
		{"free block", CalendarWrite{Operation: CalendarCreate, Fields: CalendarFields{ShownAs: strPtr("free")}}, nil, nil, CommitmentYes},
		{"meeting", CalendarWrite{Operation: CalendarMeeting, Fields: CalendarFields{Invitees: ida}}, nil, nil, CommitmentYes},
		{"meeting of nobody", CalendarWrite{Operation: CalendarMeeting}, nil, nil, CommitmentYes},
		{"new start", CalendarWrite{Operation: CalendarModify, Fields: CalendarFields{Start: strPtr("x")}}, nil, block, CommitmentYes},
		{"new end", CalendarWrite{Operation: CalendarModify, Fields: CalendarFields{End: strPtr("x")}}, nil, block, CommitmentYes},
		{"shown otherwise", CalendarWrite{Operation: CalendarModify, Fields: CalendarFields{ShownAs: strPtr("free")}}, nil, block, CommitmentYes},
		{"whole day", CalendarWrite{Operation: CalendarModify, Fields: CalendarFields{AllDay: boolPtr(false)}}, nil, block, CommitmentYes},
		{"new place", CalendarWrite{Operation: CalendarModify, Fields: CalendarFields{Location: strPtr("x")}}, nil, block, CommitmentNo},
		{"delete a block", CalendarWrite{Operation: CalendarDelete}, nil, block, CommitmentNo},
		{"delete a meeting", CalendarWrite{Operation: CalendarDelete}, nil, meeting, CommitmentNo},
		{"unknown operation", CalendarWrite{Operation: "move"}, nil, nil, CommitmentYes},
		{"nothing filled in", CalendarWrite{}, nil, nil, CommitmentYes},
	} {
		got := CalendarCommitmentOf(c.write, c.decision, c.event, mustTranslator(t, "en"))
		if got.Required != c.want {
			t.Errorf("%s: %+v, want %q", c.name, got, c.want)
		}
		checkSentence(t, c.name, got.Reason)
	}
}

func TestCalendarModeFor(t *testing.T) {
	tr := mustTranslator(t, "en")
	block, meeting, rule := &AgendaEvent{Block: true}, &AgendaEvent{IsOrganizer: true}, ptr(int64(4))
	for _, c := range []struct {
		name, send            string
		rule                  *int64
		commitment, operation string
		event                 *AgendaEvent
		want                  string
	}{
		{"no rule, commits", SendAuto, nil, CommitmentYes, CalendarReply, nil, SendNever},
		{"no rule, does not commit", SendAuto, nil, CommitmentNo, CalendarReply, nil, SendProposal},
		{"no rule, commitment not known", SendAuto, nil, "", CalendarReply, nil, SendNever},
		{"rule", SendAuto, rule, CommitmentYes, CalendarReply, nil, SendAuto},
		{"rule, block", SendAuto, rule, CommitmentNo, CalendarDelete, block, SendAuto},
		{"rule, meeting deleted", SendAuto, rule, CommitmentNo, CalendarDelete, meeting, SendProposal},
		{"rule, meeting modified", SendAuto, rule, CommitmentNo, CalendarModify, meeting, SendProposal},
		{"rule, event not known", SendAuto, rule, CommitmentNo, CalendarModify, nil, SendProposal},
		{"rule that refuses", SendNever, rule, CommitmentNo, CalendarModify, meeting, SendNever},
	} {
		before := SendMode{Send: c.send, RuleID: c.rule, Explanation: []string{"first"}}
		got := CalendarModeFor(before, c.commitment, c.operation, c.event, tr)
		if got.Send != c.want || before.Send != c.send || len(before.Explanation) != 1 {
			t.Errorf("%s: %+v, want %q", c.name, got, c.want)
		}
		if changed := c.rule == nil || c.want != c.send; changed != (len(got.Explanation) > 1) {
			t.Errorf("%s: explanation %q", c.name, got.Explanation)
		}
	}
}

func TestCalendarCommitmentRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	yes, no := CalendarCommitment{Required: CommitmentYes, Reason: "commits"}, CalendarCommitment{Required: CommitmentNo, Reason: "does not"}
	blocking := func(code string) PreflightAlert {
		return PreflightAlert{Code: code, Severity: AlertBlocking, Text: "blocked"}
	}
	for _, c := range []struct {
		name       string
		declared   string
		commitment CalendarCommitment
		want       []string
	}{
		{"declared", CommitmentYes, yes, nil}, {"declared for nothing", CommitmentYes, no, nil}, {"none", CommitmentNo, no, nil},
		{"not declared", CommitmentNo, yes, []string{CodeUndeclaredCommitment}}, {"declared as nothing", "", yes, []string{CodeUndeclaredCommitment}},
		{"commitment not known", CommitmentNo, CalendarCommitment{Reason: "?"}, []string{CodeUndeclaredCommitment}},
	} {
		checkRefusals(t, "opening, "+c.name, CalendarOpeningRefusals(c.declared, c.commitment, tr), c.want...)
		checkRefusals(t, "write, "+c.name, CalendarAlertRefusals(nil, c.declared, c.commitment, tr), c.want...)
	}
	alerts := []PreflightAlert{blocking(alertCodeEvenementAnnule), blocking(alertCodeTitulaireOrganisateur), blocking(alertCodeEvenementBloc), blocking(alertCodePasUnBloc),
		blocking(alertCodeDecisionContraire), blocking("new_one"), {Code: "engagement", Severity: AlertAttention, Text: "read"}, {Code: "odd", Severity: "", Text: "odd"}}
	checkRefusals(t, "alerts", CalendarAlertRefusals(alerts, CommitmentNo, no, tr), CodeAgendaEventCancelled, CodeAgendaOwnerOrganizes,
		CodeAgendaEventIsBlock, CodeAgendaNotABlock, CodeAgendaDecisionOpposite, CodePreflightBlockingAlert, CodePreflightBlockingAlert)
}

func TestCalendarAlerts(t *testing.T) {
	tr := mustTranslator(t, "en")
	no := CalendarCommitment{Required: CommitmentNo, Reason: "does not"}
	ida := CalendarInvitee{"ida@example.com", InviteeRequired}
	reply := CalendarWrite{Operation: CalendarReply, EventRef: "e", Answer: CalendarAnswerDecline}
	overlap := []AgendaOverlap{{Event: agendaEvent(1, "2026-11-06T13:00:00Z", "2026-11-06T14:00:00Z"), Minutes: 30}}
	others := []AgendaAttendee{{Name: "Me", IsOwner: true}, {Name: "Ida"}, {}}
	for _, c := range []struct {
		name      string
		context   CalendarContext
		want      []string
		questions int
	}{
		{"decline", CalendarContext{Write: reply, Event: &AgendaEvent{}, Commitment: no}, nil, 0},
		{"cancelled event", CalendarContext{Write: reply, Event: &AgendaEvent{Cancelled: true}, Commitment: no}, []string{"evenement_annule bloquant"}, 0},
		{"reply to their own meeting", CalendarContext{Write: reply, Event: &AgendaEvent{IsOrganizer: true, Block: true}, Commitment: no}, []string{"titulaire_organisateur bloquant"}, 0},
		{"reply to a block", CalendarContext{Write: reply, Event: &AgendaEvent{Block: true}, Commitment: no}, []string{"evenement_bloc bloquant"}, 0},
		{"modify a meeting of somebody else", CalendarContext{Write: CalendarWrite{Operation: CalendarModify}, Event: &AgendaEvent{}, Commitment: no}, []string{"pas_un_bloc bloquant"}, 0},
		{"delete no known event", CalendarContext{Write: CalendarWrite{Operation: CalendarDelete}, Commitment: no}, []string{"pas_un_bloc bloquant"}, 0},
		{"delete a block", CalendarContext{Write: CalendarWrite{Operation: CalendarDelete}, Event: &AgendaEvent{Block: true}, Attendees: others[:1], Commitment: no}, nil, 0},
		{"delete a meeting with people", CalendarContext{Write: CalendarWrite{Operation: CalendarDelete}, Event: &AgendaEvent{IsOrganizer: true}, Attendees: others, Commitment: no}, []string{"cancels_for_attendees attention"}, 0},
		{"modify a meeting with people", CalendarContext{Write: CalendarWrite{Operation: CalendarModify}, Event: &AgendaEvent{IsOrganizer: true}, Attendees: others, Commitment: no}, []string{"updates_for_attendees attention"}, 0},
		{"against the owner", CalendarContext{Write: reply, Event: &AgendaEvent{}, Commitment: no,
			Decision: &AgendaDecision{ID: 3, Decision: AgendaDecisionAttending, Source: AgendaDecisionOwnerSource}}, []string{"decision_contraire bloquant"}, 0},
		{"as the owner said", CalendarContext{Write: reply, Event: &AgendaEvent{}, Commitment: no,
			Decision: &AgendaDecision{ID: 3, Decision: AgendaDecisionDeclining, Source: AgendaDecisionOwnerSource}}, []string{"decision_en_cours info"}, 0},
		{"commitment nobody filled in", CalendarContext{Write: reply, Event: &AgendaEvent{}, Commitment: CalendarCommitment{Reason: "?"}}, []string{"engagement attention"}, 0},
		{"overlap", CalendarContext{Write: reply, Event: &AgendaEvent{}, Commitment: no, Committed: overlap, Lifted: overlap}, []string{"conflit_engage attention", "conflit_leve info"}, 1}, //nolint:misspell // test data in the words the code stores
		{"overlap the owner settled", CalendarContext{Write: reply, Event: &AgendaEvent{}, Commitment: no, Committed: overlap,
			Decision: &AgendaDecision{ID: 3, Decision: AgendaDecisionDeclining, Source: AgendaDecisionOwnerSource}}, []string{"conflit_engage attention", "decision_en_cours info"}, 0}, //nolint:misspell // test data in the words the code stores
		{"meeting", CalendarContext{Write: CalendarWrite{Operation: CalendarMeeting, Fields: CalendarFields{Invitees: []CalendarInvitee{ida}, Teams: boolPtr(true)}}, Commitment: no}, []string{"convocation attention"}, 0},
		{"meeting with a stranger, no link", CalendarContext{Write: CalendarWrite{Operation: CalendarMeeting, Fields: CalendarFields{Invitees: []CalendarInvitee{ida}}},
			Commitment: no, Outside: []CalendarInvitee{ida}}, []string{"convocation attention", "invites_hors_domaine attention", "sans_lien_teams info"}, 0},
		{"linked block", CalendarContext{Write: reply, Event: &AgendaEvent{}, Commitment: no, LinkedBlock: &LinkedEvent{ID: 8}}, []string{"bloc_lie info"}, 0},
		{"linked invitations", CalendarContext{Write: CalendarWrite{Operation: CalendarDelete}, Event: &AgendaEvent{Block: true}, Commitment: no,
			LinkedInvitations: []LinkedEvent{{ID: 8, Subject: "S", Answer: "accepted"}, {ID: 9}}}, []string{"bloc_lie_a_invitation info"}, 0},
	} {
		alerts, questions := CalendarAlerts(c.context, parisZone(t), tr)
		if got := alertNames(alerts); !slices.Equal(got, c.want) || len(questions) != c.questions {
			t.Errorf("%s: alerts %q, questions %q", c.name, got, questions)
		}
		for _, alert := range alerts {
			checkSentence(t, c.name, alert.Text)
		}
	}
}

// TestCalendarAlertTexts holds the sentences Python writes for the same invitation.
func TestCalendarAlertTexts(t *testing.T) {
	tr := mustTranslator(t, "en")
	budget, untitled := agendaEvent(1, "2026-11-06T13:00:00Z", "2026-11-06T14:00:00Z"), agendaEvent(2, "2026-11-06T13:00:00Z", "2026-11-06T14:00:00Z")
	budget.Subject = strPtr("Budget")
	write := CalendarWrite{Operation: CalendarReply, EventRef: "e", Answer: CalendarAnswerAccept}
	alerts, questions := CalendarAlerts(CalendarContext{
		Write: write, Event: &AgendaEvent{}, Attendees: []AgendaAttendee{{Name: "Ida", Labels: []string{"client"}}},
		Committed:  []AgendaOverlap{{Event: budget, Minutes: 30}, {Event: untitled, Minutes: 5}},
		Decision:   &AgendaDecision{ID: 3, Decision: AgendaDecisionToDecide, Source: "assistant"},
		Commitment: CalendarCommitmentOf(write, nil, nil, tr), LinkedBlock: &LinkedEvent{ID: 8},
	}, parisZone(t), tr)
	want := []string{
		"COMMITS THE OWNER: accepting or replying tentative commits the owner's attendance; `--commitment yes` is only accepted under a mandate that covers it",
		"attendees to note: Ida (client)",
		`this action would commit an overlap with: "Budget" (14:00, 30 min); "untitled" (14:00, 5 min)`,
		"current decision #3: to be decided by the owner (assistant) — assistant note, not an owner decision",
		`block #8 "untitled" is linked to this invitation (to propose for removal once the invitation is accepted)`,
	}
	got := []string{}
	for _, alert := range alerts {
		got = append(got, alert.Text)
	}
	if !slices.Equal(got, want) {
		t.Errorf("alerts:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	const question = `Conflict with "Budget" (14:00, 30 min), "untitled" (14:00, 5 min): what is the owner's decision (attending / declining / delegating / not attending without replying)?`
	if !slices.Equal(questions, []string{question}) {
		t.Errorf("questions %q", questions)
	}
}
