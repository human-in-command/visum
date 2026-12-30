// Live chat, conversation, and member reads for Bluesky.
package bluesky

import (
	"context"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	defaultReadChatLimit = 50
	maxReadChatLimit     = 100
)

func (c *Connector) ReadChat(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	convoID, ok := parseChatRef(query.Ref)
	if !ok {
		return nil, c.invalidTarget(query.Ref)
	}
	limit := query.Limit
	if limit <= 0 {
		limit = defaultReadChatLimit
	}
	limit = min(limit, maxReadChatLimit)

	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	if _, cached := c.cachedConvo(convoID); !cached {
		if _, err := c.fetchConvo(ctx, convoID); err != nil {
			return nil, err
		}
	}

	resp, err := c.fetchMessages(ctx, convoID, limit, "")
	if err != nil {
		return nil, err
	}
	c.cacheProfiles(resp.RelatedProfiles)

	after := normalizeAfterISO(query.After)
	msgs := make([]core.SourceMessage, 0, len(resp.Messages))
	for _, raw := range resp.Messages {
		msg, valid := parseMessage(raw, convoID, sess.did, c.cachedProfile)
		if !valid {
			continue
		}
		if after != "" && msg.ReceivedAt <= after {
			continue
		}
		msgs = append(msgs, msg)
	}
	slices.SortStableFunc(msgs, func(a, b core.SourceMessage) int {
		return strings.Compare(a.ReceivedAt, b.ReceivedAt)
	})
	if len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	return msgs, nil
}

func (c *Connector) ReadConversation(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	return c.ReadChat(ctx, query)
}

func (c *Connector) ChatMembers(ctx context.Context, chatRef string) ([]core.SourcePerson, error) {
	convoID, ok := parseChatRef(chatRef)
	if !ok {
		return nil, c.invalidTarget(chatRef)
	}
	convo, err := c.fetchConvo(ctx, convoID)
	if err != nil {
		return nil, err
	}
	return convoMembers(convo), nil
}

func normalizeAfterISO(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if t, err := core.ParseUTC(trimmed); err == nil {
		return core.ToUTCISO(t)
	}
	return ""
}
