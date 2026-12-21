// The seal of an outgoing mail (ported from `hash_mail`, `verifier_liaison` and `cle_reservation` of
// `assistant/noyau/mail.py`): subject, recipients, attachments and images are sealed at the confirmation, and the mail
// that leaves must be that one, part by part then as a whole. The bytes hashed are the ones Python hashes. Pure.

package core

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// ErrUnsealable is the error of a value no seal nor key can be drawn from: an operation nobody knows, or a text that is
// not valid UTF-8.
var ErrUnsealable = errors.New("this write cannot be sealed")

// MailContent is everything a mail leaves with, its text aside: the pre-flight seals the text on its own.
type MailContent struct {
	Operation  string
	Subject    string
	Recipients MailRecipients
	Files      []MailFile
}

// ConfirmedMail is the mail a pre-flight was confirmed for. Operation is "" when the pre-flight is not one of a mail.
type ConfirmedMail struct {
	MailContent
	Seal string
}

// joinSorted is a list sorted then joined by commas.
func joinSorted(list []string) string {
	sorted := slices.Clone(list)
	slices.Sort(sorted)
	return strings.Join(sorted, ",")
}

// SealMail is the seal of a mail (`hash_mail`): subject, recipients by role, attachments and images. Without an image or
// a blind copy it is the seal of a mail that never knew them.
func SealMail(mail MailContent) string {
	lines := []string{"objet=" + mail.Subject,
		"to=" + joinSorted(mail.Recipients.To), "cc=" + joinSorted(mail.Recipients.Cc), "bcc=" + joinSorted(mail.Recipients.Bcc)}
	attachments, images := []MailFile{}, inlineFiles(mail.Files)
	for _, file := range mail.Files {
		if !file.IsInline() {
			attachments = append(attachments, file)
		}
	}
	slices.SortFunc(attachments, compareMailFiles)
	slices.SortFunc(images, compareMailFiles)
	for _, file := range attachments {
		lines = append(lines, "piece="+file.Name+"|"+strconv.FormatInt(file.Size, 10)+"|"+file.Seal)
	}
	for _, image := range images {
		lines = append(lines, "image="+image.Name+"|"+strconv.FormatInt(image.Size, 10)+"|"+image.Seal+"|"+image.ContentID)
	}
	return sealOf(strings.Join(lines, "\n"))
}

func mailBindingRefusal(code, reason string) Refusal {
	return Refusal{Code: code, RuleFirst: true, Rule: preflightRule, Reason: reason}
}

// MailBindingRefusals refuses a mail that is not the confirmed one (`verifier_liaison`): another operation, another list
// of recipients, another subject, another file; then the whole, by its seal.
func MailBindingRefusals(confirmed *ConfirmedMail, mail MailContent, tr *Translator) []Refusal {
	if confirmed == nil || confirmed.Operation == "" {
		return []Refusal{mailBindingRefusal(CodePreflightNotMail, tr.M("mail.preflight_non_mail"))}
	}
	refusals := []Refusal{}
	if confirmed.Operation != mail.Operation {
		refusals = append(refusals, mailBindingRefusal(CodePreflightActionDifferent, tr.T("mail.operation_differente", //nolint:misspell // name shared with Python
			StringParam("attendu", confirmed.Operation), StringParam("recu", mail.Operation))))
	}
	if len(CompareMailRecipients(confirmed.Recipients, mail.Recipients)) > 0 {
		refusals = append(refusals, mailBindingRefusal(CodePreflightRecipientsDifferent, tr.T("mail.destinataires_differents",
			StringParam("ecart", DescribeRecipientGap(confirmed.Recipients, mail.Recipients, tr)))))
	}
	if confirmed.Subject != mail.Subject {
		refusals = append(refusals, mailBindingRefusal(CodePreflightSubjectDifferent, tr.T("mail.objet_different")))
	}
	if gaps := CompareSealedFiles(confirmed.Files, mail.Files, tr); len(gaps) > 0 {
		refusals = append(refusals, mailBindingRefusal(CodePreflightAttachmentsDifferent, tr.T("mail.pieces_differentes", //nolint:misspell // name shared with Python
			StringParam("ecarts", strings.Join(gaps, tr.ListSeparator())))))
	}
	if len(refusals) == 0 && !sameSeal(confirmed.Seal, SealMail(mail)) {
		refusals = append(refusals, mailBindingRefusal(CodePreflightMailDifferent, tr.T("mail.empreinte_differente"))) //nolint:misspell // name shared with Python
	}
	return refusals
}

// MailReservationKey is the key that reserves the send of a mail (`cle_reservation`): the operation, the mail it answers
// and its visible recipients; for a new mail its subject and the seal of its text as well. The blind copy is left out on
// purpose: an uncertain send also stops the same mail with another blind copy.
func MailReservationKey(mail MailContent, messageID *int64, textSeal string) (string, error) {
	recipients := sealOf(joinSorted(mail.Recipients.To) + "|" + joinSorted(mail.Recipients.Cc))
	if recipients == "" || !slices.Contains(MailOperations, mail.Operation) {
		return "", ErrUnsealable
	}
	message := "-"
	if messageID != nil {
		message = strconv.FormatInt(*messageID, 10)
	}
	key := mail.Operation + "|" + message + "|" + recipients[:24]
	if mail.Operation != MailCreate {
		return key, nil
	}
	content := sealOf(mail.Subject + "|" + textSeal)
	if content == "" {
		return "", ErrUnsealable
	}
	return key + "|" + content[:16], nil
}
