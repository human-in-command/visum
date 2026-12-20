// The authorization of one outbound write (ported from `autorisation_envoi` of `assistant/services_preflight.py` and
// `exiger_autorisation` of `assistant/connecteurs/base.py`). The core issues it, from a confirmed pre-flight only; the
// write port of a connector checks it before anything leaves the machine. Pure: the stored pre-flight and the instant
// arrive with the call.

package core

import (
	"slices"
	"strconv"
)

// The targets of the writes that do not go to a channel the store knows.
const (
	// WriteOwnerMailRef is the target of a mail to the owner alone.
	WriteOwnerMailRef = "mail:owner"

	mailWritePrefix     = "mail:"
	calendarWritePrefix = "agenda:"
	calendarNewEvent    = "creation"
)

// WriteMailRef is the target of a mail write: its operation, one of MailOperations.
func WriteMailRef(operation string) string { return mailWritePrefix + operation }

// WriteCalendarRef is the target of a calendar write: the event it is about, or the creation of one when eventRef is
// empty (`canal_agenda_ref`).
func WriteCalendarRef(eventRef string) string {
	if eventRef == "" {
		eventRef = calendarNewEvent
	}
	return calendarWritePrefix + eventRef
}

// AuthorizedWrite is the one write an authorization is asked for. Subject is the account the write acts for. Action is
// one of PreflightActions. TargetRef is the reference of the channel, or a Write…Ref value.
type AuthorizedWrite struct {
	Subject   string
	Action    string
	TargetRef string
}

// AuthorizeWrite issues the authorization of a write from its pre-flight, or refuses with every reason. The pre-flight
// must be confirmed, still valid at nowISO and never used, and opened for this very action. It is the only way to a
// valid WriteAuthorization, and it replaces none of the checks of the send: EvaluatePreflightUse decides those.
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

// Permit is the check of the write port: an adapter calls it first, and nothing leaves when it answers an error. It
// answers nil only for an authorization the core issued, for this action and this target. The refusal exits 3.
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
