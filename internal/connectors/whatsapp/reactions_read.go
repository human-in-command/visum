// Pure parsing of the reaction fields GOWA attaches to a message payload (field "reactions" of
// GET /chat/{chat_jid}/messages) into core.SourceReaction entries, with no network call and no clock.

package whatsapp

import (
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// parseReactions turns the reaction entries of one GOWA message into normalized core.SourceReaction
// entries. A missing, empty or unreadable payload yields nil: the message is collected as before,
// without reactions, so existing collection and cursors stay unchanged when no reactions are present.
func parseReactions(raw any) []core.SourceReaction {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	out := make([]core.SourceReaction, 0, len(items))
	for _, item := range items {
		if reaction, ok := parseReaction(item); ok {
			out = append(out, reaction)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseReaction turns one GOWA chat reaction into a core.SourceReaction. The emoji is required;
// everything else is derived or left blank when GOWA does not tell it.
func parseReaction(raw any) (core.SourceReaction, bool) {
	item, ok := raw.(map[string]any)
	if !ok {
		return core.SourceReaction{}, false
	}
	emoji := strings.TrimSpace(wire.String(item["emoji"]))
	if emoji == "" {
		return core.SourceReaction{}, false
	}
	jid := normalizeJID(wire.String(wire.FirstField(item, "sender_jid", "jid")))
	if jid == "" {
		return core.SourceReaction{}, false
	}
	name := strings.TrimSpace(wire.String(item["sender_display_name"]))
	if name == "" {
		name = jidLocal(jid)
		if name == "" {
			name = jid
		}
	}
	return core.SourceReaction{
		Reaction:  emoji,
		AccountID: messagingID(jid),
		Name:      name,
		At:        parseInstantISO(wire.FirstField(item, "timestamp", "created_at", "time", "date")),
		FromOwner: wire.Bool(wire.FirstField(item, "is_from_me", "from_me", "isFromMe")),
	}, true
}
