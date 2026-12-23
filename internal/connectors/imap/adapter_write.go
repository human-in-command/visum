// IMAP/SMTP write-port implementation: guarded draft creation, pre-flight verification,
// defense-in-depth MIME read-back, Bcc stripping, and SMTP delivery.

package imap

import (
	"context"
	"errors"
	"html"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// SendChat checks pre-flight authorization first, then reports that IMAP/SMTP has no chat.
func (a *Adapter) SendChat(_ context.Context, authorization core.WriteAuthorization, message core.ChatMessageWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, a.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, &core.ConnectorError{Code: core.CodeExternal, Reason: a.tr.T("msg.imap_connecteur.no_chat")} //nolint:misspell // catalogue key shared with Python
}

// SendOwnerMail sends a plain-text notification mail to the owner alone when ENVOI=direct.
func (a *Adapter) SendOwnerMail(ctx context.Context, authorization core.WriteAuthorization, mail core.OwnerMailWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, a.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	if a.cfg.sendMode != sendModeDirect {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: a.tr.M("msg.imap_connecteur.draft_mode"), //nolint:misspell // catalogue key shared with Python
		}
	}
	bodyHTML := strings.ReplaceAll(html.EscapeString(mail.Text), "\n", "<br>")
	receipt, err := a.deliverOrDraft(ctx, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{a.cfg.fromEmail}},
		Subject:    mail.Subject,
		HTMLBody:   bodyHTML,
		DraftOnly:  false,
	}, mail.Subject, bodyHTML, nil, nil)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	return receipt.WriteReceipt, nil
}

// WriteMail creates a checked draft in IMAP Drafts or sends a verified RFC-5322 email via SMTP.
func (a *Adapter) WriteMail(ctx context.Context, authorization core.WriteAuthorization, mail core.MailWrite) (core.MailReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteMailRef(mail.Operation), a.tr); err != nil {
		return core.MailReceipt{}, err
	}
	if !mail.DraftOnly && a.cfg.sendMode != sendModeDirect {
		return core.MailReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: a.tr.M("msg.imap_connecteur.draft_mode"), //nolint:misspell // catalogue key shared with Python
		}
	}
	recipients, err := a.normalizeRecipients(mail.Recipients)
	if err != nil {
		return core.MailReceipt{}, err
	}
	if forbidden := core.ForbiddenRecipients(recipients, mail.Forbidden); len(forbidden) > 0 {
		return core.MailReceipt{}, &core.ConnectorError{Code: core.CodeExternal, Reason: a.tr.T(
			"msg.connecteurs.blacklisted_recipient", core.StringParam("addresses", strings.Join(forbidden, ", ")))}
	}
	mail.Recipients = recipients

	switch mail.Operation {
	case core.MailCreate:
		return a.deliverOrDraft(ctx, mail, mail.Subject, mail.HTMLBody, mail.Files, nil)
	case core.MailReply:
		orig, readErr := a.ReadMail(ctx, mail.OriginalRef)
		if readErr != nil {
			return core.MailReceipt{}, readErr
		}
		subject := core.FinalMailSubject(core.MailReply, mail.Subject, orig.Subject)
		var extra map[string]string
		if orig.InternetMessageID != "" {
			extra = map[string]string{
				"In-Reply-To": orig.InternetMessageID,
				"References":  orig.InternetMessageID,
			}
		}
		return a.deliverOrDraft(ctx, mail, subject, mail.HTMLBody, mail.Files, extra)
	case core.MailForward:
		return a.forwardMail(ctx, mail)
	default:
		return core.MailReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: a.tr.T("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(mail.Operation))),
		}
	}
}

