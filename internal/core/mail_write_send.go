// The write of a mail around the external call (ported from the second half of `cmd_mail`, `statut_apres_envoi` and
// `_deposer_brouillon` of `assistant/services_mail.py`): the journal kinds, the status of the answered mail, the
// failures, and the answers of a real send and of a draft. Pure: the receipt and the failure of the connector arrive
// with the call.

//nolint:misspell // the internal keys, stored values and journal kinds are French, translated at the boundary
package core

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// MailJournalDraft is the journal kind of a draft left without a send.
const MailJournalDraft = "mail-brouillon"

const mailJournalCreation = "creation"

// MailJournalKind is the kind of the journal line of a mail send (`TYPES_JOURNAL`).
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

// MailJournalTarget names the mail a journal line is about: the one answered, "creation" for a new mail.
func MailJournalTarget(messageID *int64) string {
	if messageID == nil {
		return mailJournalCreation
	}
	return "msg-" + strconv.FormatInt(*messageID, 10)
}

// MailStatusAfterSend is the status of the answered mail after a send, with its reason (`statut_apres_envoi`): a send
// refused for some recipients leaves the mail to answer.
func MailStatusAfterSend(sendID int64, operation string, refused []string, tr *Translator) (status, reason string) {
	if len(refused) > 0 {
		return "a_repondre", tr.T("msg.services_mail.status_reason_partial", IntParam("id", sendID))
	}
	return "envoye", tr.T("msg.services_mail.status_reason_sent", IntParam("id", sendID),
		StringParam("operation", operation))
}

// MailHTTPFailure is the failure of a mail the provider answered with a status of 300 or more, nil below: a 5xx may
// have left (uncertain), anything else is a refusal of the provider (certain).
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

// UncertainMailFailure is what a mail answers when it may have left: the reservation is kept and blocks the same mail
// until somebody checks at the source.
func UncertainMailFailure(sendID int64, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_mail.uncertain_send",
		IntParam("id", sendID), StringParam("type", pythonFailureKind(cause)), StringParam("erreur", detail))}
}

// MailUncertainReservationRefusal is the refusal of a reservation the unique index rejected.
func MailUncertainReservationRefusal(tr *Translator) error {
	return NewRefusals(Refusal{Code: CodeMailUncertain, Rule: tr.T("msg.services_mail.rule_single_send"),
		Reason: tr.T("msg.services_mail.uncertain_reservation")})
}

// MailVerificationValue is the draft as it was read again before it left (`verification`). Images of the body are not
// listed with the attachments.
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

// MailDone is what a mail that went out adds to the summary of its checks. Status is 0 when the provider gave no HTTP
// status, MessageID nil for a new mail.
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

// MailSentValue completes the summary with the proof of the send, in Python's key order.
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

// MailDraftValue completes the summary for a draft left without a send.
func MailDraftValue(summary Value, draftRef, approval string, verified MailContent, tr *Translator) Value {
	out := summary.Object
	out.Set("envoye", BoolValue(false))
	out.Set("brouillon_id", StringValue(draftRef))
	out.Set("parole", StringValue(approval))
	out.Set("verification_brouillon", MailVerificationValue(verified))
	out.Set("suite", StringValue(tr.T("msg.services_mail.draft_nothing_sent")))
	return ObjectValue(out)
}

// PartialRefusalWarning warns that a mail left for some recipients only.
func PartialRefusalWarning(sendID int64, refused []string, tr *Translator) string {
	return tr.T("msg.services_mail.partial_refusal", IntParam("id", sendID),
		StringParam("adresses", strings.Join(refused, ", ")))
}
