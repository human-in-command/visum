// JMAP mail writing: SendChat, SendOwnerMail, WriteMail, and recipient normalization.
package jmap

import (
	"context"
	"errors"
	"html"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const maxErrorDetailRunes = 200

type draftSpec struct {
	operation     string
	recipients    core.MailRecipients
	subject       string
	htmlBody      string
	files         []core.OutgoingFile
	reusedBlobs   []jmapBodyPart
	inReplyTo     []string
	references    []string
	draftOnly     bool
	draftMailbox  string
	sentMailbox   string
	senderAddress string
	identityID    string
}

func (c *Connector) SendChat(
	_ context.Context,
	authorization core.WriteAuthorization,
	message core.ChatMessageWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}

func (c *Connector) SendOwnerMail(
	ctx context.Context,
	authorization core.WriteAuthorization,
	mail core.OwnerMailWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	if !c.settings.directSend {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.jmap.draft_mode"),
		}
	}
	owner, err := c.ownerWithMode(ctx, false)
	if err != nil {
		return core.WriteReceipt{}, certain(err)
	}
	if owner.Mail == "" {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.jmap.account_not_found"),
		}
	}
	bodyHTML := strings.ReplaceAll(html.EscapeString(mail.Text), "\n", "<br>")
	receipt, err := c.writeMail(ctx, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{owner.Mail}},
		Subject:    mail.Subject,
		HTMLBody:   bodyHTML,
		DraftOnly:  false,
	})
	if err != nil {
		return core.WriteReceipt{}, err
	}
	return receipt.WriteReceipt, nil
}

func (c *Connector) WriteMail(
	ctx context.Context,
	authorization core.WriteAuthorization,
	mail core.MailWrite,
) (core.MailReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteMailRef(mail.Operation), c.tr); err != nil {
		return core.MailReceipt{}, err
	}
	return c.writeMail(ctx, mail)
}

func (c *Connector) writeMail(ctx context.Context, mail core.MailWrite) (core.MailReceipt, error) {
	if !mail.DraftOnly && !c.settings.directSend {
		return core.MailReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.jmap.draft_mode"),
		}
	}
	recipients, err := c.normalizeRecipients(mail.Recipients)
	if err != nil {
		return core.MailReceipt{}, err
	}
	if forbidden := core.ForbiddenRecipients(recipients, mail.Forbidden); len(forbidden) > 0 {
		return core.MailReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.connecteurs.blacklisted_recipient", core.StringParam("addresses", strings.Join(forbidden, ", "))),
		}
	}
	mail.Recipients = recipients

	switch mail.Operation {
	case core.MailCreate:
		return c.executeMailWrite(ctx, mail, mail.Subject, mail.HTMLBody, nil, nil, nil)
	case core.MailReply:
		orig, readErr := c.readMailWithMode(ctx, mail.OriginalRef, false)
		if readErr != nil {
			return core.MailReceipt{}, certain(readErr)
		}
		subject := core.FinalMailSubject(core.MailReply, mail.Subject, orig.Subject)
		var inReplyTo, refs []string
		if orig.InternetMessageID != "" {
			inReplyTo = []string{orig.InternetMessageID}
			refs = []string{orig.InternetMessageID}
		}
		return c.executeMailWrite(ctx, mail, subject, mail.HTMLBody, nil, inReplyTo, refs)
	case core.MailForward:
		return c.forwardMail(ctx, mail)
	default:
		return core.MailReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(mail.Operation))),
		}
	}
}

func (c *Connector) forwardMail(ctx context.Context, mail core.MailWrite) (core.MailReceipt, error) {
	orig, err := c.readMailWithMode(ctx, mail.OriginalRef, false)
	if err != nil {
		return core.MailReceipt{}, certain(err)
	}
	announced := make([]core.MailFile, len(mail.OriginalFiles))
	for i, f := range mail.OriginalFiles {
		announced[i] = core.MailFile{Name: f.Name, Size: f.Size}
	}
	actual := make([]core.MailFile, len(orig.Attachments))
	reused := make([]jmapBodyPart, len(orig.Attachments))
	for i, f := range orig.Attachments {
		actual[i] = core.MailFile{Name: f.Name, Size: f.Size}
		reused[i] = jmapBodyPart{BlobID: f.ID, Name: f.Name, Type: f.Type, Size: f.Size, Disposition: "attachment"}
	}
	if gaps := core.CompareDraftAttachments(announced, actual, c.tr); len(gaps) > 0 {
		return core.MailReceipt{}, core.AttachmentsMismatch(&core.ConnectorError{
			Code:   core.CodeExternal,
			Gaps:   gaps,
			Reason: c.tr.M("msg.jmap.original_attachments_differ"),
		})
	}
	subject := core.FinalMailSubject(core.MailForward, mail.Subject, orig.Subject)
	bodyHTML := mail.HTMLBody + "<br><br><blockquote>" + html.EscapeString(orig.Body) + "</blockquote>"
	return c.executeMailWrite(ctx, mail, subject, bodyHTML, reused, nil, nil)
}

