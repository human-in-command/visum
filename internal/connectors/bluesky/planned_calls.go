// Planned API calls preview for Bluesky pre-flight.
package bluesky

import "github.com/human-in-command/visum/internal/core"

func (c *Connector) PlannedCalls(target core.ChatTarget) (core.Value, bool) {
	convoID, ok := targetConvo(target)
	if !ok {
		return core.Value{}, false
	}
	return core.ListValue([]core.Value{core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "methode", Value: core.StringValue("POST")}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "chemin", Value: core.StringValue("/xrpc/" + sendMessageNSID)},
		core.Field{Key: "role", Value: core.StringValue(c.tr.T("msg.bluesky.call_send", core.StringParam("target", convoID)))},
		core.Field{Key: "chat_id", Value: core.StringValue(convoID)},
	))}), true
}

func targetConvo(target core.ChatTarget) (string, bool) {
	for _, candidate := range []string{target.Ref, target.User} {
		if convoID, _, ok := parseSendTarget(candidate); ok {
			return convoID, true
		}
	}
	return "", false
}
