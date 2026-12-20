package core

import (
	"errors"
	"strings"
	"testing"
)

func TestDecisionSourceOf(t *testing.T) {
	for _, c := range []struct {
		asked    string
		approval bool
		want     string
	}{
		{"", false, AgendaDecisionAssistantSource},
		{"", true, AgendaDecisionOwnerSource},
		{AgendaDecisionAssistantSource, true, AgendaDecisionAssistantSource},
		{AgendaDecisionOwnerSource, false, AgendaDecisionOwnerSource},
	} {
		if got := DecisionSourceOf(c.asked, c.approval); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestDecisionNeedsApprovalAndCalledOffIsANote(t *testing.T) {
	tr := mustTranslator(t, "en")
	if CheckDecisionApproval(AgendaDecisionOwnerSource, false, tr) == nil {
		t.Error("a note said by the owner needs an approval")
	}
	if CheckDecisionApproval(AgendaDecisionOwnerSource, true, tr) != nil || CheckDecisionApproval(AgendaDecisionAssistantSource, false, tr) != nil {
		t.Error("a backed note, and a note of the assistant, need no refusal")
	}
	if CheckDecisionSource(AgendaDecisionCalledOff, AgendaDecisionOwnerSource, tr) == nil {
		t.Error("a cancellation is never said by the owner")
	}
	if CheckDecisionSource(AgendaDecisionCalledOff, AgendaDecisionAssistantSource, tr) != nil ||
		CheckDecisionSource(AgendaDecisionDeclining, AgendaDecisionOwnerSource, tr) != nil {
		t.Error("a note of the assistant may be a cancellation, any other decision may be the owner's")
	}
}

func TestDecisionBlocker(t *testing.T) {
	uid := "series-uid"
	occurrence := "occurrence"
	ev := AgendaEvent{ID: 7, Ref: "evt-7", ICalUID: &uid, EventType: &occurrence}
	owner := AgendaDecision{ID: 4, Key: "evt:evt-7", Decision: AgendaDecisionAttending, Source: AgendaDecisionOwnerSource}
	note := AgendaDecision{ID: 5, Key: "evt:evt-7", Decision: AgendaDecisionToDecide, Source: AgendaDecisionAssistantSource}
	series := AgendaDecision{ID: 6, Key: "serie:series-uid", Decision: AgendaDecisionAttending, Source: AgendaDecisionOwnerSource}
	closed := "2026-01-01T00:00:00Z"
	for _, c := range []struct {
		name      string
		decisions []AgendaDecision
		key       string
		decision  string
		source    string
		want      int64
	}{
		{"assistant over the owner's decision", []AgendaDecision{owner}, "evt:evt-7", AgendaDecisionToDecide, AgendaDecisionAssistantSource, 4},
		{"owner over the owner's decision", []AgendaDecision{owner}, "evt:evt-7", AgendaDecisionDeclining, AgendaDecisionOwnerSource, 0},
		{"assistant over a note", []AgendaDecision{note}, "evt:evt-7", AgendaDecisionToDecide, AgendaDecisionAssistantSource, 0},
		{"assistant on a decision that is closed", []AgendaDecision{{ID: 4, Key: "evt:evt-7", Source: AgendaDecisionOwnerSource, ValidTo: &closed}},
			"evt:evt-7", AgendaDecisionToDecide, AgendaDecisionAssistantSource, 0},
		{"cancellation over the owner's series decision", []AgendaDecision{series}, "evt:evt-7", AgendaDecisionCalledOff, AgendaDecisionAssistantSource, 6},
		{"another decision on the occurrence, the series stays", []AgendaDecision{series}, "evt:evt-7", AgendaDecisionToDecide, AgendaDecisionAssistantSource, 0},
		{"the newest decision of the key counts", []AgendaDecision{owner, {ID: 9, Key: "evt:evt-7", Source: AgendaDecisionAssistantSource}},
			"evt:evt-7", AgendaDecisionToDecide, AgendaDecisionAssistantSource, 0},
	} {
		got := DecisionBlocker(ev, c.decisions, c.key, c.decision, c.source)
		if (got == nil && c.want != 0) || (got != nil && got.ID != c.want) {
			t.Errorf("%s: %+v, want #%d", c.name, got, c.want)
		}
	}
}

func TestDecisionBlockedRefusal(t *testing.T) {
	tr := mustTranslator(t, "en")
	var refusals *RefusalsError
	if err := DecisionBlockedRefusal(AgendaDecision{ID: 4}, tr); !errors.As(err, &refusals) || refusals.Refusals[0].Code != "decision_dite_par_titulaire" ||
		!strings.Contains(refusals.Refusals[0].Reason, "#4") || refusals.Refusals[0].Rule != "reunion_decision" {
		t.Errorf("refusal %v", err)
	}
}

func TestBlockAndLinkRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	block := AgendaEvent{ID: 1, Block: true}
	organized := AgendaEvent{ID: 2, IsOrganizer: true}
	invitation := AgendaEvent{ID: 3}
	if BlockRefusal(block, tr) != nil || BlockRefusal(organized, tr) != nil {
		t.Error("a block, and an event the owner organizes, may carry a link")
	}
	if err := BlockRefusal(invitation, tr); err == nil || !strings.Contains(err.Error(), "#3") {
		t.Errorf("an invitation is not a block: %v", err)
	}
	if LinkRefusal(block, invitation, tr) != nil {
		t.Error("a block links to an invitation")
	}
	for name, c := range map[string][2]AgendaEvent{
		"to itself":            {block, block},
		"to a block":           {block, AgendaEvent{ID: 5, Block: true}},
		"to the owner's event": {block, organized},
	} {
		if err := LinkRefusal(c[0], c[1], tr); err == nil {
			t.Errorf("%s must be refused", name)
		} else {
			checkSentence(t, name, err.Error())
		}
	}
}

func TestLinkApprovalAndState(t *testing.T) {
	tr := mustTranslator(t, "en")
	if CheckLinkApproval(true, false, tr) == nil {
		t.Error("a link confirmed by the owner needs an approval")
	}
	if CheckLinkApproval(true, true, tr) != nil || CheckLinkApproval(false, false, tr) != nil {
		t.Error("a backed confirmation, and a proposal, need none")
	}
	if LinkStateOf(true) != LinkConfirmed || LinkStateOf(false) != LinkProposed {
		t.Error("link state")
	}
}
