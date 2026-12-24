// Pure: no DB, no disk, no network.

package core

import (
	"slices"
	"strings"
)

const NewMailChannelTitle = "Nouveaux mails (assistant)" //nolint:misspell // stored channel title shared with Python

type MailRecipientDetail struct {
	Address  string
	PersonID *int64
	Name     string
}

type MailOpenPrepared struct {
	Operation           string
	Resolved            ResolvedRecipients
	Details             map[string]MailRecipientDetail
	DomainAlerts        []DomainAlert
	Files               []InspectedAttachment
	OriginalAttachments []string
	Warnings            []string
	DefaultSubject      string
	BeyondProposal      bool
	OwnerDomain         string
}

// False when the address is unreadable.
func NormalizeMailRecipientAddress(raw string) (string, bool) {
	return writeAddress(raw)
}

func MailBlindCopyRefusal(bcc []string, supported bool, provider string, tr *Translator) []Refusal {
	if len(bcc) == 0 || supported {
		return nil
	}
	return []Refusal{{
		Code:      CodeBlindCopy,
		RuleFirst: true,
		Rule:      tr.T("rule_label.recipients"),
		Reason:    tr.T("msg.services_mail.bcc_not_supported", StringParam("connecteur", provider)),
	}}
}

func DomainAlertWarning(alert DomainAlert, tr *Translator) string {
	return tr.T("msg.services_mail.recipient_outside_domain",
		StringParam("adresse", alert.Address), StringParam("role", alert.Role)) //nolint:misspell // catalogue param shared with Python
}

func MailBeyondProposal(operation string, original *OriginalMail, recipients MailRecipients, owner []string,
	fileCount int, tr *Translator) bool {
	if operation != MailReply {
		return false
	}
	if fileCount > 0 || original == nil {
		return true
	}
	return !replyToSenderOnly(*original, recipients, owner, tr)
}

func MailOpenRecipients(prep MailOpenPrepared) (knownPIDs []int64, lines []MailRecipientDetail) {
	seen := map[int64]bool{}
	all := slices.Concat(prep.Resolved.To, prep.Resolved.Cc, prep.Resolved.Bcc)
	lines = make([]MailRecipientDetail, 0, len(all))
	for _, addr := range all {
		d := prep.Details[addr]
		name := addr
		if d.PersonID != nil {
			name = d.Name
			if !seen[*d.PersonID] {
				seen[*d.PersonID] = true
				knownPIDs = append(knownPIDs, *d.PersonID)
			}
		}
		lines = append(lines, MailRecipientDetail{Address: addr, PersonID: d.PersonID, Name: name})
	}
	return knownPIDs, lines
}

// Keys are in Python's exact order.
func MailOpenRenderValue(prep MailOpenPrepared, tr *Translator) Value {
	domainSet := make(map[string]bool, len(prep.DomainAlerts))
	for _, a := range prep.DomainAlerts {
		domainSet[DomainAlertWarning(a, tr)] = true
	}
	domainWarns := []string{}
	otherWarns := []string{}
	for _, w := range prep.Warnings {
		if domainSet[w] {
			domainWarns = append(domainWarns, w)
		} else {
			otherWarns = append(otherWarns, w)
		}
	}
	var attachments, inline []InspectedAttachment
	for _, f := range prep.Files {
		if f.ContentID != "" {
			inline = append(inline, f)
		} else {
			attachments = append(attachments, f)
		}
	}
	origAtts := []string{}
	if prep.Operation == MailForward {
		origAtts = prep.OriginalAttachments
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "operation", Value: StringValue(prep.Operation)},
		Field{Key: "AVERTISSEMENTS_DESTINATAIRES", Value: stringSlice(domainWarns)}, //nolint:misspell // public key shared with Python
		Field{Key: "partiront_a", Value: MailRecipientsValue(prep.Resolved.MailRecipients)},
		Field{Key: "jamais_repris", Value: StringValue(tr.T("msg.services_mail.never_reused"))},
		Field{Key: "retires", Value: stringSlice(prep.Resolved.Removed)},
		Field{Key: "objet_par_defaut", Value: StringValue(prep.DefaultSubject)},
		Field{Key: "pieces_jointes", Value: AttachmentPublicValue(attachments)}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "images_en_ligne", Value: AttachmentPublicValue(inline)},     //nolint:misspell // internal key, translated at the boundary
		Field{Key: "pieces_du_mail_d_origine", Value: stringSlice(origAtts)},    //nolint:misspell // internal key, translated at the boundary
		Field{Key: "autres_avertissements", Value: stringSlice(otherWarns)},     //nolint:misspell // internal key, translated at the boundary
	))
}

func MailOpenNextStep(reference, operation string, tr *Translator) string {
	return tr.M("msg.services_preflight.next_step_mail",
		StringParam("ref", reference),
		StringParam("operation", tr.Name(CategoryCommands, operation)))
}

// At most 200 runes of an external error detail.
func CutExternalReason(text string) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) <= 200 {
		return text
	}
	return string(runes[:200])
}
