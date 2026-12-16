// The rules of a calendar write (ported from `contradiction`, `engagement_requis`, `est_modifiable` and `mode_agenda` of
// `assistant/noyau/agenda.py`): whether it contradicts what the owner decided, whether it commits them, which events may
// be touched, and the mode it leaves under. Pure: the event, the decision and the fields in, the answer out.

package core

import (
	"slices"
	"strings"
)

// allowedCalendarAnswers is the answers a decision of the owner lets go, in the order they are cited. A decision that is
// not listed lets none go.
func allowedCalendarAnswers(decision string) []string {
	switch decision {
	case AgendaDecisionAttending:
		return []string{CalendarAnswerAccept, CalendarAnswerTentative}
	case AgendaDecisionDeclining, AgendaDecisionDelegating:
		return []string{CalendarAnswerDecline}
	case AgendaDecisionTentative:
		return []string{CalendarAnswerTentative}
	default:
		return nil
	}
}

// decisionLabel is a stored decision in the words of the active language.
func decisionLabel(decision string, tr *Translator) string {
	if decision == "" {
		return "?"
	}
	return tr.T("msg.agenda.decision_" + decision)
}

// CalendarContradiction is the sentence of a refusal when a reply contradicts what the owner said of the meeting, ""
// otherwise (`contradiction`). No answer leaves either to a meeting noted as called off, even by the agent: the word of
// the owner about it lifts that.
func CalendarContradiction(operation, answer string, decision *AgendaDecision, tr *Translator) string {
	if operation != CalendarReply || decision == nil {
		return ""
	}
	reason := ""
	if decision.Reason != nil && *decision.Reason != "" {
		reason = " — " + *decision.Reason
	}
	params := []Param{StringParam("label", decisionLabel(decision.Decision, tr)), StringParam("reason", reason),
		StringParam("ref", tr.T("msg.agenda.decision_ref", IntParam("id", decision.ID)))}
	if decision.Decision == AgendaDecisionCalledOff {
		return tr.T("msg.agenda.called_off", params...)
	}
	if OwnerStatedDecision(decision) == nil {
		return ""
	}
	allowed := allowedCalendarAnswers(decision.Decision)
	if slices.Contains(allowed, answer) {
		return ""
	}
	expected := tr.T("msg.agenda.no_reply_allowed")
	if len(allowed) > 0 {
		labels := make([]string, len(allowed))
		for i, a := range allowed {
			labels[i] = tr.Value(a)
		}
		expected = tr.T("msg.agenda.expected_reply", StringParam("answers", strings.Join(labels, tr.T("msg.agenda.or"))))
	}
	return tr.T("msg.agenda.contradiction", append(params, StringParam("answer", tr.Value(answer)), StringParam("expected", expected))...)
}

// EventModifiable reports whether an event may be modified or deleted (`est_modifiable`): a block of the assistant, or
// an event the owner organizes. A meeting of somebody else is declined.
func EventModifiable(ev *AgendaEvent) bool { return ev != nil && (ev.Block || ev.IsOrganizer) }

// CalendarCommitment is whether a calendar write commits the owner, and why. Required is CommitmentYes or CommitmentNo.
type CalendarCommitment struct {
	Required string
	Reason   string
}

