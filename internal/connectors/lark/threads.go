package lark

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

const maxThreadPages = 5

func (c *Connector) withThreadReplies(
	ctx context.Context, chatID string, messages []rawMessage, from string,
) ([]rawMessage, []string, error) {
	known := make(map[string]bool, len(messages))
	for _, message := range messages {
		known[strings.TrimSpace(message.MessageID)] = true
	}
	merged := append([]rawMessage{}, messages...)
	var warnings []string
	for _, threadID := range threadIDs(messages) {
		scope := "lark " + chatID + " thread " + threadID + ": "
		replies, cut, err := c.listRawThread(ctx, threadID)
		if err != nil {
			if isGlobalCollectError(ctx, err) {
				return nil, nil, err
			}
			warnings = append(warnings, scope+err.Error())
			continue
		}
		if cut {
			warnings = append(warnings, scope+"stopped after "+strconv.Itoa(maxThreadPages)+
				" pages, some replies were not read")
		}
		for _, reply := range replies {
			id := strings.TrimSpace(reply.MessageID)
			if known[id] || parseMillisISO(reply.CreateTime) < from {
				continue
			}
			known[id] = true
			merged = append(merged, reply)
		}
	}
	return merged, warnings, nil
}

func threadIDs(messages []rawMessage) []string {
	seen := map[string]bool{}
	ids := []string{}
	for _, message := range messages {
		id := strings.TrimSpace(message.ThreadID)
		if !isValidID(id) || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

func (c *Connector) listRawThread(ctx context.Context, threadID string) ([]rawMessage, bool, error) {
	return c.listMessagePages(ctx, url.Values{
		"container_id_type": {"thread"},
		"container_id":      {threadID},
		"sort_type":         {"ByCreateTimeDesc"},
		"page_size":         {strconv.Itoa(maxMessagePageSize)},
	}, maxThreadPages)
}

func (c *Connector) listMessagePages(ctx context.Context, params url.Values, maxPages int) ([]rawMessage, bool, error) {
	all := []rawMessage{}
	for range maxPages {
		var page messageListData
		if err := c.api.getJSON(ctx, messagesPath, params, &page); err != nil {
			return nil, false, err
		}
		all = append(all, page.Items...)
		pageToken := strings.TrimSpace(page.PageToken)
		if !page.HasMore || pageToken == "" {
			return all, false, nil
		}
		params.Set("page_token", pageToken)
	}
	return all, true, nil
}
