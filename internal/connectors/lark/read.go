// Live chat, conversation, and member reads for Lark (Feishu).
package lark

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	defaultReadChatLimit = 20
	maxMemberPages       = 5
	memberPageSize       = 100
)

type memberListData struct {
	Items     []rawChatMember `json:"items"`
	PageToken string          `json:"page_token"`
	HasMore   bool            `json:"has_more"`
}

func (c *Connector) ReadChat(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	chatID, ok := parseChatRef(query.Ref)
	if !ok {
		return nil, c.invalidTarget(query.Ref)
	}
	limit := query.Limit
	if limit <= 0 {
		limit = defaultReadChatLimit
	}
	limit = min(limit, maxMessagePageSize)

	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, err
	}
	chatMode, err := c.resolveChatMode(ctx, chatID)
	if err != nil {
		return nil, err
	}

	after := normalizeAfterISO(query.After)
	rawMsgs, _, err := c.listRawMessages(ctx, chatID, maxMessagePages, limit, after, query.Until)
	if err != nil {
		return nil, err
	}
	withReplies, _, err := c.withThreadReplies(ctx, chatID, rawMsgs, after)
	if err != nil {
		return nil, err
	}
	msgs := parseMessages(withReplies, chatID, channelTypeForMode(chatMode), ownerOpenIDFromAccount(owner), owner.Name)
	if after != "" {
		filtered := msgs[:0]
		for _, msg := range msgs {
			if msg.ReceivedAt > after {
				filtered = append(filtered, msg)
			}
		}
		msgs = filtered
	}
	msgs = wire.NotAfter(msgs, query.Until)
	if len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	return msgs, nil
}

func (c *Connector) ReadConversation(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	return c.ReadChat(ctx, query)
}

func (c *Connector) ChatMembers(ctx context.Context, chatRef string) ([]core.SourcePerson, error) {
	chatID, ok := parseChatRef(chatRef)
	if !ok {
		return nil, c.invalidTarget(chatRef)
	}
	members := []core.SourcePerson{}
	pageToken := ""
	apiPath := chatsPath + "/" + wire.QuotePath(chatID) + "/members"
	for range maxMemberPages {
		params := url.Values{
			"member_id_type": {"open_id"},
			"page_size":      {strconv.Itoa(memberPageSize)},
		}
		if pageToken != "" {
			params.Set("page_token", pageToken)
		}
		var page memberListData
		if err := c.api.getJSON(ctx, apiPath, params, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Items {
			id := strings.TrimSpace(item.MemberID)
			if !isValidID(id) {
				continue
			}
			members = append(members, core.SourcePerson{
				Name:        strings.TrimSpace(item.Name),
				MessagingID: RefPrefix + ":" + id,
			})
		}
		if !page.HasMore || strings.TrimSpace(page.PageToken) == "" {
			break
		}
		pageToken = strings.TrimSpace(page.PageToken)
	}
	return wire.MergePeople(members), nil
}

func (c *Connector) resolveChatMode(ctx context.Context, chatID string) (string, error) {
	if mode, ok := c.chatModes.get(chatID); ok {
		return mode, nil
	}
	var info rawChat
	if err := c.api.getJSON(ctx, chatsPath+"/"+wire.QuotePath(chatID), nil, &info); err != nil {
		return "", err
	}
	mode := strings.TrimSpace(info.ChatMode)
	if mode != "" {
		c.chatModes.set(chatID, mode)
	}
	return mode, nil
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