// CalendarCommitmentOf says whether a write commits the owner (`engagement_requis`): accepting, answering maybe,
// placing a block or a meeting, moving one. Declining does not, unless the owner said they are attending. An operation
// or an answer nobody knows commits.
func CalendarCommitmentOf(write CalendarWrite, decision *AgendaDecision, ev *AgendaEvent, tr *Translator) CalendarCommitment {
	yes := func(key string, params ...Param) CalendarCommitment {
		return CalendarCommitment{Required: CommitmentYes, Reason: tr.T(key, params...)}
	}
	no := func(key string) CalendarCommitment {
		return CalendarCommitment{Required: CommitmentNo, Reason: tr.T(key)}
	}
	switch write.Operation {
	case CalendarReply:
		if write.Answer != CalendarAnswerDecline {
			return yes("agenda.eng_accepter")
		}
		if stated := OwnerStatedDecision(decision); stated != nil && stated.Decision == AgendaDecisionAttending {
			return yes("agenda.eng_decliner_decide")
		}
		return no("agenda.eng_decliner")
	case CalendarCreate:
		shown := "agenda.visible_occupe"
		if write.Fields.ShownAs != nil {
			switch *write.Fields.ShownAs {
			case "free":
				shown = "agenda.visible_libre"
			case "tentative":
				shown = "agenda.visible_provisoire"
			default:
			}
		}
		return yes("agenda.eng_creer", StringParam("visible", tr.T(shown)))
	case CalendarMeeting:
		if n := len(write.Fields.Invitees); n > 0 {
			return yes("agenda.eng_reunion", IntParam("invites", int64(n)))
		}
		return yes("agenda.eng_reunion", StringParam("invites", "attendees"))
	case CalendarModify:
		f := write.Fields
		if f.Start != nil || f.End != nil || f.ShownAs != nil || f.AllDay != nil {
			return yes("agenda.eng_modifier_horaire")
		}
		return no("agenda.eng_modifier_sans_effet")
	case CalendarDelete:
		if ev != nil && !ev.Block {
			return no("agenda.eng_supprimer_evenement")
		}
		return no("agenda.eng_retirer_bloc")
	default:
		return yes("msg.agenda.unknown_operation", StringParam("operation", write.Operation))
	}
}

// CalendarModeFor is the mode a calendar write leaves under (`mode_agenda`). Without a rule of the matrix: never for
// what commits the owner, a proposal for the rest. A rule set by a mandate prevails, but for modifying or deleting an
// event that is not known to be a block of the assistant: that is never automatic.
func CalendarModeFor(mode SendMode, commitment, operation string, ev *AgendaEvent, tr *Translator) SendMode {
	mode.Explanation = slices.Clone(mode.Explanation)
	if mode.RuleID == nil {
		mode.Send = SendNever
		if commitment == CommitmentNo {
			mode.Send = SendProposal
		}
		mode.Explanation = append(mode.Explanation, tr.T("agenda.mode_defaut", StringParam("mode", tr.Value(mode.Send))))
	}
	changes := operation == CalendarModify || operation == CalendarDelete
	if changes && (ev == nil || !ev.Block) && mode.Send == SendAuto {
		mode.Send = SendProposal
		mode.Explanation = append(mode.Explanation, tr.T("agenda.mode_hors_bloc"))
	}
	return mode
}

// CalendarOpeningRefusals refuses the opening of a pre-flight that declares no commitment for a write that commits the
// owner.
func CalendarOpeningRefusals(declared string, commitment CalendarCommitment, tr *Translator) []Refusal {
	if declared == CommitmentYes || commitment.Required == CommitmentNo {
		return []Refusal{}
	}
	return []Refusal{{Code: CodeUndeclaredCommitment, Rule: tr.T("preflight.engagement_regle"),
		Reason: tr.T("msg.services_preflight.agenda_commitment_undeclared", StringParam("raison", commitment.Reason))}}
}

// CalendarAlertRefusals refuses a calendar write for each blocking alert it meets, and for a commitment its pre-flight
// did not declare. They add to the refusals of EvaluateCalendarWrite and of EvaluatePreflightUse.
func CalendarAlertRefusals(alerts []PreflightAlert, declared string, commitment CalendarCommitment, tr *Translator) []Refusal {
	refusals := []Refusal{}
	for _, alert := range alerts {
		if alert.Blocks() {
			refusals = append(refusals, Refusal{Code: calendarAlertCode(alert.Code), Reason: alert.Text,
				Rule: tr.T("msg.services_agenda.rule_agenda_preflight")})
		}
	}
	if declared != CommitmentYes && commitment.Required != CommitmentNo {
		refusals = append(refusals, Refusal{Code: CodeUndeclaredCommitment, Rule: tr.T("preflight.engagement_regle"),
			Reason: tr.T("msg.services_agenda.commitment_under_declared", StringParam("reason", commitment.Reason))})
	}
	return refusals
}
