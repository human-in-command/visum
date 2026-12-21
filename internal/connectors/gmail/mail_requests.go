// Dry-run planned provider requests for the Gmail adapter (`requetes_mail` in
// `assistant/connecteurs/gmail/connecteur.py`). Pure description: makes no network call.

//nolint:misspell // the internal keys are French, translated at the boundary
package gmail

import "github.com/human-in-command/visum/internal/core"

var _ core.ConnectorMailRequests = (*Connector)(nil)

// MailRequests returns the ordered Gmail calls a mail write would issue without executing them.
func (c *Connector) MailRequests(req core.MailRequestsRequest) []core.OrderedObject {
	tr := c.environment.Translator
	call := func(method, path string, extra core.Field) core.OrderedObject {
		return core.NewOrderedObject(core.Field{Key: "methode", Value: core.StringValue(method)},
			core.Field{Key: "chemin", Value: core.StringValue(path)}, extra)
	}
	role := func(key string) core.Field {
		return core.Field{Key: "role", Value: core.StringValue(tr.T(key))}
	}
	calls := []core.OrderedObject{}
	if req.Operation != core.MailCreate {
		calls = append(calls, call("GET", "/messages/{id}", role("msg.gmail_connecteur.role_original")))
	}
	pieces, images := []core.Value{}, []core.Value{}
	for _, f := range req.Files {
		if f.IsInline() {
			images = append(images, core.StringValue(tr.T("msg.gmail_connecteur.inline_image",
				core.StringParam("name", f.Name), core.IntParam("size", f.Size), core.StringParam("cid", f.ContentID))))
			continue
		}
		pieces = append(pieces, core.StringValue(tr.T("msg.gmail_connecteur.attachment_size",
			core.StringParam("name", f.Name), core.IntParam("size", f.Size))))
	}
	list := func(addresses []string) core.Value {
		values := make([]core.Value, len(addresses))
		for i, a := range addresses {
			values[i] = core.StringValue(a)
		}
		return core.ListValue(values)
	}
	body := core.NewOrderedObject(
		core.Field{Key: "to", Value: list(req.Recipients.To)},
		core.Field{Key: "cc", Value: list(req.Recipients.Cc)},
		core.Field{Key: "bcc", Value: list(req.Recipients.Bcc)},
		core.Field{Key: "objet", Value: core.StringValue(req.Subject)},
		core.Field{Key: "html", Value: core.StringValue(req.HTMLBody)},
		core.Field{Key: "pieces", Value: core.ListValue(pieces)},
		core.Field{Key: "images_en_ligne", Value: core.ListValue(images)})
	return append(calls,
		call("POST", "/drafts", core.Field{Key: "corps", Value: core.ObjectValue(body)}),
		call("GET", "/drafts/{brouillon}?format=raw", role("msg.gmail_connecteur.role_reread")),
		call("POST", "/drafts/send", role("msg.gmail_connecteur.role_send")))
}
