// The writes of mail (ported from `envoyer_mail_titulaire`, `repondre_mail`, `creer_mail`, the forward and
// `_verifier_et_envoyer` of `assistant/connecteurs/m365/connecteur.py`). A mail is never sent straight: Graph makes a
// draft with the declared recipients, the draft is read again, and it leaves only when it is exactly the declared mail.
// When only a draft was asked for, the checked draft stays in the mailbox and nothing is sent.
// Until the send, every failure is certain and takes the draft away. From the send on, the draft stays: it may have left.

package m365

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const maxDraftPages = 3

var _ core.ConnectorMailWrite = (*Connector)(nil)

// outgoingRecipients are always the three lists, empty ones included: nothing is taken from the original.
type outgoingRecipients struct {
	To      []outgoingRecipient `json:"toRecipients"`
	Cc      []outgoingRecipient `json:"ccRecipients"`
	Bcc     []outgoingRecipient `json:"bccRecipients"`
	Subject string              `json:"subject,omitempty"`
}

type outgoingRecipient struct {
	Address struct {
		Address string `json:"address"`
	} `json:"emailAddress"`
}

// outgoingAnswer is a reply or a forward: the comment is our text, above the thread Graph keeps.
type outgoingAnswer struct {
	Message outgoingRecipients `json:"message"`
	Comment string             `json:"comment"`
}

type outgoingMail struct {
	outgoingRecipients
	Subject string    `json:"subject"` // sent even when it is empty
	Body    graphBody `json:"body"`
}

// graphDraft is a draft read again.
type graphDraft struct {
	To      []graphRecipient `json:"toRecipients"`
	Cc      []graphRecipient `json:"ccRecipients"`
	Bcc     []graphRecipient `json:"bccRecipients"`
	Subject string           `json:"subject"`
}

type graphDraftFile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Size      *int64 `json:"size"`
	Inline    bool   `json:"isInline"`
	ContentID string `json:"contentId"`
}

// mailDraft is the draft of one write. Its path is "" until Graph created it.
type mailDraft struct {
	*Connector
	mail   core.MailWrite
	ref    string
	path   string
	status int // the HTTP status of the creation
}

// SendOwnerMail writes to the owner alone, at the address of the account.
func (c *Connector) SendOwnerMail(ctx context.Context, authorization core.WriteAuthorization, mail core.OwnerMailWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, c.environment.Translator); err != nil {
		return core.WriteReceipt{}, err
	}
	if err := c.require(core.PartMail, core.LevelSend); err != nil {
		return core.WriteReceipt{}, err
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.WriteReceipt{}, certain(err)
	}
	if owner.Mail == "" {
		return core.WriteReceipt{}, c.refusal("msg.m365_connecteur.account_address_not_found") //nolint:misspell // catalogue key shared with Python
	}
	response, err := c.graph.write(ctx, http.MethodPost, "/me/sendMail", map[string]any{
		"message": map[string]any{"subject": mail.Subject, "body": graphBody{ContentType: "Text", Content: mail.Text},
			"toRecipients": recipientsOf([]string{owner.Mail})},
		"saveToSentItems": true})
	if err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{Status: response.Status}, nil
}

// WriteMail drafts a mail, checks the draft and sends it, unless only the draft was asked for.
func (c *Connector) WriteMail(ctx context.Context, authorization core.WriteAuthorization, mail core.MailWrite) (core.MailReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteMailRef(mail.Operation), c.environment.Translator); err != nil {
		return core.MailReceipt{}, err
	}
	need := core.LevelSend
	if mail.DraftOnly {
		need = core.LevelDraft
	}
	if err := c.require(core.PartMail, need); err != nil {
		return core.MailReceipt{}, err
	}
	var err error
	if mail.Recipients, err = c.declaredRecipients(mail.Recipients); err != nil {
		return core.MailReceipt{}, err
	}
	if forbidden := core.ForbiddenRecipients(mail.Recipients, mail.Forbidden); len(forbidden) > 0 {
		return core.MailReceipt{}, c.refusal("msg.connecteurs.blacklisted_recipient",
			core.StringParam("addresses", strings.Join(forbidden, ", ")))
	}
	if err := c.checkFileSizes(mail.Files); err != nil {
		return core.MailReceipt{}, err
	}
	draft := &mailDraft{Connector: c, mail: mail}
	if err := draft.create(ctx); err != nil {
		return core.MailReceipt{}, err
	}
	for _, file := range mail.Files {
		if err := draft.attach(ctx, file); err != nil {
			return core.MailReceipt{}, draft.abandon(ctx, err, func(string) string { return draft.beforeSend(err, "") })
		}
	}
	verified, err := draft.verify(ctx)
	if err != nil {
		return core.MailReceipt{}, err
	}
	if mail.DraftOnly { // the checked draft stays in the mailbox: no send is asked
		return core.MailReceipt{WriteReceipt: core.WriteReceipt{Status: draft.status, MessageRef: draft.ref},
			DraftRef: draft.ref, Verified: verified}, nil
	}
	return draft.send(ctx, verified)
}

