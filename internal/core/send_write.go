// A failure that proves nothing left releases the reservation; any doubt keeps it.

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

const CodeSendAlreadyReserved = "send_already_reserved"

// The kinds are read back by ParseWriteJournal and shared with the old m365.py.
const (
	SendJournalMail            = "mail"
	SendJournalGroup           = "teams-groupe"
	SendJournalGuardedChannel  = "teams-canal-auto"
	SendJournalChat            = "teams-chat"
	SendJournalUncertainSuffix = "-incertain"
	sendJournalOwnerOnly       = "titulaire-seul"
	sendJournalNoApproval      = "-"
	sendUncertainDetailRunes   = 200

	// Microsoft 365's journal keeps the historical teams-* kinds; other connectors write <connector>-chat.
	m365Connector = "m365"
)

// ID is "?" when only the unique index told; At is "" when unknown.
type ReservedSend struct {
	ID        string
	Delivered bool
	At        string
}

// A reservation with no proof of delivery is uncertain, and the refusal says so.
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

func MessageAlreadySentAtReservation(tr *Translator) error {
	return NewRefusals(Refusal{Code: CodeMessageAlreadySent, Rule: tr.T("regle.envoi_unique"),
		Reason: tr.T("msg.services_envoi.message_already_sent")})
}

func PreflightUsedAtReservation(preflightID int64, tr *Translator) error {
	return NewRefusals(Refusal{Code: CodePreflightAlreadyUsed, Rule: tr.T("regle.preflight"),
		Reason: tr.T("refus.preflight.deja_utilise", StringParam("ref", PreflightReference(preflightID)))})
}

func PreflightReference(id int64) string { return "PF-" + strconv.FormatInt(id, 10) }

// #724: an unknown connector keeps the teams-* kinds, never a kind with an empty name.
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

func SendJournalTarget(target, channel string) string {
	if target == TargetMail {
		return sendJournalOwnerOnly
	}
	return channel
}

// label is "" without an approval.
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

// Logs the size of the text sent, never its content; the instant is to the second.
func SendJournalLine(nowISO, kind, target, approval, text string) (string, error) {
	at, err := ParseUTC(nowISO)
	if err != nil {
		return "", fmt.Errorf("date the journal line: %w", err)
	}
	clean := func(s string) string { return journalBreaks.ReplaceAllString(s, " ") }
	return fmt.Sprintf("%s\t%s\t%s\t%s\t%d car.\n", at.UTC().Format("2006-01-02 15:04:05Z"), kind, clean(target),
		clean(approval), utf8.RuneCountInString(text)), nil
}

// nil below 300. A 5xx may have left the message (uncertain); anything else is certain.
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

// The reservation is kept: it blocks any second send until someone checks at the source.
func UncertainSendFailure(sendID int64, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_envoi.uncertain_send",
		IntParam("id", sendID), StringParam("type", pythonFailureKind(cause)), StringParam("detail", detail))}
}

func DeliveredNotRecorded(sendID int64, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_envoi.delivered_not_recorded",
		IntParam("id", sendID), StringParam("detail", detail))}
}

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
