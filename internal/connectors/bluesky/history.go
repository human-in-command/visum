// Paginated chat history backfill for Bluesky.
package bluesky

import (
	"context"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func (c *Connector) ListHistoryChats(ctx context.Context) ([]core.HistoryChat, bool, error) {
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, false, err
	}
	convos, truncated, err := c.listConvos(ctx, maxListConvoPages)
	if err != nil {
		return nil, false, err
	}
	seen := map[string]bool{}
	out := make([]core.HistoryChat, 0, len(convos))
	for _, raw := range convos {
		id := strings.TrimSpace(raw.ID)
		if !isValidID(id) || seen[id] {
			continue
		}
		seen[id] = true
		ch, ok := parseConvo(raw, sess.did)
		if !ok {
			continue
		}
		out = append(out, core.HistoryChat{Channel: ch})
	}
	return out, truncated, nil
}

func (c *Connector) PageHistoryChat(ctx context.Context, chatRef, suite, _ string) (core.HistoryChatPage, error) {
	convoID, ok := parseChatRef(chatRef)
	if !ok {
		return core.HistoryChatPage{}, c.invalidTarget(chatRef)
	}
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	if _, cached := c.cachedConvo(convoID); !cached {
		if _, err := c.fetchConvo(ctx, convoID); err != nil && isGlobalCollectError(ctx, err) {
			return core.HistoryChatPage{}, err
		}
	}

	cursor := strings.TrimSpace(suite)
	resp, err := c.fetchMessages(ctx, convoID, defaultPageLimit, cursor)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	c.cacheProfiles(resp.RelatedProfiles)

	messages := make([]core.SourceMessage, 0, len(resp.Messages))
	for _, raw := range resp.Messages {
		if msg, valid := parseMessage(raw, convoID, sess.did, c.cachedProfile); valid {
			messages = append(messages, msg)
		}
	}
	slices.SortStableFunc(messages, func(a, b core.SourceMessage) int {
		return strings.Compare(a.ReceivedAt, b.ReceivedAt)
	})

	next := strings.TrimSpace(resp.Cursor)
	if next == cursor {
		next = ""
	}
	oldest := ""
	if len(messages) > 0 {
		oldest = messages[0].ReceivedAt
	}
	return core.HistoryChatPage{
		Messages: messages,
		Next:     next,
		Oldest:   oldest,
	}, nil
}