func (a *Adapter) forwardMail(ctx context.Context, mail core.MailWrite) (core.MailReceipt, error) {
	folder, uid := SplitRef(mail.OriginalRef, a.cfg.imapFolder)
	if err := a.checkRef(folder, uid); err != nil {
		return core.MailReceipt{}, err
	}
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return core.MailReceipt{}, err
	}
	original, fetchErr := a.fetchRaw(ctx, cli, folder, uid)
	cli.logout(ctx)
	if fetchErr != nil {
		return core.MailReceipt{}, fetchErr
	}
	if original.cut {
		return core.MailReceipt{}, a.cutMailAttachments()
	}
	orig, err := a.parseFetched(folder+":"+uid, original)
	if err != nil {
		return core.MailReceipt{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable RFC-5322 message"}
	}
	origFiles, origPayloads, err := ExtractAttachments(original.raw)
	if err != nil {
		return core.MailReceipt{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable RFC-5322 message"}
	}

	announced := make([]core.MailFile, len(mail.OriginalFiles))
	for i, f := range mail.OriginalFiles {
		announced[i] = core.MailFile{Name: f.Name, Size: f.Size}
	}
	actual := make([]core.MailFile, len(origFiles))
	carried := make([]core.OutgoingFile, len(origFiles))
	for i, f := range origFiles {
		payload := origPayloads[f.ID]
		actual[i] = core.MailFile{Name: f.Name, Size: int64(len(payload))}
		carried[i] = core.OutgoingFile{Name: f.Name, Type: f.Type, Content: payload}
	}
	if gaps := core.CompareDraftAttachments(announced, actual, a.tr); len(gaps) > 0 {
		return core.MailReceipt{}, core.AttachmentsMismatch(&core.ConnectorError{
			Code:   core.CodeExternal,
			Gaps:   gaps,
			Reason: a.tr.T("msg.imap_connecteur.original_attachments_differ"), //nolint:misspell // catalogue key shared with Python
		})
	}
	subject := core.FinalMailSubject(core.MailForward, mail.Subject, orig.Subject)
	bodyHTML := mail.HTMLBody + ForwardCitationHTML(orig)
	allFiles := append(slices.Clone(mail.Files), carried...)
	return a.deliverOrDraft(ctx, mail, subject, bodyHTML, allFiles, nil)
}

func (a *Adapter) normalizeRecipients(in core.MailRecipients) (core.MailRecipients, error) {
	clean := func(list []string) ([]string, error) {
		var out []string
		for _, raw := range list {
			addr, ok := core.NormalizeMailAddress(raw)
			if !ok {
				return nil, &core.ConnectorError{
					Code:   core.CodeExternal,
					Reason: a.tr.T("msg.connecteurs.unreadable_address", core.StringParam("address", core.PythonRepr(raw))),
				}
			}
			if !slices.Contains(out, addr) {
				out = append(out, addr)
			}
		}
		return out, nil
	}
	to, err := clean(in.To)
	if err != nil {
		return core.MailRecipients{}, err
	}
	cc, err := clean(in.Cc)
	if err != nil {
		return core.MailRecipients{}, err
	}
	bcc, err := clean(in.Bcc)
	if err != nil {
		return core.MailRecipients{}, err
	}
	if len(to) == 0 {
		return core.MailRecipients{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: a.tr.T("msg.connecteurs.no_primary_recipient"),
		}
	}
	return core.MailRecipients{To: to, Cc: cc, Bcc: bcc}, nil
}

func (a *Adapter) deliverOrDraft(
	ctx context.Context,
	mail core.MailWrite,
	subject string,
	bodyHTML string,
	files []core.OutgoingFile,
	extraHeaders map[string]string,
) (core.MailReceipt, error) {
	mimeBytes, err := BuildMIME(BuildMIMEInput{
		From:         a.cfg.fromEmail,
		To:           mail.Recipients.To,
		Cc:           mail.Recipients.Cc,
		Bcc:          mail.Recipients.Bcc,
		Subject:      subject,
		HTMLBody:     bodyHTML,
		Files:        files,
		ExtraHeaders: extraHeaders,
		Date:         a.clock.Now(),
	})
	if err != nil {
		return core.MailReceipt{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "build RFC-5322 message"}
	}
	if len(mimeBytes) > maxMIMEMsgBytes {
		return core.MailReceipt{}, &core.ConnectorError{
			Code: core.CodeExternal,
			Reason: a.tr.T("msg.imap_connecteur.message_too_large", //nolint:misspell // catalogue key shared with Python
				core.IntParam("size", int64(len(mimeBytes))), core.IntParam("limit", maxMIMEMsgBytes)),
		}
	}
	expectedFiles := sealedMailFiles(files)
	parsed, err := a.verifyMIMEBytes(mimeBytes, mail.Recipients, expectedFiles, subject, true)
	if err != nil {
		return core.MailReceipt{}, err
	}
	verified := core.MailContent{
		Operation:  mail.Operation,
		Subject:    parsed.Subject,
		Recipients: core.MailRecipients{To: parsed.To, Cc: parsed.Cc, Bcc: parsed.Bcc},
		Files:      expectedFiles,
	}
	if mail.DraftOnly {
		return a.appendDraft(ctx, mimeBytes, parsed.MessageID, verified)
	}
	return a.sendCheckedSMTP(ctx, mail, mimeBytes, expectedFiles, verified)
}

func sealedMailFiles(files []core.OutgoingFile) []core.MailFile {
	expected := make([]core.MailFile, len(files))
	for i, f := range files {
		expected[i] = core.MailFile{Name: f.Name, Size: int64(len(f.Content)), Seal: core.SealBytes(f.Content)}
	}
	return expected
}

func (a *Adapter) verifyMIMEBytes(
	raw []byte,
	expectedRecipients core.MailRecipients,
	expectedFiles []core.MailFile,
	subject string,
	checkSubject bool,
) (ParsedMIME, error) {
	parsed, err := ReadBackMIME(raw)
	if err != nil {
		return ParsedMIME{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "verify RFC-5322 message"}
	}
	actualRecipients := core.MailRecipients{To: parsed.To, Cc: parsed.Cc, Bcc: parsed.Bcc}
	if gaps := core.CompareMailRecipients(expectedRecipients, actualRecipients); len(gaps) > 0 {
		return ParsedMIME{}, core.RecipientsMismatch(&core.ConnectorError{
			Code: core.CodeExternal,
			Reason: a.tr.T("msg.imap_connecteur.recipients_differ", //nolint:misspell // catalogue key shared with Python
				core.StringParam("gaps", core.DescribeRecipientGap(expectedRecipients, actualRecipients, a.tr))),
		}, expectedRecipients, actualRecipients)
	}
	if fileGaps := core.CompareDraftAttachments(expectedFiles, parsed.Files, a.tr); len(fileGaps) > 0 {
		return ParsedMIME{}, core.AttachmentsMismatch(&core.ConnectorError{
			Code: core.CodeExternal,
			Gaps: fileGaps,
			Reason: a.tr.T("msg.imap_connecteur.attachments_differ", //nolint:misspell // catalogue key shared with Python
				core.StringParam("gaps", strings.Join(fileGaps, a.tr.ListSeparator()))),
		})
	}
	if checkSubject && strings.Join(strings.Fields(parsed.Subject), " ") != strings.Join(strings.Fields(subject), " ") {
		return ParsedMIME{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: a.tr.T("msg.imap_connecteur.subject_differs"), //nolint:misspell // catalogue key shared with Python
		}
	}
	return parsed, nil
}

func (a *Adapter) appendDraft(ctx context.Context, mimeBytes []byte, messageID string, verified core.MailContent) (core.MailReceipt, error) {
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return core.MailReceipt{}, err
	}
	appendErr := cli.appendMessage(ctx, a.cfg.imapDrafts, `\Draft`, a.clock.Now(), mimeBytes)
	cli.logout(ctx)
	if appendErr != nil {
		if errors.Is(appendErr, errAppendRefused) {
			return core.MailReceipt{}, &core.ConnectorError{
				Code:   core.CodeExternal,
				Reason: a.tr.T("msg.imap_connecteur.append_refused", core.StringParam("folder", a.cfg.imapDrafts)), //nolint:misspell // catalogue key shared with Python
			}
		}
		return core.MailReceipt{}, appendErr
	}
	draftID := messageID
	if draftID == "" {
		draftID = "draft"
	}
	return core.MailReceipt{
		WriteReceipt: core.WriteReceipt{Status: 200},
		DraftRef:     a.cfg.imapDrafts + ":" + draftID,
		Verified:     verified,
	}, nil
}

