// Live chat, conversation, and member reads for Mattermost.
package mattermost

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	defaultReadChatLimit = 50
	maxReadChatLimit     = 200
	maxMemberPages       = 5
	memberPageSize       = 100
	userIDsBatchSize     = 100
)

func (c *Connector) ReadChat(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	channelID, ok := parseChatRef(query.Ref)
	if !ok {
		return nil, c.invalidTarget(query.Ref)
	}
	limit := query.Limit
	if limit <= 0 {
		limit = defaultReadChatLimit
	}
	limit = min(limit, maxReadChatLimit)

	owner, err := c.ownerDetails(ctx)
	if err != nil {
		return nil, err
	}
	chType, err := c.resolveChannelType(ctx, channelID)
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	after := normalizeAfterISO(query.After)
	if after != "" {
		if t, parseErr := core.ParseUTC(after); parseErr == nil {
			params.Set("since", strconv.FormatInt(t.UnixMilli(), 10))
		}
	} else {
		params.Set("per_page", strconv.Itoa(limit))
	}

	var list mmPostList
	if err := c.getJSON(ctx, "/channels/"+wire.QuotePath(channelID)+"/posts", params, &list); err != nil {
		return nil, err
	}
	c.resolveMissingUsers(ctx, list)
	msgs := parsePostList(list, channelID, chType, owner.rawID, owner.username, c.cachedUser)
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
	channelID, ok := parseChatRef(chatRef)
	if !ok {
		return nil, c.invalidTarget(chatRef)
	}
	members := []core.SourcePerson{}
	for page := range maxMemberPages {
		params := url.Values{
			"in_channel": {channelID},
			"page":       {strconv.Itoa(page)},
			"per_page":   {strconv.Itoa(memberPageSize)},
		}
		var users []mmUser
		if err := c.getJSON(ctx, "/users", params, &users); err != nil {
			return nil, err
		}
		c.cacheUsers(users)
		for _, u := range users {
			if isValidID(strings.TrimSpace(u.ID)) {
				members = append(members, userToPerson(u))
			}
		}
		if len(users) < memberPageSize {
			break
		}
	}
	return wire.MergePeople(members), nil
}

func (c *Connector) resolveMissingUsers(ctx context.Context, list mmPostList) {
	for batch := range slices.Chunk(c.missingUserIDs(list), userIDsBatchSize) {
		var users []mmUser
		if err := c.postJSON(ctx, "/users/ids", batch, &users); err != nil {
			return
		}
		c.cacheUsers(users)
	}
}

func (c *Connector) missingUserIDs(list mmPostList) []string {
	missing := []string{}
	for _, post := range list.Posts {
		id := strings.TrimSpace(post.UserID)
		if !isValidID(id) {
			continue
		}
		if _, ok := c.cachedUser(id); !ok {
			missing = append(missing, id)
		}
	}
	slices.Sort(missing)
	return slices.Compact(missing)
}

func (c *Connector) resolveChannelType(ctx context.Context, channelID string) (string, error) {
	if ch, ok := c.cachedChannel(channelID); ok {
		if chType, valid := channelTypeFor(ch.Type); valid {
			return chType, nil
		}
	}
	var ch mmChannel
	if err := c.getJSON(ctx, "/channels/"+wire.QuotePath(channelID), nil, &ch); err != nil {
		return "", err
	}
	c.cacheChannels([]mmChannel{ch})
	chType, ok := channelTypeFor(ch.Type)
	if !ok {
		return "", c.invalidTarget(chatRef(channelID))
	}
	return chType, nil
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