func recipientsOf(addresses []string) []outgoingRecipient {
	out := make([]outgoingRecipient, len(addresses))
	for i, address := range addresses {
		out[i].Address.Address = address
	}
	return out
}

// declaredRecipients are the recipients as they are sent and compared: normalized, each once in its role.
func (c *Connector) declaredRecipients(declared core.MailRecipients) (core.MailRecipients, error) {
	var out core.MailRecipients
	for _, role := range []struct {
		from []string
		to   *[]string
	}{{declared.To, &out.To}, {declared.Cc, &out.Cc}, {declared.Bcc, &out.Bcc}} {
		for _, written := range role.from {
			address, readable := core.NormalizeMailAddress(written)
			if !readable {
				return core.MailRecipients{}, c.refusal("msg.connecteurs.unreadable_address",
					core.StringParam("address", core.PythonRepr(written)))
			}
			if !slices.Contains(*role.to, address) {
				*role.to = append(*role.to, address)
			}
		}
	}
	if len(out.To) == 0 {
		return core.MailRecipients{}, c.refusal("msg.connecteurs.no_primary_recipient")
	}
	return out, nil
}

func (c *Connector) checkFileSizes(files []core.OutgoingFile) error {
	total := int64(0)
	for _, file := range files {
		size := int64(len(file.Content))
		if size > core.MailFileMax {
			return c.refusal("msg.connecteurs.attachment_too_large", core.StringParam("name", file.Name))
		}
		total += size
	}
	if total > core.MailFilesTotalMax {
		return c.refusal("msg.connecteurs.attachments_too_large_total")
	}
	return nil
}