func (a *Adapter) sendCheckedSMTP(
	ctx context.Context,
	mail core.MailWrite,
	mimeBytes []byte,
	expectedFiles []core.MailFile,
	verified core.MailContent,
) (core.MailReceipt, error) {
	delivered := StripBccHeader(mimeBytes)
	expectedDelivered := core.MailRecipients{To: mail.Recipients.To, Cc: mail.Recipients.Cc}
	if _, err := a.verifyMIMEBytes(delivered, expectedDelivered, expectedFiles, "", false); err != nil {
		return core.MailReceipt{}, err
	}
	envelope := make([]string, 0, len(mail.Recipients.To)+len(mail.Recipients.Cc)+len(mail.Recipients.Bcc))
	envelope = append(envelope, mail.Recipients.To...)
	envelope = append(envelope, mail.Recipients.Cc...)
	envelope = append(envelope, mail.Recipients.Bcc...)

	refused, err := sendSMTP(ctx, a.cfg, a.opts, a.tr, a.cfg.fromEmail, envelope, delivered)
	if err != nil {
		return core.MailReceipt{}, err
	}
	if a.cfg.imapSent != "" {
		if cli, openErr := openIMAP(ctx, a.cfg, a.opts, a.tr); openErr == nil {
			_ = cli.appendMessage(ctx, a.cfg.imapSent, `\Seen`, a.clock.Now(), mimeBytes)
			cli.logout(ctx)
		}
	}
	return core.MailReceipt{
		WriteReceipt:      core.WriteReceipt{Status: 200, MessageRef: parsedMessageID(mimeBytes)},
		Verified:          verified,
		RefusedRecipients: refused,
	}, nil
}

func parsedMessageID(mimeBytes []byte) string {
	parsed, err := ReadBackMIME(mimeBytes)
	if err != nil {
		return ""
	}
	return parsed.MessageID
}
