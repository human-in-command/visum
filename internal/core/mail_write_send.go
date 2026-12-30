// Write of a mail around the external call. Pure: the connector's receipt or failure arrives with the call.

//nolint:misspell // the internal keys, stored values and journal kinds are French, translated at the boundary
package core

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

const MailJournalDraft = "mail-brouillon"

const mailJournalCreation = "creation"

func MailJournalKind(operation string) string {
	switch operation {
	case MailForward:
		return "mail-transfert"
	case MailReply:
		return "mail-reponse"
	default:
		return "mail-nouveau"
	}
}

// "creation" for a new mail.
func MailJournalTarget(messageID *int64) string {
	if messageID == nil {
		return mailJournalCreation
	}
	return "msg-" + strconv.FormatInt(*messageID, 10)
}

func MailStatusAfterSend(sendID int64, operation string, refused []string, tr *Translator) (status, reason string) {
	if len(refused) > 0 {
		return "a_repondre", tr.T("msg.services_mail.status_reason_partial", IntParam("id", sendID))
	}
	return "envoye", tr.T("msg.services_mail.status_reason_sent", IntParam("id", sendID),
		StringParam("operation", operation))
}

// nil below 300. A 5xx may have left (uncertain); other statuses are certain refusals.
func MailHTTPFailure(provider string, status int, tr *Translator) error {
	if status < 300 {
		return nil
	}
	failure := &ConnectorError{Code: CodeExternal, Status: status, Reason: tr.T("msg.services_mail.http_on_send",
		StringParam("fournisseur", provider), IntParam("http", int64(status)))}
	if status >= 500 {
		failure.Code = CodeWriteUncertain
	}
	return failure
}

// The reservation is kept, blocking the same mail until someone checks at the source.
func UncertainMailFailure(sendID int64, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_mail.uncertain_send",
		IntParam("id", sendID), StringParam("type", pythonFailureKind(cause)), StringParam("erreur", detail))}
}

func MailDraftNotRecorded(preflightID int64, draftRef string, cause error, tr *Translator) error {
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_mail.draft_not_recorded",
		StringParam("preflight", PreflightReference(preflightID)), StringParam("ref", draftRef),
		StringParam("detail", cause.Error()))}
}

func MailUncertainReservationRefusal(tr *Translator) error {
	return NewRefusals(Refusal{Code: CodeMailUncertain, Rule: tr.T("msg.services_mail.rule_single_send"),
		Reason: tr.T("msg.services_mail.uncertain_reservation")})
}

// Body images are not listed with the attachments.
func MailVerificationValue(verified MailContent) Value {
	files := []Value{}
	for _, f := range verified.Files {
		if f.IsInline() {
			continue
		}
		files = append(files, ObjectValue(NewOrderedObject(
			Field{Key: "nom", Value: StringValue(f.Name)},
			Field{Key: "taille", Value: IntValue(f.Size)})))
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "destinataires", Value: MailRecipientsValue(verified.Recipients)},
		Field{Key: "pieces", Value: ListValue(files)},
		Field{Key: "sujet", Value: StringValue(verified.Subject)}))
}

// Status 0: no HTTP status given. MessageID nil: a new mail.
type MailDone struct {
	SendID        int64
	Status        int
	Approval      string
	MessageID     *int64
	MessageStatus string // "" for a new mail
	Journal       string
	Verified      MailContent
	Refused       []string
	Commitment    bool
	ClosedIDs     []int64
	Deferred      *OwedQualifications
	MemoryPrompts *OrderedObject
}

func MailSentValue(summary Value, done MailDone, tr *Translator) Value {
	out := summary.Object
	if len(done.Refused) > 0 {
		refused := make([]Value, len(done.Refused))
		for i, address := range done.Refused {
			refused[i] = StringValue(address)
		}
		out.Set("destinataires_refuses", ListValue(refused))
	}
	status, messageStatus := NullValue(), NullValue()
	if done.Status != 0 {
		status = IntValue(int64(done.Status))
	}
	if done.MessageStatus != "" {
		messageStatus = StringValue(done.MessageStatus)
	}
	out.Set("envoye", BoolValue(true))
	out.Set("envoi_id", IntValue(done.SendID))
	out.Set("http", status)
	out.Set("parole", StringValue(done.Approval))
	out.Set("message_statut", messageStatus)
	out.Set("journal", StringValue(done.Journal))
	out.Set("verification_brouillon", MailVerificationValue(done.Verified))
	if done.Commitment {
		id := StringParam("id", "ID")
		if done.MessageID != nil {
			id = IntParam("id", *done.MessageID)
		}
		out.Set("a_noter", StringValue(tr.M("msg.services_suite.after_commitment", id)))
	}
	if len(done.ClosedIDs) > 0 {
		closed := make([]Value, len(done.ClosedIDs))
		for i, id := range done.ClosedIDs {
			closed[i] = IntValue(id)
		}
		out.Set("messages_clos_rafale", ListValue(closed))
	}
	if done.Deferred != nil {
		out.Set("qualification_differee", QualificationReminderValue(done.Deferred))
	}
	if done.MemoryPrompts != nil {
		out.Set("memory_prompts", ObjectValue(*done.MemoryPrompts))
	}
	return ObjectValue(out)
}

func MailDraftValue(summary Value, draftRef, approval string, verified MailContent, tr *Translator) Value {
	out := summary.Object
	out.Set("envoye", BoolValue(false))
	out.Set("brouillon_id", StringValue(draftRef))
	out.Set("parole", StringValue(approval))
	out.Set("verification_brouillon", MailVerificationValue(verified))
	out.Set("suite", StringValue(tr.T("msg.services_mail.draft_nothing_sent")))
	return ObjectValue(out)
}

func PartialRefusalWarning(sendID int64, refused []string, tr *Translator) string {
	return tr.T("msg.services_mail.partial_refusal", IntParam("id", sendID),
		StringParam("adresses", strings.Join(refused, ", ")))
}