// create makes the draft. Graph never answers everyone by itself here: `createReplyAll` is not used.
func (d *mailDraft) create(ctx context.Context) error {
	recipients := outgoingRecipients{To: recipientsOf(d.mail.Recipients.To), Cc: recipientsOf(d.mail.Recipients.Cc),
		Bcc: recipientsOf(d.mail.Recipients.Bcc)}
	address, body, missing := "/me/messages", any(nil), "msg.m365_connecteur.no_draft_id" //nolint:misspell // catalogue key shared with Python
	call := ""
	switch d.mail.Operation {
	case core.MailCreate:
		missing = "msg.m365_connecteur.draft_creation_no_id" //nolint:misspell // catalogue key shared with Python
		body = outgoingMail{outgoingRecipients: recipients, Subject: d.mail.Subject,
			Body: graphBody{ContentType: "HTML", Content: d.mail.HTMLBody}}
	case core.MailReply, core.MailForward:
		call = "createReply"
		if d.mail.Operation == core.MailForward {
			call = "createForward"
		}
		original, err := d.mailPath(d.mail.OriginalRef)
		if err != nil {
			return err
		}
		recipients.Subject = d.mail.Subject
		address, body = original+"/"+call, outgoingAnswer{Message: recipients, Comment: d.mail.HTMLBody}
	default:
		return d.refusal("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(d.mail.Operation)))
	}
	response, err := d.graph.write(ctx, http.MethodPost, address, body)
	if err != nil {
		failure := certain(d.mailFailure(err))
		failure.Reason = d.beforeSend(failure, d.environment.Translator.T("msg.m365_connecteur.draft_may_remain")) //nolint:misspell // catalogue key shared with Python
		return failure
	}
	d.status = response.Status
	d.ref = replyOf[graphReference](response).ID
	if isBlankID(d.ref) {
		return d.refusal(missing, core.StringParam("call", call))
	}
	d.path = "/me/messages/" + escapeID(d.ref)
	return nil
}

// beforeSend is the sentence of a failure before the send; note says what may be left.
func (d *mailDraft) beforeSend(err error, note string) string {
	failure := certain(err)
	return d.environment.Translator.T("msg.m365_connecteur.failed_before_send", core.StringParam("type", failure.Code), //nolint:misspell // catalogue key shared with Python
		core.StringParam("detail", failure.Reason), core.StringParam("note", note))
}

// abandon takes the draft away, and gives the certain failure reason tells from the state of the draft.
func (d *mailDraft) abandon(ctx context.Context, err error, reason func(draft string) string) error {
	// A caller that gives up must not leave a draft behind.
	_, removal := d.graph.write(context.WithoutCancel(ctx), http.MethodDelete, d.path, nil)
	failure, state := certain(err), "msg.m365_connecteur.draft_deleted" //nolint:misspell // catalogue key shared with Python
	if removal != nil {
		state = "msg.m365_connecteur.draft_delete_manually" //nolint:misspell // catalogue key shared with Python
	}
	failure.Reason = reason(d.environment.Translator.T(state))
	failure.Leftover = core.ConnectorLeftover{DraftRef: d.ref, DraftDeleted: removal == nil}
	return failure
}

// verify reads the draft again and compares it with the declared mail. A difference, or a draft that cannot be read,
// sends nothing.
func (d *mailDraft) verify(ctx context.Context) (core.MailContent, error) {
	tr := d.environment.Translator
	draft, files, err := d.read(ctx)
	if err != nil {
		return core.MailContent{}, d.abandon(ctx, err, func(state string) string {
			return tr.T("msg.m365_connecteur.draft_not_reread", core.StringParam("type", certain(err).Code), //nolint:misspell // catalogue key shared with Python
				core.StringParam("detail", err.Error()), core.StringParam("draft", state))
		})
	}
	actual := core.MailRecipients{To: addressesOf(draft.To), Cc: addressesOf(draft.Cc), Bcc: addressesOf(draft.Bcc)}
	if gaps := core.CompareMailRecipients(d.mail.Recipients, actual); len(gaps) > 0 {
		told := core.DescribeRecipientGap(d.mail.Recipients, actual, tr)
		differs := d.differs(ctx, "msg.m365_connecteur.draft_recipients_differ", []string{told}) //nolint:misspell // catalogue key shared with Python
		return core.MailContent{}, core.RecipientsMismatch(differs, d.mail.Recipients, actual)
	}
	announced, images, attached, inline := []core.MailFile{}, []core.MailFile{}, []core.MailFile{}, []core.MailFile{}
	for _, file := range d.mail.Files {
		one := core.MailFile{Name: file.Name, Size: int64(len(file.Content)), ContentID: file.ContentID}
		if one.IsInline() {
			images = append(images, one)
		} else {
			announced = append(announced, one)
		}
	}
	if d.mail.Operation == core.MailForward {
		for _, file := range d.mail.OriginalFiles {
			announced = append(announced, core.MailFile{Name: file.Name, Size: file.Size})
		}
	}
	for _, file := range files {
		size := int64(-1) // one the source does not tell agrees with none
		if file.Size != nil {
			size = *file.Size
		}
		if file.Inline {
			inline = append(inline, core.MailFile{Name: file.Name, Size: size, ContentID: file.ContentID})
		} else {
			attached = append(attached, core.MailFile{Name: file.Name, Size: size})
		}
	}
	gaps := append(core.CompareDraftAttachments(announced, attached, tr), core.CompareDraftImages(images, inline, tr)...)
	if len(gaps) > 0 {
		differs := d.differs(ctx, "msg.m365_connecteur.draft_attachments_differ", gaps) //nolint:misspell // catalogue key shared with Python
		return core.MailContent{}, core.AttachmentsMismatch(differs)
	}
	return core.MailContent{Operation: d.mail.Operation, Subject: draft.Subject, Recipients: actual, Files: attached}, nil
}

func (d *mailDraft) differs(ctx context.Context, key string, gaps []string) error {
	tr := d.environment.Translator
	return d.abandon(ctx, &core.ConnectorError{Code: core.CodeExternal, Gaps: gaps}, func(state string) string {
		return tr.T(key, core.StringParam("draft", state), core.StringParam("gaps", strings.Join(gaps, tr.ListSeparator())))
	})
}

// read gives the draft and its files as Graph holds them.
func (d *mailDraft) read(ctx context.Context) (graphDraft, []graphDraftFile, error) {
	var draft graphDraft
	if err := d.graph.get(ctx, d.path+"?$select=toRecipients,ccRecipients,bccRecipients,subject,hasAttachments", nil, &draft); err != nil {
		return graphDraft{}, nil, err
	}
	// Graph refuses `contentId` in the choice of the fields of a list: each image is read for it.
	files, _, err := getPages[graphDraftFile](ctx, d.graph, d.path+"/attachments?$select=id,name,size,isInline", maxDraftPages, nil)
	if err != nil {
		return graphDraft{}, nil, err
	}
	if !slices.ContainsFunc(d.mail.Files, func(f core.OutgoingFile) bool { return f.ContentID != "" }) {
		return draft, files, nil
	}
	for i := range files {
		if !files[i].Inline || isBlankID(files[i].ID) {
			continue
		}
		var image graphDraftFile
		if err := d.graph.get(ctx, d.path+"/attachments/"+escapeID(files[i].ID), nil, &image); err != nil {
			return graphDraft{}, nil, err
		}
		files[i].ContentID = image.ContentID
	}
	return draft, files, nil
}

func addressesOf(recipients []graphRecipient) []string {
	out := []string{}
	for _, one := range recipients {
		out = append(out, strings.ToLower(strings.TrimSpace(one.Address.Address)))
	}
	return out
}

// send is the one request after which the mail has left.
func (d *mailDraft) send(ctx context.Context, verified core.MailContent) (core.MailReceipt, error) {
	response, err := d.graph.write(ctx, http.MethodPost, d.path+"/send", struct{}{})
	if err == nil {
		return core.MailReceipt{WriteReceipt: core.WriteReceipt{Status: response.Status, MessageRef: d.ref}, DraftRef: d.ref,
			Verified: verified}, nil
	}
	if failure := asFailure(err); failure != nil && core.WriteMayHaveLeft(err) {
		left := *failure
		left.Leftover.DraftRef = d.ref
		return core.MailReceipt{}, &left
	}
	return core.MailReceipt{}, d.abandon(ctx, err, func(string) string {
		return d.environment.Translator.T("msg.m365_connecteur.send_refused", core.StringParam("detail", err.Error())) //nolint:misspell // catalogue key shared with Python
	})
}
