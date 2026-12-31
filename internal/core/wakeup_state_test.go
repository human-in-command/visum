package core

import (
	"slices"
	"strings"
	"testing"
)

func stateTestTranslator(t *testing.T) *Translator {
	t.Helper()
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestLatestReplyAfterIgnoresWhatPredatesTheDraft(t *testing.T) {
	replies := []ProposalReply{
		{By: "titulaire", At: "2026-10-20T08:00:00Z"},
		{By: "assistant", At: "2026-10-20T09:00:00Z"},
	}
	if got := LatestReplyAfter(replies, "2026-10-20T09:00:00Z"); got != nil {
		t.Fatalf("a reply at or before the draft must not overtake it: %+v", got)
	}
	if LatestReplyAfter(nil, "2026-10-20T09:00:00Z") != nil {
		t.Fatal("no reply, no overtaking")
	}
	replies = append(replies, ProposalReply{By: "titulaire", At: "2026-10-20T10:00:00Z"},
		ProposalReply{By: "assistant", At: "2026-10-20T11:00:00Z"})
	if got := LatestReplyAfter(replies, "2026-10-20T09:00:00Z"); got == nil || got.By != "assistant" {
		t.Fatalf("the latest reply after the draft wins: %+v", got)
	}
}

func TestProposalOvertakenRefusals(t *testing.T) {
	tr := stateTestTranslator(t)
	if overtaken, note := ProposalOvertaken(nil, "chat_1a1", "", 7, 0, KeyCaller{}, tr); overtaken || note != "" {
		t.Fatalf("no reply says nothing: %v %q", overtaken, note)
	}
	reply := &ProposalReply{By: "titulaire", At: "2026-10-20T10:00:00Z"}
	overtaken, note := ProposalOvertaken(reply, "chat_1a1", "20 Oct 12:00", 7, 0, KeyCaller{}, tr)
	if !overtaken || !strings.Contains(note, "7") || !strings.Contains(note, "20 Oct 12:00") {
		t.Fatalf("an answer in a private conversation overtakes the draft: %v %q", overtaken, note)
	}
	for _, kind := range []string{"chat_groupe", "canal_equipe"} {
		overtaken, note := ProposalOvertaken(reply, kind, "20 Oct 12:00", 7, 0, KeyCaller{}, tr)
		if overtaken {
			t.Errorf("%s: an answer in a group never concludes that the draft is overtaken", kind)
		}
		if note == "" {
			t.Errorf("%s: the fact is still said", kind)
		}
	}
	sender := KeyCaller{ID: 3, Role: RoleSender}
	if _, note := ProposalOvertaken(reply, "chat_1a1", "20 Oct 12:00", 7, 0, sender, tr); strings.Contains(note, "proposal drop") {
		t.Errorf("a key that may not drop the draft is given no command: %q", note)
	}
	if ProposalStateKey(false) != "proposition_ouverte" || ProposalStateKey(true) != "proposition_depassee" {
		t.Fatal("state keys")
	}
}

func TestMeetingStateFieldsSaysOneMeetingOnce(t *testing.T) {
	tr := stateTestTranslator(t)
	subject, at := "Weekly", "2026-10-21T09:00:00+02:00"
	same := &StateMeeting{ID: 4, Subject: &subject, At: &at}
	keys := func(fields []Field) []string {
		out := make([]string, len(fields))
		for i, f := range fields {
			out[i] = f.Key
		}
		return out
	}
	if got := keys(MeetingStateFields(same, same, tr)); !slices.Equal(got, []string{"rendez_vous_a_deux"}) {
		t.Fatalf("the same meeting is said once, as the one of two: %v", got)
	}
	other := &StateMeeting{ID: 5}
	if got := keys(MeetingStateFields(same, other, tr)); !slices.Equal(got, []string{"prochain_rendez_vous", "rendez_vous_a_deux"}) {
		t.Fatalf("two meetings keep their order: %v", got)
	}
	if len(MeetingStateFields(nil, nil, tr)) != 0 {
		t.Fatal("no meeting, no key")
	}
}

func TestToCheckRefusals(t *testing.T) {
	ruleOne := int64(1)
	target := LearningSignalTarget{RuleID: &ruleOne}
	now := "2026-10-20T12:00:00Z"
	until := "2026-10-25T00:00:00Z"
	showable := LearningSignal{Key: "rule:misfollowed:1", Score: 5, Target: target}
	if _, ok := LearningRuleSignalToShow([]LearningSignal{showable}, []int64{1}, map[string]LearningSignalTracking{
		showable.Key: {State: "emis", Until: &until}}, now); ok {
		t.Error("a signal postponed past now is not shown")
	}
	unused := LearningSignal{Key: "rule:unused:1", Score: 9, Target: target}
	if _, ok := LearningRuleSignalToShow([]LearningSignal{unused}, []int64{1}, nil, now); ok {
		t.Error("a kind the block never shows stays out")
	}
	if _, ok := LearningRuleSignalToShow([]LearningSignal{showable}, nil, nil, now); ok {
		t.Error("a signal about a rule that was not shown stays out")
	}
	line := ToCheckLine(LearningSignal{Key: "rule:misfollowed:1", Title: "T", Reason: "R", Action: "A"}, stateTestTranslator(t))
	if !strings.Contains(line, "rule:misfollowed:1") || !strings.Contains(line, "90") {
		t.Fatalf("line %q", line)
	}
}
