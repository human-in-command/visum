// The failure of a draft that is not the declared mail when it is read again (ported from `ErreurDestinatairesEcart`
// and `ErreurPiecesEcart` of `assistant/connecteurs/base.py`, and the refusals `cmd_mail` makes of them). Nothing
// was sent. To every caller it is the certain connector failure it wraps; a send answers it as a refusal.

//nolint:misspell // the internal keys and codes are French, translated at the boundary
package core

import "errors"

// MailMismatch is a certain failure that says which part of the mail differs: the recipients, else the attachments.
type MailMismatch struct {
	*ConnectorError
	Recipients bool
	Declared   MailRecipients // with Recipients
	Reread     MailRecipients // with Recipients
}

// Unwrap is the connector failure itself, so that errors.As finds it.
func (m *MailMismatch) Unwrap() error { return m.ConnectorError }

// RecipientsMismatch marks a connector failure as a difference of recipients. Any other error is returned as it is.
func RecipientsMismatch(err error, declared, reread MailRecipients) error {
	var failure *ConnectorError
	if !errors.As(err, &failure) {
		return err
	}
	return &MailMismatch{ConnectorError: failure, Recipients: true, Declared: declared, Reread: reread}
}

// AttachmentsMismatch marks a connector failure as a difference of attachments, told by its Gaps. Any other error is
// returned as it is.
func AttachmentsMismatch(err error) error {
	var failure *ConnectorError
	if !errors.As(err, &failure) {
		return err
	}
	return &MailMismatch{ConnectorError: failure}
}

// Refusal is the mismatch as a send answers it, with what differs and whether the draft was deleted (null when no
// draft was made).
func (m *MailMismatch) Refusal(tr *Translator) Refusal {
	deleted := NullValue()
	if m.Leftover.DraftRef != "" {
		deleted = BoolValue(m.Leftover.DraftDeleted)
	}
	code := "pieces_ecart"
	var details []Field
	if m.Recipients {
		code = "destinataires_ecart"
		details = []Field{{Key: "declares", Value: MailRecipientsValue(m.Declared)},
			{Key: "brouillon_relu", Value: MailRecipientsValue(m.Reread)},
			{Key: "ecarts", Value: recipientGapsValue(CompareMailRecipients(m.Declared, m.Reread))}}
	} else {
		details = []Field{{Key: "ecarts", Value: textList(m.Gaps)}}
	}
	return Refusal{Code: code, Reason: m.Reason, Rule: tr.T("msg.services_mail.rule_draft_reread_before_send"),
		Details: append(details, Field{Key: "brouillon_supprime", Value: deleted})}
}

func textList(items []string) Value {
	values := make([]Value, len(items))
	for i, item := range items {
		values[i] = StringValue(item)
	}
	return ListValue(values)
}

func recipientGapsValue(gaps []RecipientGap) Value {
	obj := NewOrderedObject()
	for _, gap := range gaps {
		obj.Set(gap.Role, ObjectValue(NewOrderedObject(
			Field{Key: "en_trop", Value: textList(gap.Extra)},
			Field{Key: "manquants", Value: textList(gap.Missing)})))
	}
	return ObjectValue(obj)
}
