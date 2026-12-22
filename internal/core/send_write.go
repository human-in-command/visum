// The write of a send, around the external call (ported from `refus_reservation`, `ligne_journal`, `echec_certain` and
// the write step of `cmd_envoyer` in `assistant/services_envoi.py`). Pure: the reservation the store found, the
// receipt and the failure of the connector arrive with the call; the refusal, the line of the write journal and the
// fate of the reservation leave it. A failure that proves nothing left releases the reservation; any doubt keeps it.

//nolint:misspell // the Python names cited and the journal kinds are French, byte for byte
package core

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"unicode/utf8"
)

// CodeSendAlreadyReserved is the refusal of a send already reserved for its proposal or its message (exit 3).
const CodeSendAlreadyReserved = "send_already_reserved"

// The kinds of a line of the write journal (`type_journal`), shared with the old `m365.py` and read back by
// ParseWriteJournal. A failure whose outcome is unknown adds SendJournalUncertainSuffix.
const (
	SendJournalMail            = "mail"
	SendJournalGroup           = "teams-groupe"
	SendJournalGuardedChannel  = "teams-canal-auto"
	SendJournalChat            = "teams-chat"
	SendJournalUncertainSuffix = "-incertain"
	sendJournalOwnerOnly       = "titulaire-seul"
	sendJournalNoApproval      = "-"
	sendUncertainDetailRunes   = 200

	// m365Connector is the stored connector name of Microsoft 365: its journal keeps the historical
	// teams-* kinds exactly, every other connector writes <connector>-chat / <connector>-groupe /
	// <connector>-reaction.
	m365Connector = "m365"
)

// ReservedSend is the reservation a send found in its way: its id ("?" when only the unique index told), whether it
// holds a reference or an HTTP status from the external system, and when it was made ("" when unknown).
type ReservedSend struct {
	ID        string
	Delivered bool
	At        string
}

// ReservationRefusal is the refusal of a second send of the same proposal (`refus_reservation`): a reservation without
// any proof of delivery is uncertain and says so.
func ReservationRefusal(existing ReservedSend, tr *Translator) error {
	key := "msg.services_envoi.proposal_already_sent"
	if !existing.Delivered {
		key = "msg.services_envoi.reservation_uncertain"
	}
	at := existing.At
	if at == "" {
		at = "?"
	}
	return NewRefusals(Refusal{Code: CodeSendAlreadyReserved, Rule: tr.T("regle.envoi_unique_proposition"),
		Reason: tr.T(key, StringParam("id", existing.ID), StringParam("le", at))})
}

// MessageAlreadySentAtReservation is the refusal of a send by message whose message was answered meanwhile.
func MessageAlreadySentAtReservation(tr *Translator) error {
	return NewRefusals(Refusal{Code: CodeMessageAlreadySent, Rule: tr.T("regle.envoi_unique"),
		Reason: tr.T("msg.services_envoi.message_already_sent")})
}

// PreflightUsedAtReservation is the refusal of a pre-flight that could not be consumed by the reservation of its send
// (`consommer`): another write used it, or it expired, between the checks and the reservation.
func PreflightUsedAtReservation(preflightID int64, tr *Translator) error {
	return NewRefusals(Refusal{Code: CodePreflightAlreadyUsed, Rule: tr.T("regle.preflight"),
		Reason: tr.T("refus.preflight.deja_utilise", StringParam("ref", PreflightReference(preflightID)))})
}

// PreflightReference is how a pre-flight is named to the owner (`libelle_reference`).
func PreflightReference(id int64) string { return "PF-" + strconv.FormatInt(id, 10) }

// SendJournalKind is the kind of the journal line of a send (`type_journal`).
// Microsoft 365 (or an unknown connector, "") keeps its historical teams-* kinds exactly: teams-chat, teams-groupe,
// teams-canal-auto. Any other connector writes <connector>-chat or <connector>-groupe,
// <connector> being the stored connector name of the channel's account. Mail stays mail
// for every connector; a failure whose outcome is unknown adds SendJournalUncertainSuffix.
func SendJournalKind(connector, target string, groupWithoutGuard bool) string {
	if target == TargetMail {
		return SendJournalMail
	}
	if connector == m365Connector || connector == "" {
		switch {
		case groupWithoutGuard:
			return SendJournalGroup
		case target == TargetGroup:
			return SendJournalGuardedChannel
		default:
			return SendJournalChat
		}
	}
	if groupWithoutGuard || target == TargetGroup {
		return connector + "-groupe"
	}
	return connector + "-chat"
}

// SendJournalTarget is whom the journal line names (`cible_journal`): a mail goes to the owner alone, a chat is named
// by its title.
func SendJournalTarget(target, channel string) string {
	if target == TargetMail {
		return sendJournalOwnerOnly
	}
	return channel
}

// SendApprovalReference is the approval a send rests on, as the journal and the answer name it (`ref_parole`): the
// owner's approval, or the mandate of an automatic send around it, then the pre-flight. label is "" without approval.
func SendApprovalReference(label string, autoWay bool, mandateID, preflightID int64) string {
	if label == "" {
		label = sendJournalNoApproval
	}
	if autoWay {
		label = fmt.Sprintf("mandat %d (%s)", mandateID, label)
	}
	return label + " ; " + PreflightReference(preflightID)
}

var journalBreaks = regexp.MustCompile(`[\t\r\n]+`)

// SendJournalLine is one line of `ecritures.log` (`ligne_journal`): the instant to the second, the kind, the target,
// the approval and the size of the text sent, never its content.
func SendJournalLine(nowISO, kind, target, approval, text string) (string, error) {
	at, err := ParseUTC(nowISO)
	if err != nil {
		return "", fmt.Errorf("date the journal line: %w", err)
	}
	clean := func(s string) string { return journalBreaks.ReplaceAllString(s, " ") }
	return fmt.Sprintf("%s\t%s\t%s\t%s\t%d car.\n", at.UTC().Format("2006-01-02 15:04:05Z"), kind, clean(target),
		clean(approval), utf8.RuneCountInString(text)), nil
}

// SendHTTPFailure is the failure of a write the external system answered with a status of 300 or more, nil below:
// a 5xx may have left (uncertain), anything else is a refusal of the system (certain).
func SendHTTPFailure(connector string, status int, tr *Translator) error {
	if status < 300 {
		return nil
	}
	failure := &ConnectorError{Code: CodeExternal, Status: status, Reason: tr.T("msg.services_envoi.http_error_on_send",
		StringParam("connecteur", connector), IntParam("http", int64(status)))}
	if status >= 500 {
		failure.Code = CodeWriteUncertain
	}
	return failure
}

// UncertainSendFailure is what a send answers when its write may have left: the reservation is kept and blocks any
// second send until somebody checks at the source. kind names the failure the way Python names its exception.
func UncertainSendFailure(sendID int64, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_envoi.uncertain_send",
		IntParam("id", sendID), StringParam("type", pythonFailureKind(cause)), StringParam("detail", detail))}
}

// pythonFailureKind is the name Python gives the class of a failure (`type(e).__name__`), shown in the reason.
func pythonFailureKind(err error) string {
	var failure *ConnectorError
	switch {
	case errors.As(err, &failure) && PublicCode(failure.code()) == CodeWriteUncertain:
		return "ErreurEnvoiIncertain"
	case errors.As(err, &failure):
		return "ErreurConnecteur"
	case errors.Is(err, context.DeadlineExceeded):
		return "TimeoutError"
	default:
		return "Exception"
	}
}
