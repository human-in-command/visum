// The guardrails of the local agenda writes (ported from `cmd_decision`, `cmd_bloc_lier`, `_bloc_ou_refus` and
// `cmd_bloc_proposer_retrait` of `assistant/services_agenda.py`): who may write a decision note, what an assistant note
// can never replace, which events may be linked as a block and an invitation. Pure: rows in, verdicts out.

package core

// AgendaDecisions are the stored decision values a note may carry (`agenda.DECISIONS`).
var AgendaDecisions = []string{ //nolint:misspell // stored decision values, shared with Python
	AgendaDecisionAttending, AgendaDecisionSkipNoReply, AgendaDecisionDeclining, AgendaDecisionDelegating,
	AgendaDecisionToDecide, AgendaDecisionTentative, AgendaDecisionCalledOff}

// AgendaDecisionSources are the stored sources of a decision note.
var AgendaDecisionSources = []string{AgendaDecisionOwnerSource, AgendaDecisionAssistantSource}

// AgendaDecisionAssistantSource is the source of a note the assistant took by itself.
const AgendaDecisionAssistantSource = "assistant"

// LinkProposed and LinkConfirmed are the stored states of a block-invitation link.
const (
	LinkProposed  = "propose"
	LinkConfirmed = "confirme"
)

// DecisionSourceOf is the source of a note: the one asked for, else the owner's when an approval backs it.
func DecisionSourceOf(asked string, approvalGiven bool) string {
	if asked != "" {
		return asked
	}
	if approvalGiven {
		return AgendaDecisionOwnerSource
	}
	return AgendaDecisionAssistantSource
}

// CheckDecisionSource refuses a note of an organizer's cancellation that is not the assistant's: it is a fact the agent
// noted, never a decision of the owner.
func CheckDecisionSource(decision, source string, tr *Translator) error {
	if decision == AgendaDecisionCalledOff && source != AgendaDecisionAssistantSource {
		return &AppError{Reason: tr.T("msg.services_agenda.called_off_is_a_note")}
	}
	return nil
}

// CheckDecisionApproval refuses a note said by the owner that no approval backs (`_parole_pour`, first half).
func CheckDecisionApproval(source string, approvalGiven bool, tr *Translator) error {
	if source == AgendaDecisionOwnerSource && !approvalGiven {
		return &AppError{Reason: tr.T("msg.services_agenda.source_requires_approval")}
	}
	return nil
}

// DecisionBlocker is the decision of the owner that a note of the assistant cannot replace, nil when none stands. A
// cancellation noted by the assistant is held against what the owner said of the whole series too.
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

// DecisionBlockedRefusal is the refusal of a note that would replace a decision of the owner.
func DecisionBlockedRefusal(blocker AgendaDecision, tr *Translator) error {
	return NewRefusals(Refusal{Code: "decision_dite_par_titulaire", //nolint:misspell // internal error code shared with Python
		Reason: tr.T("msg.services_agenda.decision_stated_by_owner", IntParam("id", blocker.ID)),
		Rule:   tr.T("rule_label.meeting_decision")})
}

// BlockRefusal refuses an event that is neither a block of the assistant nor organized by the owner
// (`_bloc_ou_refus`).
func BlockRefusal(ev AgendaEvent, tr *Translator) error {
	if ev.Block || ev.IsOrganizer {
		return nil
	}
	return &AppError{Reason: tr.T("msg.services_agenda.not_a_block", IntParam("id", ev.ID),
		StringParam("mark", assistantBlockMark))}
}

// LinkRefusal refuses a block linked to itself, or to an invitation that is a block or a meeting of the owner
// (`cmd_bloc_lier`).
func LinkRefusal(block, invitation AgendaEvent, tr *Translator) error {
	if block.ID == invitation.ID {
		return &AppError{Reason: tr.T("msg.services_agenda.block_self_link")}
	}
	if invitation.Block || invitation.IsOrganizer {
		return &AppError{Reason: tr.T("msg.services_agenda.invitation_is_owner", IntParam("id", invitation.ID))}
	}
	return nil
}

// LinkStateOf is the state a link is written in.
func LinkStateOf(confirmed bool) string {
	if confirmed {
		return LinkConfirmed
	}
	return LinkProposed
}

// CheckLinkApproval refuses a link confirmed by the owner that no approval backs.
func CheckLinkApproval(confirmed, approvalGiven bool, tr *Translator) error {
	if confirmed && !approvalGiven {
		return &AppError{Reason: tr.T("msg.services_agenda.confirmed_requires_approval")}
	}
	return nil
}
