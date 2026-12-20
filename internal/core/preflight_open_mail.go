// Pure mail-opening rules and ordered JSON renderers for `preflight open --action mail --mail-operation …` (ported
// from `refus_copie_cachee`, `_avertissement_domaine`, `pids_et_destinataires`, `rendu_ouverture`, `depasse_proposition`,
// and `next_step_mail` of `assistant/services_mail.py` and `assistant/services_preflight.py`). Pure: no DB, no disk, no
// network.

package core

import (
	"slices"
	"strings"
)

// NewMailChannelTitle is the default title of the pseudo channel for creating a new mail (`CANAL_NOUVEAU_TITRE`).
const NewMailChannelTitle = "Nouveaux mails (assistant)" //nolint:misspell // stored channel title shared with Python

// MailRecipientDetail is one resolved mail recipient with its normalized address and optional known person link.
type MailRecipientDetail struct {
	Address  string
	PersonID *int64
	Name     string
}

// MailOpenPrepared carries the resolved mail data built at `preflight open` time (`services_mail.preparer_ouverture`).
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

// NormalizeMailRecipientAddress normalizes an explicit email address for writing, returning false when unreadable
// (`mp.normaliser_adresse`).
func NormalizeMailRecipientAddress(raw string) (string, bool) {
	return writeAddress(raw)
}

// MailBlindCopyRefusal refuses declared BCC recipients when the connector cannot set and verify blind copies
// (`refus_copie_cachee`).
func MailBlindCopyRefusal(bcc []string, supported bool, provider string, tr *Translator) []Refusal {
	if len(bcc) == 0 || supported {
		return nil
	}
	return []Refusal{{
		Code:      CodeBlindCopy,
		RuleFirst: true,
		Rule:      "destinataires", //nolint:misspell // rule label shared with Python
		Reason:    tr.T("msg.services_mail.bcc_not_supported", StringParam("connecteur", provider)),
	}}
}

// DomainAlertWarning formats one out-of-domain recipient warning (`_avertissement_domaine`).
func DomainAlertWarning(alert DomainAlert, tr *Translator) string {
	return tr.T("msg.services_mail.recipient_outside_domain",
		StringParam("adresse", alert.Address), StringParam("role", alert.Role)) //nolint:misspell // catalogue param shared with Python
}

// MailBeyondProposal reports whether a mail reply goes beyond what a proposal shows: any attached/inline file, or
// recipients differing from the original sender alone (`depasse_proposition`).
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

// MailOpenRecipients extracts the deduplicated known person ids and ordered recipient lines across To, Cc, and Bcc
// (`pids_et_destinataires`).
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

// MailOpenRenderValue renders the `mail` block of `preflight open` in Python's exact key order (`rendu_ouverture`).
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

// MailOpenNextStep is the next-step hint for a mail operation pre-flight (`next_step_mail`).
func MailOpenNextStep(reference, operation string, tr *Translator) string {
	return tr.M("msg.services_preflight.next_step_mail",
		StringParam("ref", reference),
		StringParam("operation", tr.Name(CategoryCommands, operation)))
}

// CutExternalReason trims an external error detail to at most 200 runes (`str(e)[:200]`).
func CutExternalReason(text string) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) <= 200 {
		return text
	}
	return string(runes[:200])
}
