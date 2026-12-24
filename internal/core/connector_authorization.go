// Only the core issues a write authorization, from a confirmed pre-flight; the write port checks it before anything leaves the machine.

package core

import (
	"slices"
	"strconv"
)

const (
	WriteOwnerMailRef = "mail:owner"

	mailWritePrefix     = "mail:"
	calendarWritePrefix = "agenda:"
	calendarNewEvent    = "creation"
)

func WriteMailRef(operation string) string { return mailWritePrefix + operation }

// Empty eventRef: the creation of an event.
func WriteCalendarRef(eventRef string) string {
	if eventRef == "" {
		eventRef = calendarNewEvent
	}
	return calendarWritePrefix + eventRef
}

type AuthorizedWrite struct {
	Subject   string
	Action    string
	TargetRef string
}

// The only way to a valid WriteAuthorization: the pre-flight must be confirmed, unused and opened for this action.
// It replaces none of the checks of the send.
func AuthorizeWrite(preflight *SealedPreflight, write AuthorizedWrite, nowISO string, tr *Translator) (WriteAuthorization, error) {
	if preflight == nil || preflight.ID <= 0 {
		return WriteAuthorization{}, NewRefusals(preflightRefusal(CodePreflightMissing, tr.M("preflight.absent")))
	}
	state := PreflightStateAt(preflight.State, preflight.ExpiresAt, nowISO)
	refusals := preflightStateRefusals(preflight, state, tr)
	if preflight.Action != write.Action || !slices.Contains(PreflightActions, write.Action) {
		refusals = append(refusals, wrongActionRefusal(preflight.Action, write.Action, tr))
	}
	if len(refusals) > 0 {
		return WriteAuthorization{}, NewRefusals(refusals...)
	}
	issued := issueWriteAuthorization("PF-"+strconv.FormatInt(preflight.ID, 10), write)
	if !issued.Valid() { // no subject or no target: an authorization for anything is no authorization
		return WriteAuthorization{}, NewRefusals(withoutAuthorizationRefusal(tr))
	}
	return issued, nil
}

// Called first by every write port: nothing leaves on error. Nil only for an authorization the core issued, for this action and target.
func (a WriteAuthorization) Permit(action, targetRef string, tr *Translator) error {
	switch {
	case !a.Valid():
		return NewRefusals(withoutAuthorizationRefusal(tr))
	case a.action != action:
		return NewRefusals(wrongActionRefusal(a.action, action, tr))
	case a.targetRef != targetRef:
		return NewRefusals(preflightRefusal(CodePreflightChannelDifferent, tr.T("msg.connecteurs.write_wrong_channel")))
	}
	return nil
}

func withoutAuthorizationRefusal(tr *Translator) Refusal {
	return preflightRefusal(CodePreflightMissing, tr.M("msg.connecteurs.write_without_preflight"))
}

func wrongActionRefusal(granted, expected string, tr *Translator) Refusal {
	return preflightRefusal(CodePreflightActionDifferent, tr.T("msg.connecteurs.write_wrong_action",
		StringParam("granted", granted), StringParam("expected", expected)))
}
