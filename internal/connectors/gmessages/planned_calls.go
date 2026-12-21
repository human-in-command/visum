// The calls the dry run of a first message shows (ported from `appels_prevus` of
// `assistant/connecteurs/gmessages/connecteur.py`): one `POST /send`, no creation call.

package gmessages

import "github.com/human-in-command/visum/internal/core"

var _ core.ConnectorPlannedCalls = (*Connector)(nil)

// PlannedCalls is the one message a first message to this target would post, without any call.
func (c *Connector) PlannedCalls(target core.ChatTarget) (core.Value, bool) {
	phone, ok := c.targetPhone(target)
	if !ok {
		return core.Value{}, false
	}
	return core.ListValue([]core.Value{core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "methode", Value: core.StringValue("POST")}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "chemin", Value: core.StringValue("/send")},
		core.Field{Key: "role", Value: core.StringValue(c.tr.T("msg.gmessages.call_send", core.StringParam("cible", phone)))},
		core.Field{Key: "phone", Value: core.StringValue(phone)},
	))}), true
}
