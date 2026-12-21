// Guarded Gmail mail and chat writes (ported from `assistant/connecteurs/gmail/connecteur.py`): every outbound
// mail enforces WriteAuthorization, verifies ENVOI=direct unless DraftOnly is requested, creates a MIME draft, reads it
// back via format=raw, verifies recipients, attachments, inline images, and subject, and only then calls drafts.send.
// Any failure before drafts.send deletes the draft and stays certain; SendChat refuses clearly.

package gmail

import (
	"context"
	"encoding/base64"
	"errors"
	"html"
	"net/http"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	maxMIMEMessageBytes = 5 * 1024 * 1024
	maxErrorDetailRunes = 200
)

// SendChat verifies pre-flight authorization first, then refuses because Gmail has no chat streams.
func (c *Connector) SendChat(
	_ context.Context,
	authorization core.WriteAuthorization,
	message core.ChatMessageWrite,
) (core.WriteReceipt, error) {
	tr := c.environment.Translator
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: tr.T("msg.gmail_connecteur.no_chat"),
	}
}

// SendOwnerMail sends a plain-text notification mail to the owner's Gmail profile address alone.
func (c *Connector) SendOwnerMail(
	ctx context.Context,
	authorization core.WriteAuthorization,
	mail core.OwnerMailWrite,
) (core.WriteReceipt, error) {
	tr := c.environment.Translator
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, tr); err != nil {
		return core.WriteReceipt{}, err
	}
	if err := c.requireDirectSend(); err != nil {
		return core.WriteReceipt{}, err
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.WriteReceipt{}, certain(err)
	}
	if owner.Mail == "" {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.gmail_connecteur.account_address_not_found"),
		}
	}
	htmlBody := strings.ReplaceAll(html.EscapeString(mail.Text), "\n", "<br>")
	receipt, err := c.executeDraft(ctx, draftSpec{
		operation:  core.MailCreate,
		recipients: core.MailRecipients{To: []string{owner.Mail}},
		subject:    mail.Subject,
		htmlBody:   htmlBody,
	})
	if err != nil {
		return core.WriteReceipt{}, err
	}
	return receipt.WriteReceipt, nil
}

// WriteMail creates a verified Gmail draft and sends it unless DraftOnly is true.
func (c *Connector) WriteMail(
	ctx context.Context,
	authorization core.WriteAuthorization,
	mail core.MailWrite,
) (core.MailReceipt, error) {
	tr := c.environment.Translator
	if err := authorization.Permit(core.PreflightActionMail, core.WriteMailRef(mail.Operation), tr); err != nil {
		return core.MailReceipt{}, err
	}
	if !mail.DraftOnly {
		if err := c.requireDirectSend(); err != nil {
			return core.MailReceipt{}, err
		}
	}
	recipients, err := c.declaredRecipients(mail.Recipients)
	if err != nil {
		return core.MailReceipt{}, err
	}
	if forbidden := core.ForbiddenRecipients(recipients, mail.Forbidden); len(forbidden) > 0 {
		return core.MailReceipt{}, &core.ConnectorError{Code: core.CodeExternal, Reason: tr.T(
			"msg.gmail_connecteur.blacklisted_recipient", core.StringParam("addresses", strings.Join(forbidden, ", ")))}
	}
	mail.Recipients = recipients
	switch mail.Operation {
	case core.MailCreate:
		return c.executeDraft(ctx, draftSpec{
			operation:  core.MailCreate,
			recipients: mail.Recipients,
			subject:    mail.Subject,
			htmlBody:   mail.HTMLBody,
			files:      mail.Files,
			draftOnly:  mail.DraftOnly,
		})
	case core.MailReply:
		return c.replyMail(ctx, mail)
	case core.MailForward:
		return c.forwardMail(ctx, mail)
	default:
		return core.MailReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(mail.Operation))),
		}
	}
}

func (c *Connector) requireDirectSend() error {
	direct, err := isDirectSend(c.environment)
	if err != nil {
		return err
	}
	if !direct {
		return &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.environment.Translator.M("msg.gmail_connecteur.draft_mode"),
		}
	}
	return nil
}

func (c *Connector) declaredRecipients(declared core.MailRecipients) (core.MailRecipients, error) {
	tr := c.environment.Translator
	var out core.MailRecipients
	for _, role := range []struct {
		from []string
		to   *[]string
	}{{declared.To, &out.To}, {declared.Cc, &out.Cc}, {declared.Bcc, &out.Bcc}} {
		for _, raw := range role.from {
			address, readable := core.NormalizeMailAddress(raw)
			if !readable {
				return core.MailRecipients{}, &core.ConnectorError{
					Code:   core.CodeExternal,
					Reason: tr.T("msg.gmail_connecteur.address_unreadable", core.StringParam("address", raw)),
				}
			}
			if !slices.Contains(*role.to, address) {
				*role.to = append(*role.to, address)
			}
		}
	}
	if len(out.To) == 0 {
		return core.MailRecipients{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.gmail_connecteur.no_primary_recipient"),
		}
	}
	return out, nil
}

