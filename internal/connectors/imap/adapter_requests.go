// Dry-run planned provider requests for the IMAP/SMTP adapter (`requetes_mail` in
// `assistant/connecteurs/imap/connecteur.py`). Pure description: makes no network call.

package imap

import "github.com/human-in-command/visum/internal/core"

var _ core.ConnectorMailRequests = (*Adapter)(nil)

// MailRequests returns the ordered IMAP/SMTP calls that a mail write would issue without
// executing them (`requetes_mail`).
func (a *Adapter) MailRequests(req core.MailRequestsRequest) []core.OrderedObject {
	var calls []core.OrderedObject
	if req.Operation != core.MailCreate {
		calls = append(calls, core.NewOrderedObject(
			core.Field{Key: "methode", Value: core.StringValue("IMAP FETCH")},   //nolint:misspell // internal key shared with Python
			core.Field{Key: "chemin", Value: core.StringValue("{ref_message}")}, //nolint:misspell // internal key shared with Python
			core.Field{Key: "role", Value: core.StringValue(a.tr.T("msg.imap_connecteur.sim_original_mail"))},
		))
	}
	pieces := make([]core.Value, len(req.Files))
	for i, f := range req.Files {
		pieces[i] = core.StringValue(a.tr.T("msg.imap_connecteur.sim_attachment",
			core.StringParam("name", f.Name), core.IntParam("size", f.Size)))
	}
	toList := func(addrs []string) core.Value {
		vals := make([]core.Value, len(addrs))
		for i, addr := range addrs {
			vals[i] = core.StringValue(addr)
		}
		return core.ListValue(vals)
	}
	body := core.NewOrderedObject(
		core.Field{Key: "to", Value: toList(req.Recipients.To)},
		core.Field{Key: "cc", Value: toList(req.Recipients.Cc)},
		core.Field{Key: "bcc", Value: toList(req.Recipients.Bcc)},
		core.Field{Key: "objet", Value: core.StringValue(req.Subject)}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "pieces", Value: core.ListValue(pieces)},       //nolint:misspell // internal key shared with Python
	)
	calls = append(calls, core.NewOrderedObject(
		core.Field{Key: "methode", Value: core.StringValue("IMAP APPEND / SMTP SEND")},                       //nolint:misspell // internal key shared with Python
		core.Field{Key: "chemin", Value: core.StringValue(a.tr.T("msg.imap_connecteur.sim_drafts_or_smtp"))}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "corps", Value: core.ObjectValue(body)},                                              //nolint:misspell // internal key shared with Python
	))
	return calls
}
