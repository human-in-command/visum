// Planned API calls preview for Lark (Feishu) pre-flight.
package lark

import "github.com/human-in-command/visum/internal/core"

func (c *Connector) PlannedCalls(target core.ChatTarget) (core.Value, bool) {
	chatID, ok := targetChatID(target)
	if !ok {
		return core.Value{}, false
	}
	return core.ListValue([]core.Value{core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "methode", Value: core.StringValue("POST")}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "chemin", Value: core.StringValue(messagesPath + "?receive_id_type=chat_id")},
		core.Field{Key: "role", Value: core.StringValue(c.tr.T("msg.lark.call_send", core.StringParam("target", chatID)))},
		core.Field{Key: "chat_id", Value: core.StringValue(chatID)},
	))}), true
}

func targetChatID(target core.ChatTarget) (string, bool) {
	for _, candidate := range []string{target.Ref, target.User} {
		if chatID, ok := parseChatRef(candidate); ok {
			return chatID, true
		}
	}
	return "", false
}