func (c *Connector) replyMail(ctx context.Context, mail core.MailWrite) (core.MailReceipt, error) {
	raw, err := c.readOriginalMail(ctx, mail.OriginalRef)
	if err != nil {
		return core.MailReceipt{}, err
	}
	headers := headerMap(raw.Payload)
	origSubject := strings.TrimSpace(wire.DecodeHeader(headers["subject"]))
	subject := core.FinalMailSubject(core.MailReply, mail.Subject, origSubject)
	var extra map[string]string
	if mid := strings.Join(strings.Fields(headers["message-id"]), " "); mid != "" {
		extra = map[string]string{
			"In-Reply-To": mid,
			"References":  strings.Join(strings.Fields(headers["references"]+" "+mid), " "),
		}
	}
	threadID := ""
	if sameThread(subject, origSubject) {
		threadID = raw.ThreadID
	}
	return c.executeDraft(ctx, draftSpec{
		operation:    core.MailReply,
		recipients:   mail.Recipients,
		subject:      subject,
		htmlBody:     mail.HTMLBody,
		files:        mail.Files,
		extraHeaders: extra,
		threadID:     threadID,
		draftOnly:    mail.DraftOnly,
	})
}

func (c *Connector) forwardMail(ctx context.Context, mail core.MailWrite) (core.MailReceipt, error) {
	tr := c.environment.Translator
	raw, err := c.readOriginalMail(ctx, mail.OriginalRef)
	if err != nil {
		return core.MailReceipt{}, err
	}
	text, described, _, err := bodyAndFiles(raw.Payload, c.partFetcher(ctx, raw.ID))
	if err != nil {
		return core.MailReceipt{}, originalAttachmentsError(err, tr)
	}
	carried, err := c.fetchOriginalAttachments(ctx, raw, described)
	if err != nil {
		return core.MailReceipt{}, originalAttachmentsError(err, tr)
	}
	announced := make([]core.MailFile, len(mail.OriginalFiles))
	for i, f := range mail.OriginalFiles {
		announced[i] = core.MailFile{Name: f.Name, Size: f.Size}
	}
	actual := make([]core.MailFile, len(carried))
	for i, f := range carried {
		actual[i] = core.MailFile{Name: f.Name, Size: int64(len(f.Content))}
	}
	if gaps := core.CompareDraftAttachments(announced, actual, tr); len(gaps) > 0 {
		return core.MailReceipt{}, core.AttachmentsMismatch(&core.ConnectorError{
			Code:   core.CodeExternal,
			Gaps:   gaps,
			Reason: tr.T("msg.gmail_connecteur.original_attachments_differ"),
		})
	}
	origSubject := strings.TrimSpace(wire.DecodeHeader(headerMap(raw.Payload)["subject"]))
	subject := core.FinalMailSubject(core.MailForward, mail.Subject, origSubject)
	fullHTML := mail.HTMLBody + forwardCitation(raw, text, tr)
	allFiles := append(slices.Clone(mail.Files), carried...)
	return c.executeDraft(ctx, draftSpec{
		operation:  core.MailForward,
		recipients: mail.Recipients,
		subject:    subject,
		htmlBody:   fullHTML,
		files:      allFiles,
		draftOnly:  mail.DraftOnly,
	})
}

func (c *Connector) readOriginalMail(ctx context.Context, ref string) (gmailMessage, error) {
	raw, err := c.readRawMail(ctx, ref, "full")
	if err == nil {
		return raw, nil
	}
	failure := certain(err)
	if !failure.StaleReference {
		failure.Reason = c.environment.Translator.T(
			"msg.gmail_connecteur.original_not_read",
			core.StringParam("detail", wire.TruncateRunes(failure.Reason, maxErrorDetailRunes)),
		)
	}
	return gmailMessage{}, failure
}

func (c *Connector) fetchOriginalAttachments(
	ctx context.Context,
	raw gmailMessage,
	described []core.SourceFile,
) ([]core.OutgoingFile, error) {
	byID := map[string]*gmailPart{}
	for _, p := range leafParts(raw.Payload) {
		byID[partID(p)] = p
	}
	carried := make([]core.OutgoingFile, 0, len(described))
	for _, d := range described {
		part := byID[d.ID]
		if part == nil {
			return nil, &core.ConnectorError{
				Code:   core.CodeExternal,
				Reason: c.environment.Translator.T("msg.gmail_connecteur.attachment_not_found"),
			}
		}
		content, err := c.readPartBytes(ctx, raw.ID, part, maxFileBytes)
		if err != nil {
			return nil, err
		}
		carried = append(carried, core.OutgoingFile{Name: d.Name, Type: d.Type, Content: content})
	}
	return carried, nil
}

