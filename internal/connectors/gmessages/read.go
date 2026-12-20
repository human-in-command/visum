// The unit reads of the Google Messages adapter: one conversation, its members, and the refusal of mail reads. Every
// reference is checked before it enters a path.

package gmessages

import (
	"context"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// ReadChat returns the messages of one conversation, oldest first, strictly after query.After when it is set.
func (c *Connector) ReadChat(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	convID, ok := conversationID(query.Ref)
	if !ok {
		return nil, c.invalidTarget(query.Ref)
	}
	limit := query.Limit
	if limit <= 0 {
		limit = defaultReadChatSize
	}
	limit = min(limit, maxPageSize)
	after := ""
	if query.After != "" {
		after = instantISO(query.After, nil)
	}
	meta, err := c.chatMeta(ctx, convID)
	if err != nil {
		return nil, err
	}
	rawMsgs, _, err := c.listMessages(ctx, convID, maxMessagePages, limit, after, "")
	if err != nil {
		return nil, err
	}
	msgs := c.phones().normalizeMessages(rawMsgs, meta, convID)
	if after != "" {
		kept := msgs[:0]
		for _, msg := range msgs {
			if msg.ReceivedAt > after {
				kept = append(kept, msg)
			}
		}
		msgs = kept
	}
	if len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	return msgs, nil
}

// ReadMail refuses: Google Messages has no mail.
func (c *Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, c.unsupported()
}

// ChatMembers returns the participants of a conversation, the owner first.
func (c *Connector) ChatMembers(ctx context.Context, chatRef string) ([]core.SourcePerson, error) {
	convID, ok := conversationID(chatRef)
	if !ok {
		return nil, c.invalidTarget(chatRef)
	}
	page, _, err := c.paginate(ctx, "/chats/"+wire.QuotePath(convID)+"/participants", url.Values{}, 1, "")
	if err != nil {
		return nil, err
	}
	reader := c.phones()
	if page == nil {
		page = []map[string]any{}
	}
	var members []core.SourcePerson
	for _, item := range page {
		if v, ok := item["is_visible"].(bool); ok && !v && !wire.Bool(item["is_me"]) {
			continue
		}
		if wire.Bool(item["is_me"]) {
			c.owner.learn([]string{reader.participantPhone(item["number"], item["formatted_number"], item["identifier_type"])})
		}
		member := reader.participantMember(item, nil, page)
		if member.Phone != "" || member.MessagingID != "" {
			members = append(members, member)
		}
	}
	var ownerGroup []core.SourcePerson
	if owner, has := c.ownerMember(); has {
		ownerGroup = []core.SourcePerson{owner}
	}
	return reader.mergeMembers(ownerGroup, members), nil
}

// bareMessageRef is the message reference as the adapter writes it.
func bareMessageRef(ref string) string {
	return messageRef(strings.TrimSpace(ref))
}
