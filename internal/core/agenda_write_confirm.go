// What `agenda confirm` reads of the declaration of a calendar pre-flight and checks against what is given again
// (ported from `cmd_confirmer` of `assistant/services_agenda.py`): the operation and the answer declared at opening,
// the exact invitees of a meeting. Pure: the stored context in, verdicts out.

package core

import "strings"

// DeclaredCalendar is what a calendar pre-flight declared at opening.
type DeclaredCalendar struct {
	Operation string
	Answer    *string
	Invitees  []CalendarInvitee
}

// ReadDeclaredCalendar reads the `agenda` declaration of a stored context; what is not there is left empty.
func ReadDeclaredCalendar(stored OrderedObject) DeclaredCalendar {
	out := DeclaredCalendar{Invitees: []CalendarInvitee{}}
	declared, ok := stored.Get("agenda")
	if !ok || declared.Kind != ValueObject {
		return out
	}
	if value, ok := declared.Object.Get("operation"); ok && value.Kind == ValueString {
		out.Operation = value.Text
	}
	if value, ok := declared.Object.Get("reponse"); ok && value.Kind == ValueString { //nolint:misspell // stored key shared with Python
		answer := value.Text
		out.Answer = &answer
	}
	if list, ok := declared.Object.Get("invites"); ok && list.Kind == ValueList {
		for _, item := range list.List {
			if invitee, ok := declaredInvitee(item); ok {
				out.Invitees = append(out.Invitees, invitee)
			}
		}
	}
	return out
}

// declaredInvitee reads one invitee of a stored declaration.
func declaredInvitee(item Value) (CalendarInvitee, bool) {
	if item.Kind != ValueObject {
		return CalendarInvitee{}, false
	}
	address, okAddress := item.Object.Get("adresse")
	role, okRole := item.Object.Get("role")
	if !okAddress || !okRole || address.Kind != ValueString || role.Kind != ValueString {
		return CalendarInvitee{}, false
	}
	return CalendarInvitee{Address: address.Text, Role: role.Text}, true
}

// pythonNone is how a missing text reads in a message that Python formats.
const pythonNone = "None"

// CheckConfirmAnswer refuses an answer that differs from the one declared at opening (a reply only): another answer is
// another pre-flight.
func CheckConfirmAnswer(declared DeclaredCalendar, given string, tr *Translator) error {
	if declared.Operation != CalendarReply {
		return nil
	}
	if declared.Answer != nil && *declared.Answer == given {
		return nil
	}
	shown := pythonNone
	if declared.Answer != nil {
		shown = *declared.Answer
	}
	if given == "" {
		given = pythonNone
	}
	return &AppError{Reason: tr.T("msg.services_agenda.answer_mismatch",
		StringParam("answer", given), StringParam("declared", shown))}
}

// CheckConfirmInvitees refuses invitees that are not exactly those declared at opening.
func CheckConfirmInvitees(declared, given []CalendarInvitee, tr *Translator) error {
	extra, missing := CompareInvitees(declared, given)
	if len(extra) == 0 && len(missing) == 0 {
		return nil
	}
	none := tr.T("msg.services_agenda.none")
	list := func(invitees []CalendarInvitee) string {
		if len(invitees) == 0 {
			return none
		}
		parts := make([]string, len(invitees))
		for i, invitee := range invitees {
			parts[i] = invitee.Address + " (" + invitee.Role + ")"
		}
		return strings.Join(parts, ", ")
	}
	return &AppError{Reason: tr.T("msg.services_agenda.invitees_mismatch",
		StringParam("extra", list(extra)), StringParam("missing", list(missing)))}
}