func originalAttachmentsError(err error, tr *core.Translator) error {
	failure := certain(err)
	failure.Reason = tr.T(
		"msg.gmail_connecteur.original_attachments_not_read",
		core.StringParam("detail", wire.TruncateRunes(failure.Reason, maxErrorDetailRunes)),
	)
	return failure
}

type draftSpec struct {
	operation    string
	recipients   core.MailRecipients
	subject      string
	htmlBody     string
	files        []core.OutgoingFile
	extraHeaders map[string]string
	threadID     string
	draftOnly    bool
}

func (c *Connector) executeDraft(ctx context.Context, spec draftSpec) (core.MailReceipt, error) {
	tr := c.environment.Translator
	if err := c.checkPreBuildSize(spec.files); err != nil {
		return core.MailReceipt{}, err
	}
	rawMIME, err := buildOutgoingMIME(outgoingMIMEInput{
		To:           spec.recipients.To,
		Cc:           spec.recipients.Cc,
		Bcc:          spec.recipients.Bcc,
		Subject:      spec.subject,
		HTMLBody:     spec.htmlBody,
		Files:        spec.files,
		ExtraHeaders: spec.extraHeaders,
	}, tr)
	if err != nil {
		return core.MailReceipt{}, err
	}
	if int64(len(rawMIME)) > maxMIMEMessageBytes {
		return core.MailReceipt{}, &core.ConnectorError{
			Code: core.CodeExternal,
			Reason: tr.T(
				"msg.gmail_connecteur.message_too_big",
				core.IntParam("size", int64(len(rawMIME))),
				core.IntParam("max", maxMIMEMessageBytes),
			),
		}
	}
	draftID, createStatus, err := c.createDraft(ctx, rawMIME, spec.threadID)
	if err != nil {
		return core.MailReceipt{}, err
	}
	verified, err := c.verifyDraft(ctx, draftID, spec)
	if err != nil {
		return core.MailReceipt{}, err
	}
	if spec.draftOnly {
		return core.MailReceipt{
			WriteReceipt: core.WriteReceipt{Status: createStatus},
			DraftRef:     draftID,
			Verified:     verified,
		}, nil
	}
	return c.sendDraft(ctx, draftID, verified)
}

func (c *Connector) checkPreBuildSize(files []core.OutgoingFile) error {
	var total int64
	for _, f := range files {
		total += int64(len(f.Content))
		if total > maxMIMEMessageBytes {
			return &core.ConnectorError{
				Code: core.CodeExternal,
				Reason: c.environment.Translator.T(
					"msg.gmail_connecteur.message_too_big",
					core.IntParam("size", total),
					core.IntParam("max", maxMIMEMessageBytes),
				),
			}
		}
	}
	return nil
}

func (c *Connector) createDraft(ctx context.Context, rawMIME []byte, threadID string) (string, int, error) {
	tr := c.environment.Translator
	msg := map[string]string{
		"raw": base64.URLEncoding.EncodeToString(rawMIME),
	}
	if threadID != "" {
		msg["threadId"] = threadID
	}
	resp, err := c.api.writeGmail(ctx, http.MethodPost, "/drafts", map[string]any{"message": msg})
	if err != nil {
		failure := certain(err)
		failure.Reason = tr.T(
			"msg.gmail_connecteur.draft_not_created",
			core.StringParam("detail", wire.TruncateRunes(failure.Reason, maxErrorDetailRunes)),
		)
		return "", 0, failure
	}
	draftID := replyOf[struct {
		ID string `json:"id"`
	}](resp).ID
	if strings.TrimSpace(draftID) == "" {
		return "", 0, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.gmail_connecteur.draft_no_id"),
		}
	}
	return draftID, resp.Status, nil
}

