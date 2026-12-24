package whatsapp

import (
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// A missing or unreadable payload yields nil: cursors stay unchanged when no reaction is present.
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
