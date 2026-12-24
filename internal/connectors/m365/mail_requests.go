// Dry-run planned provider requests for the Microsoft 365 adapter (`requetes_mail` in
// `assistant/connecteurs/m365/connecteur.py`). Pure description: makes no network call, and the content of the files
// is never shown.

//nolint:misspell // the internal keys are French, translated at the boundary
package m365

import (
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorMailRequests = (*Connector)(nil)

const draftAttachments = "/me/messages/{brouillon}/attachments"

// MailRequests returns the ordered Graph calls a mail write would issue without executing them.
func (c *Connector) MailRequests(req core.MailRequestsRequest) []core.OrderedObject {
	tr := c.environment.Translator
	calls := []core.OrderedObject{c.draftCreation(req)}
	for i, f := range req.Files {
		mime := "application/octet-stream"
		if i < len(req.Types) && req.Types[i] != "" {
			mime = req.Types[i]
		}
		calls = append(calls, c.attachmentCalls(f, mime)...)
	}
	reread := "msg.connecteurs.sim_reread_before_send"
	if req.Draft {
		reread = "msg.m365_connecteur.sim_reread_draft"
	}
	calls = append(calls,
		graphCall("GET", "/me/messages/{brouillon}?$select=toRecipients,ccRecipients,bccRecipients,subject,hasAttachments",
			roleField(tr.T(reread))),
		graphCall("GET", draftAttachments+"?$select=name,size,isInline,contentId",
			roleField(tr.T("msg.m365_connecteur.sim_reread_attachments"))))
	if req.Draft {
		return calls
	}
	return append(calls,
		core.NewOrderedObject(textField("methode", "POST"), textField("chemin", "/me/messages/{brouillon}/send"),
			objectField("corps"), roleField(tr.T("msg.connecteurs.sim_send_if_exact"))))
}

func textField(key, value string) core.Field {
	return core.Field{Key: key, Value: core.StringValue(value)}
}

func roleField(text string) core.Field { return textField("role", text) }

func objectField(key string, fields ...core.Field) core.Field {
	return core.Field{Key: key, Value: core.ObjectValue(core.NewOrderedObject(fields...))}
}

func graphCall(method, path string, extra core.Field) core.OrderedObject {
	return core.NewOrderedObject(textField("methode", method), textField("chemin", path), extra)
}

func graphRecipients(addresses []string) core.Value {
	values := make([]core.Value, len(addresses))
	for i, a := range addresses {
		values[i] = core.ObjectValue(core.NewOrderedObject(objectField("emailAddress", textField("address", a))))
	}
	return core.ListValue(values)
}

// draftCreation is the call that makes the draft: a new message, or a reply or forward with our comment.
func (c *Connector) draftCreation(req core.MailRequestsRequest) core.OrderedObject {
	message := []core.Field{
		{Key: "toRecipients", Value: graphRecipients(req.Recipients.To)},
		{Key: "ccRecipients", Value: graphRecipients(req.Recipients.Cc)},
		{Key: "bccRecipients", Value: graphRecipients(req.Recipients.Bcc)},
	}
	if req.Operation == core.MailCreate {
		message = append(message, textField("subject", req.Subject),
			objectField("body", textField("contentType", "HTML"), textField("content", req.HTMLBody)))
		return graphCall("POST", "/me/messages", objectField("corps", message...))
	}
	if req.Subject != "" {
		message = append(message, textField("subject", req.Subject))
	}
	path := "/me/messages/{id}/createForward"
	if req.Operation == core.MailReply {
		path = "/me/messages/{id}/createReply" + c.environment.Translator.T("msg.m365_connecteur.sim_never_reply_all")
	}
	return graphCall("POST", path, objectField("corps",
		objectField("message", message...), textField("comment", req.HTMLBody)))
}

// attachmentCalls add one file to the draft: in one request, or through an upload session above the direct limit.
func (c *Connector) attachmentCalls(f core.MailFile, mime string) []core.OrderedObject {
	tr := c.environment.Translator
	content := textField("contentBytes", tr.T("msg.m365_connecteur.sim_base64_bytes", core.IntParam("size", f.Size)))
	head := []core.Field{textField("@odata.type", "#microsoft.graph.fileAttachment"), textField("name", f.Name),
		textField("contentType", mime)}
	if f.IsInline() {
		head = append(head, core.Field{Key: "isInline", Value: core.BoolValue(true)}, textField("contentId", f.ContentID))
	}
	parts := core.UploadParts(f.Size)
	if f.IsInline() || !core.NeedsUploadSession(f.Size) || len(parts) == 0 {
		return []core.OrderedObject{graphCall("POST", draftAttachments, objectField("corps", append(head, content)...))}
	}
	last := parts[len(parts)-1]
	size := strconv.FormatInt(f.Size, 10)
	span := "bytes 0-" + strconv.FormatInt(parts[0].Last, 10) + "/" + size + " … " +
		strconv.FormatInt(last.First, 10) + "-" + strconv.FormatInt(last.Last, 10) + "/" + size
	return []core.OrderedObject{
		graphCall("POST", draftAttachments+"/createUploadSession", objectField("corps", objectField("AttachmentItem",
			textField("attachmentType", "file"), textField("name", f.Name),
			core.Field{Key: "size", Value: core.IntValue(f.Size)}, textField("contentType", mime)))),
		graphCall("PUT", "{uploadUrl}"+tr.T("msg.m365_connecteur.sim_no_token"), roleField(tr.T(
			"msg.m365_connecteur.sim_chunks", core.IntParam("n", int64(len(parts))),
			core.IntParam("size", core.MailPartSize), core.StringParam("range", span)))),
	}
}
