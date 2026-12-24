package smsgateway

import "github.com/human-in-command/visum/internal/core"

var _ core.ConnectorPlannedCalls = (*Connector)(nil)

func (c *Connector) PlannedCalls(target core.ChatTarget) (core.Value, bool) {
	phone, ok := c.targetPhone(target)
	if !ok {
		return core.Value{}, false
	}
	body := core.NewOrderedObject(
		core.Field{Key: "textMessage", Value: core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "text", Value: core.StringValue("...")}))},
		core.Field{Key: "phoneNumbers", Value: core.ListValue([]core.Value{core.StringValue(phone)})},
		core.Field{Key: "withDeliveryReport", Value: core.BoolValue(true)},
	)
	return core.ListValue([]core.Value{core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "methode", Value: core.StringValue("POST")}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "chemin", Value: core.StringValue("/messages")},
		core.Field{Key: "role", Value: core.StringValue(c.tr.T("msg.sms_gateway.call_send", core.StringParam("cible", phone)))},
		core.Field{Key: "cible", Value: core.StringValue(phone)},
		core.Field{Key: "corps", Value: core.ObjectValue(body)},
	))}), true
}