func (c *Connector) executeMailWrite(
	ctx context.Context,
	mail core.MailWrite,
	subject, htmlBody string,
	reusedBlobs []jmapBodyPart,
	inReplyTo, refs []string,
) (core.MailReceipt, error) {
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return core.MailReceipt{}, certain(err)
	}
	mailboxes, err := c.fetchMailboxesWithMode(ctx, sess, false)
	if err != nil {
		return core.MailReceipt{}, certain(err)
	}
	draftMailbox := findMailboxByRole(mailboxes, "drafts")
	if draftMailbox == "" {
		return core.MailReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.jmap.mailbox_not_found", core.StringParam("role", "drafts")),
		}
	}
	sentMailbox := findMailboxByRole(mailboxes, "sent")
	owner, err := c.ownerWithMode(ctx, false)
	if err != nil {
		return core.MailReceipt{}, certain(err)
	}
	identityID := ""
	if !mail.DraftOnly {
		identityID, err = c.resolveSubmissionIdentity(ctx, sess, owner.Mail)
		if err != nil {
			return core.MailReceipt{}, certain(err)
		}
	}
	spec := draftSpec{
		operation:     mail.Operation,
		recipients:    mail.Recipients,
		subject:       subject,
		htmlBody:      htmlBody,
		files:         mail.Files,
		reusedBlobs:   reusedBlobs,
		inReplyTo:     inReplyTo,
		references:    refs,
		draftOnly:     mail.DraftOnly,
		draftMailbox:  draftMailbox,
		sentMailbox:   sentMailbox,
		senderAddress: owner.Mail,
		identityID:    identityID,
	}
	draftID, createStatus, err := c.createDraft(ctx, sess, spec)
	if err != nil {
		return core.MailReceipt{}, err
	}
	verified, err := c.verifyDraft(ctx, sess, draftID, spec)
	if err != nil {
		return core.MailReceipt{}, err
	}
	if spec.draftOnly {
		return core.MailReceipt{
			WriteReceipt: core.WriteReceipt{Status: createStatus, MessageRef: messageRef(draftID)},
			DraftRef:     messageRef(draftID),
			Verified:     verified,
		}, nil
	}
	return c.submitDraft(ctx, sess, draftID, spec, verified)
}

func (c *Connector) normalizeRecipients(in core.MailRecipients) (core.MailRecipients, error) {
	clean := func(list []string) ([]string, error) {
		out := []string{}
		for _, raw := range list {
			addr, ok := core.NormalizeMailAddress(raw)
			if !ok {
				return nil, &core.ConnectorError{
					Code:   core.CodeExternal,
					Reason: c.tr.T("msg.connecteurs.unreadable_address", core.StringParam("address", core.PythonRepr(raw))),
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
	if len(to) == 0 {
		return core.MailRecipients{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.connecteurs.no_primary_recipient"),
		}
	}
	cc, err := clean(in.Cc)
	if err != nil {
		return core.MailRecipients{}, err
	}
	bcc, err := clean(in.Bcc)
	if err != nil {
		return core.MailRecipients{}, err
	}
	return core.MailRecipients{To: to, Cc: cc, Bcc: bcc}, nil
}

func extractMailRecipients(em jmapEmail) core.MailRecipients {
	extract := func(list []jmapAddress) []string {
		out := []string{}
		for _, item := range list {
			if addr, ok := core.NormalizeMailAddress(item.Email); ok && !slices.Contains(out, addr) {
				out = append(out, addr)
			}
		}
		return out
	}
	return core.MailRecipients{
		To:  extract(em.To),
		Cc:  extract(em.Cc),
		Bcc: extract(em.Bcc),
	}
}

func announcedMailFiles(spec draftSpec) []core.MailFile {
	out := make([]core.MailFile, 0, len(spec.files)+len(spec.reusedBlobs))
	for _, f := range spec.files {
		if f.ContentID != "" {
			continue
		}
		out = append(out, core.MailFile{Name: wire.SafeFileName(f.Name), Size: int64(len(f.Content))})
	}
	for _, r := range spec.reusedBlobs {
		out = append(out, core.MailFile{Name: wire.SafeFileName(r.Name), Size: r.Size})
	}
	return out
}

func actualMailFiles(parts []jmapBodyPart) []core.MailFile {
	out := make([]core.MailFile, 0, len(parts))
	for _, p := range parts {
		out = append(out, core.MailFile{Name: wire.SafeFileName(p.Name), Size: p.Size})
	}
	return out
}

func certain(err error) *core.ConnectorError {
	if err == nil {
		return nil
	}
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		copyErr := *failure
		if copyErr.Code == core.CodeWriteUncertain {
			copyErr.Code = core.CodeExternal
		}
		return &copyErr
	}
	return &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
}
