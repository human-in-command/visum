// The typed mail fields as `message show` answers them (visum#817), and so the MCP read, which runs it:
// read through SourceMailFacts.Trusted, with what the mail carries and is ignored named as such. Pure.

package main

import "github.com/human-in-command/visum/internal/core"

// mailFieldsValue is the `mail_fields` object of a stored mail.
func mailFieldsValue(stored core.SourceMailFacts, tr *core.Translator) core.Value {
	facts := stored.Trusted()
	listID := core.NullValue()
	if facts.ListID != "" {
		listID = core.StringValue(facts.ListID)
	}
	addresses := make([]core.Value, len(stored.Addresses))
	for i, address := range stored.Addresses {
		addresses[i] = objectOf(
			fld("role", core.StringValue(address.Role)),
			fld("name", core.StringValue(address.Name)),
			fld("mail", core.StringValue(address.Mail)),
		)
	}
	obj := core.NewOrderedObject(
		core.Field{Key: "dmarc", Value: core.StringValue(facts.DMARC)},
		core.Field{Key: "mail_kind", Value: core.StringValue(facts.Kind)},
		core.Field{Key: "auto_submitted", Value: core.StringValue(facts.AutoSubmitted)},
		core.Field{Key: "precedence", Value: core.StringValue(facts.Precedence)},
		core.Field{Key: "list_id", Value: listID},
		core.Field{Key: "unsubscribe", Value: core.StringValue(facts.Unsubscribe)},
		core.Field{Key: "importance", Value: core.StringValue(facts.Importance)},
		core.Field{Key: "read_receipt_requested", Value: core.BoolValue(facts.ReadReceiptRequested)},
		core.Field{Key: "notification_reason", Value: core.StringValue(facts.NotificationReason)},
		core.Field{Key: "flagged", Value: core.BoolValue(facts.Flagged)},
		core.Field{Key: "addresses", Value: core.ListValue(addresses)},
	)
	if ignored := stored.IgnoredFields(); len(ignored) > 0 {
		names := make([]string, len(ignored))
		for i, fact := range ignored {
			names[i] = string(fact)
		}
		obj.Set("ignored", stringListValue(names))
		obj.Set("note", core.StringValue(tr.T("msg.follow_rule.mail_ignored")))
	}
	return core.ObjectValue(obj)
}
