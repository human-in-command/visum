// Seal of an outgoing mail: the mail that leaves must be the confirmed one, part by part, then as a whole.
// The hashed bytes must stay the ones Python hashes, or confirmed seals stop matching. Pure.

package core

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

var ErrUnsealable = errors.New("this write cannot be sealed")

type MailContent struct {
	Operation  string
	Subject    string
	Recipients MailRecipients
	Files      []MailFile
}

// Operation is "" when the pre-flight is not for a mail.
type ConfirmedMail struct {
	MailContent
	Seal string
}

func joinSorted(list []string) string {
	sorted := slices.Clone(list)
	slices.Sort(sorted)
	return strings.Join(sorted, ",")
}

// Without an image or a blind copy, the seal equals that of a mail that never had them.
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

// Blind copy left out on purpose: an uncertain send must also block the same mail with another one.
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
