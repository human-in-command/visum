// Paginated chat history backfill for Lark (Feishu).
package lark

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const historyChatPages = 20

func (c *Connector) ListHistoryChats(ctx context.Context) ([]core.HistoryChat, bool, error) {
	rawChats, truncated, err := c.listRawChats(ctx, historyChatPages)
	if err != nil {
		return nil, false, err
	}
	seen := map[string]bool{}
	out := make([]core.HistoryChat, 0, len(rawChats))
	for _, raw := range rawChats {
		chatID := strings.TrimSpace(raw.ChatID)
		if !isValidID(chatID) || seen[chatID] {
			continue
		}
		seen[chatID] = true
		c.chatModes.set(chatID, raw.ChatMode)
		channel, ok := parseChannel(raw, nil)
		if !ok {
			continue
		}
		out = append(out, core.HistoryChat{Channel: channel})
	}
	return out, truncated, nil
}

func (c *Connector) PageHistoryChat(ctx context.Context, chatRef, suite, before string) (core.HistoryChatPage, error) {
	chatID, ok := parseChatRef(chatRef)
	if !ok {
		return core.HistoryChatPage{}, c.invalidTarget(chatRef)
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	chatMode, err := c.resolveChatMode(ctx, chatID)
	if err != nil {
		return core.HistoryChatPage{}, err
	}

	params := url.Values{
		"container_id_type": {"chat"},
		"container_id":      {chatID},
		"sort_type":         {"ByCreateTimeDesc"},
		"page_size":         {strconv.Itoa(maxMessagePageSize)},
	}
	if token := strings.TrimSpace(suite); token != "" {
		params.Set("page_token", token)
	} else if endSec := unixSecondsParam(before); endSec != "" {
		params.Set("end_time", endSec)
	}

	var page messageListData
	if err := c.api.getJSON(ctx, messagesPath, params, &page); err != nil {
		return core.HistoryChatPage{}, err
	}
	withReplies, _, err := c.withThreadReplies(ctx, chatID, page.Items, "")
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	messages := parseMessages(withReplies, chatID, channelTypeForMode(chatMode), ownerOpenIDFromAccount(owner), owner.Name)
	next := ""
	if page.HasMore && strings.TrimSpace(page.PageToken) != "" {
		next = strings.TrimSpace(page.PageToken)
	}
	return core.HistoryChatPage{
		Messages: messages,
		Next:     next,
		Oldest:   oldestCreateTime(page.Items),
	}, nil
}

func oldestCreateTime(items []rawMessage) string {
	oldest := ""
	for _, item := range items {
		ts := parseMillisISO(item.CreateTime)
		if ts != "" && (oldest == "" || ts < oldest) {
			oldest = ts
		}
	}
	return oldest
}
