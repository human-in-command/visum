package core

import (
	"strconv"
	"strings"
)

const RecordedYesKey = "owner_yes"

const DefaultPreflightRef = "PF-N"

type RecordedYes struct {
	ApprovalID int64
	Seal       string
	At         string
}

func (y RecordedYes) Covers(textSeal string) bool {
	return y.ApprovalID > 0 && textSeal != "" && y.Seal == textSeal
}

func RecordedYesOf(context OrderedObject) (RecordedYes, bool) {
	stored, ok := context.Get(RecordedYesKey)
	if !ok || stored.Kind != ValueObject {
		return RecordedYes{}, false
	}
	id, okID := stored.Object.Get("approval_id")
	seal, okSeal := stored.Object.Get("seal")
	at, okAt := stored.Object.Get("at")
	if !okID || !okSeal || !okAt || id.Kind != ValueInt || seal.Kind != ValueString || at.Kind != ValueString {
		return RecordedYes{}, false
	}
	return RecordedYes{ApprovalID: id.Int, Seal: seal.Text, At: at.Text}, true
}

func WithRecordedYes(context OrderedObject, yes RecordedYes) OrderedObject {
	out := context.Clone()
	out.Set(RecordedYesKey, ObjectValue(NewOrderedObject(
		Field{Key: "approval_id", Value: IntValue(yes.ApprovalID)},
		Field{Key: "seal", Value: StringValue(yes.Seal)},
		Field{Key: "at", Value: StringValue(yes.At)},
	)))
	return out
}

func WithoutStaleYes(context OrderedObject, textSeal string) OrderedObject {
	if yes, ok := RecordedYesOf(context); !ok || yes.Covers(textSeal) {
		return context
	}
	out := NewOrderedObject()
	for _, field := range context.Fields() {
		if field.Key != RecordedYesKey {
			out.Set(field.Key, field.Value)
		}
	}
	return out
}

type CalendarApprovalFrom int

const (
	CalendarNoApproval CalendarApprovalFrom = iota
	CalendarApprovalRecorded
	CalendarApprovalOption
)

func CalendarApprovalSource(send string, autoSuspended, recordedCovers, optionGiven bool) (CalendarApprovalFrom, bool) {
	switch {
	case recordedCovers:
		return CalendarApprovalRecorded, optionGiven
	case optionGiven && send == SendAuto && !autoSuspended:
		return CalendarApprovalOption, false
	default:
		return CalendarNoApproval, false
	}
}

type YesTarget struct {
	Reference string
	Action    string
	State     string
	ExpiresAt string
	SendID    *int64
	TextSeal  string
	Now       string
}

func CheckOwnerYesTarget(target YesTarget, recorded RecordedYes, standing bool, tr *Translator) error {
	ref := StringParam("ref", target.Reference)
	if target.Action != PreflightActionAgenda {
		key := "msg.services_agenda.yes_not_for_message"
		if target.Action == PreflightActionReaction {
			key = "msg.services_agenda.yes_not_for_reaction"
		}
		return NewRefusals(preflightRefusal(CodePreflightActionDifferent, tr.T(key, ref)))
	}
	state := PreflightStateAt(target.State, target.ExpiresAt, target.Now)
	if state == PreflightStateOpen {
		refusal := preflightRefusal(CodePreflightNotConfirmed, tr.T("msg.services_agenda.yes_before_confirm", ref))
		fix := tr.T("msg.services_agenda.yes_before_confirm_fix", ref)
		refusal.Fix = &fix
		return NewRefusals(refusal)
	}
	if refusals := preflightStateRefusals(&SealedPreflight{State: target.State, ExpiresAt: target.ExpiresAt,
		SendID: target.SendID}, state, tr); len(refusals) > 0 {
		return NewRefusals(refusals...)
	}
	if standing && recorded.Covers(target.TextSeal) {
		return OwnerYesStands(target.Reference, recorded.At, tr)
	}
	return nil
}

func OwnerYesStands(reference, at string, tr *Translator) error {
	return &AppError{Code: "etat_conflit", //nolint:misspell // internal error code shared with Python
		Reason: tr.T("msg.services_agenda.yes_already_recorded", StringParam("ref", reference), StringParam("at", at))}
}

func ConfirmedCalendarNext(send string, autoSuspended bool, reference string, tr *Translator) string {
	if strings.TrimSpace(send) == SendAuto && !autoSuspended {
		return tr.M("msg.services_agenda.next_write_auto", StringParam("ref", reference))
	}
	return tr.M("msg.services_agenda.next_show_and_wait", StringParam("ref", reference))
}

func OwnerYesApprovalRefusals(approval ApprovalRow, ownerThread, confirmedAt string, tr *Translator) []Refusal {
	refusals := []Refusal{}
	if approval.IsDeclared() {
		return refusals
	}
	rule := tr.T("rule_label.approval")
	said := "?"
	if approval.SaidAt != nil && *approval.SaidAt != "" {
		said = *approval.SaidAt
	}
	thread := strconv.FormatInt(approval.Thread, 10)
	switch {
	case !approval.WithoutThread() && thread != ownerThread:
		refusals = append(refusals, Refusal{Code: CodeApprovalOutsideThread, Rule: rule,
			Reason: tr.T("refus.parole.agenda_hors_fil", StringParam("fil", thread), StringParam("fil_titulaire", ownerThread))})
	case !approvalAfter(approval, confirmedAt):
		refusals = append(refusals, Refusal{Code: CodeApprovalPredates, Rule: rule,
			Reason: tr.T("refus.parole.agenda_anterieure", StringParam("dite_le", said),
				StringParam("confirme_le", confirmedAt))})
	}
	return refusals
}
