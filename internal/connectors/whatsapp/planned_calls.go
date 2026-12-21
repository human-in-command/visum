// The calls the dry run of a first message shows (ported from `appels_prevus` of
// `assistant/connecteurs/whatsapp/connecteur.py`): one POST, no creation call.

package whatsapp

import "github.com/human-in-command/visum/internal/core"

var _ core.ConnectorPlannedCalls = (*Connector)(nil)

// PlannedCalls is the one message a first message to this target would post, without any call.
func (c *Connector) PlannedCalls(target core.ChatTarget) (core.Value, bool) {
	jid, ok := targetJIDFromChatTarget(target, c.settings.defaultCountryCode)
	if !ok {
		return core.Value{}, false
	}
	return core.ListValue([]core.Value{core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "methode", Value: core.StringValue("POST")}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "chemin", Value: core.StringValue("/send/message")},
		core.Field{Key: "role", Value: core.StringValue(c.tr.T("msg.whatsapp.call_send", core.StringParam("cible", jid)))},
		core.Field{Key: "phone", Value: core.StringValue(jid)},
	))}), true
}
