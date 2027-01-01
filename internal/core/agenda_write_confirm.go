package core

import "strings"

type DeclaredCalendar struct {
	Operation string
	Answer    *string
	Invitees  []CalendarInvitee
}

// Missing fields read as empty.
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

// A missing text reads as Python's None in messages, byte for byte.
const pythonNone = "None"

// Refuses a different answer: another answer is another pre-flight (replies only).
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
			parts[i] = invitee.Address + " (" + tr.Value(invitee.Role) + ")"
		}
		return strings.Join(parts, ", ")
	}
	return &AppError{Reason: tr.T("msg.services_agenda.invitees_mismatch",
		StringParam("extra", list(extra)), StringParam("missing", list(missing)))}
}