func (c *Connector) verifyDraft(ctx context.Context, draftID string, spec draftSpec) (core.MailContent, error) {
	tr := c.environment.Translator
	var reread struct {
		Message struct {
			Raw string `json:"raw"`
		} `json:"message"`
	}
	if err := c.api.get(ctx, "/drafts/"+wire.QuotePath(draftID)+"?format=raw", &reread); err != nil {
		return core.MailContent{}, c.abandonDraft(ctx, draftID, certain(err), nil,
			tr.T("msg.gmail_connecteur.draft_not_reread", core.StringParam("type", certain(err).Code)))
	}
	rawBytes, err := decodeBase64URL(reread.Message.Raw)
	if err != nil || len(rawBytes) == 0 {
		return core.MailContent{}, c.abandonDraft(ctx, draftID, &core.ConnectorError{Code: core.CodeExternal}, nil,
			tr.T("msg.gmail_connecteur.draft_not_reread", core.StringParam("type", "raw")))
	}
	parsed, err := parseDraftMIME(rawBytes)
	if err != nil {
		return core.MailContent{}, c.abandonDraft(ctx, draftID, &core.ConnectorError{Code: core.CodeExternal}, nil,
			tr.T("msg.gmail_connecteur.draft_not_reread", core.StringParam("type", "mime")))
	}
	actualRecipients := core.MailRecipients{To: parsed.To, Cc: parsed.Cc, Bcc: parsed.Bcc}
	if recGaps := core.CompareMailRecipients(spec.recipients, actualRecipients); len(recGaps) > 0 {
		detail := core.DescribeRecipientGap(spec.recipients, actualRecipients, tr)
		abandoned := c.abandonDraft(ctx, draftID, &core.ConnectorError{Code: core.CodeExternal}, []string{detail},
			tr.T("msg.gmail_connecteur.draft_recipients_differ", core.StringParam("detail", detail)))
		return core.MailContent{}, core.RecipientsMismatch(abandoned, spec.recipients, actualRecipients)
	}
	if gaps := draftFileGaps(spec.files, parsed, tr); len(gaps) > 0 {
		return core.MailContent{}, core.AttachmentsMismatch(c.abandonDraft(ctx, draftID,
			&core.ConnectorError{Code: core.CodeExternal}, gaps, tr.T("msg.gmail_connecteur.draft_attachments_differ",
				core.StringParam("detail", strings.Join(gaps, tr.ListSeparator())))))
	}
	if strings.Join(strings.Fields(parsed.Subject), " ") != strings.Join(strings.Fields(spec.subject), " ") {
		return core.MailContent{}, c.abandonDraft(ctx, draftID, &core.ConnectorError{Code: core.CodeExternal}, nil,
			tr.T("msg.gmail_connecteur.draft_subject_differs"))
	}
	return core.MailContent{
		Operation:  spec.operation,
		Subject:    parsed.Subject,
		Recipients: actualRecipients,
		Files:      parsed.Files,
	}, nil
}

func draftFileGaps(files []core.OutgoingFile, parsed parsedDraftMIME, tr *core.Translator) []string {
	announcedFiles := []core.MailFile{}
	announcedImages := []core.MailFile{}
	for _, f := range files {
		item := core.MailFile{Name: f.Name, Size: int64(len(f.Content)), ContentID: f.ContentID}
		if item.IsInline() {
			announcedImages = append(announcedImages, item)
		} else {
			announcedFiles = append(announcedFiles, item)
		}
	}
	fileGaps := core.CompareDraftAttachments(announcedFiles, parsed.Files, tr)
	imageGaps := core.CompareDraftImages(announcedImages, parsed.Images, tr)
	return append(fileGaps, imageGaps...)
}

func (c *Connector) sendDraft(ctx context.Context, draftID string, verified core.MailContent) (core.MailReceipt, error) {
	resp, err := c.api.writeGmail(ctx, http.MethodPost, "/drafts/send", map[string]string{"id": draftID})
	if err == nil {
		sent := replyOf[struct {
			ID string `json:"id"`
		}](resp)
		return core.MailReceipt{
			WriteReceipt: core.WriteReceipt{Status: resp.Status, MessageRef: sent.ID},
			DraftRef:     draftID,
			Verified:     verified,
		}, nil
	}
	if core.WriteMayHaveLeft(err) {
		var failure *core.ConnectorError
		if errors.As(err, &failure) {
			copyErr := *failure
			copyErr.Leftover = core.ConnectorLeftover{DraftRef: draftID}
			return core.MailReceipt{}, &copyErr
		}
		return core.MailReceipt{}, err
	}
	failure := certain(err)
	detail := wire.TruncateRunes(failure.Reason, maxErrorDetailRunes)
	return core.MailReceipt{}, c.abandonDraft(ctx, draftID, failure, nil,
		c.environment.Translator.T("msg.gmail_connecteur.send_refused", core.StringParam("detail", detail)))
}

func (c *Connector) abandonDraft(
	ctx context.Context,
	draftID string,
	base *core.ConnectorError,
	gaps []string,
	reason string,
) error {
	_, delErr := c.api.writeGmail(context.WithoutCancel(ctx), http.MethodDelete, "/drafts/"+wire.QuotePath(draftID), nil)
	copyErr := *base
	copyErr.Reason = reason
	copyErr.Gaps = gaps
	copyErr.Leftover = core.ConnectorLeftover{
		DraftRef:     draftID,
		DraftDeleted: delErr == nil,
	}
	return &copyErr
}
