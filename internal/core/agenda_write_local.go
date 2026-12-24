// An assistant note can never replace a decision of the owner.

package core

var AgendaDecisions = []string{ //nolint:misspell // stored decision values, shared with Python
	AgendaDecisionAttending, AgendaDecisionSkipNoReply, AgendaDecisionDeclining, AgendaDecisionDelegating,
	AgendaDecisionToDecide, AgendaDecisionTentative, AgendaDecisionCalledOff}

var AgendaDecisionSources = []string{AgendaDecisionOwnerSource, AgendaDecisionAssistantSource}

const AgendaDecisionAssistantSource = "assistant"

const (
	LinkProposed  = "propose"
	LinkConfirmed = "confirme"
)

// Owner's source only when an approval backs it.
func DecisionSourceOf(asked string, approvalGiven bool) string {
	if asked != "" {
		return asked
	}
	if approvalGiven {
		return AgendaDecisionOwnerSource
	}
	return AgendaDecisionAssistantSource
}

// An organizer's cancellation is a fact the agent noted, never the owner's decision: refused otherwise.
func CheckDecisionSource(decision, source string, tr *Translator) error {
	if decision == AgendaDecisionCalledOff && source != AgendaDecisionAssistantSource {
		return &AppError{Reason: tr.T("msg.services_agenda.called_off_is_a_note")}
	}
	return nil
}

// Refuses an owner's note that no approval backs.
func CheckDecisionApproval(source string, approvalGiven bool, tr *Translator) error {
	if source == AgendaDecisionOwnerSource && !approvalGiven {
		return &AppError{Reason: tr.T("msg.services_agenda.source_requires_approval")}
	}
	return nil
}

// Nil when none stands. An assistant's cancellation is held against the owner's word on the whole series too.
func DecisionBlocker(ev AgendaEvent, decisions []AgendaDecision, key, decision, source string) *AgendaDecision {
	var current *AgendaDecision
	for i := range decisions {
		d := &decisions[i]
		if d.ValidTo == nil && d.Key == key && (current == nil || d.ID > current.ID) {
			current = d
		}
	}
	if decision == AgendaDecisionCalledOff {
		if stated := OwnerStatedDecision(CurrentAgendaDecision(ev, decisions)); stated != nil {
			current = stated
		}
	}
	if current != nil && current.Source == AgendaDecisionOwnerSource && source != AgendaDecisionOwnerSource {
		copied := *current
		return &copied
	}
	return nil
}

func DecisionBlockedRefusal(blocker AgendaDecision, tr *Translator) error {
	return NewRefusals(Refusal{Code: "decision_dite_par_titulaire", //nolint:misspell // internal error code shared with Python
		Reason: tr.T("msg.services_agenda.decision_stated_by_owner", IntParam("id", blocker.ID)),
		Rule:   tr.T("rule_label.meeting_decision")})
}

func BlockRefusal(ev AgendaEvent, tr *Translator) error {
	if ev.Block || ev.IsOrganizer {
		return nil
	}
	return &AppError{Reason: tr.T("msg.services_agenda.not_a_block", IntParam("id", ev.ID),
		StringParam("mark", assistantBlockMark))}
}

func LinkRefusal(block, invitation AgendaEvent, tr *Translator) error {
	if block.ID == invitation.ID {
		return &AppError{Reason: tr.T("msg.services_agenda.block_self_link")}
	}
	if invitation.Block || invitation.IsOrganizer {
		return &AppError{Reason: tr.T("msg.services_agenda.invitation_is_owner", IntParam("id", invitation.ID))}
	}
	return nil
}

func LinkStateOf(confirmed bool) string {
	if confirmed {
		return LinkConfirmed
	}
	return LinkProposed
}

// Refuses an owner-confirmed link that no approval backs.
func CheckLinkApproval(confirmed, approvalGiven bool, tr *Translator) error {
	if confirmed && !approvalGiven {
		return &AppError{Reason: tr.T("msg.services_agenda.confirmed_requires_approval")}
	}
	return nil
}
