// Live conversation, member, and user reads for Slack.
package slack

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	conversationsInfoMethod    = "conversations.info"
	conversationsMembersMethod = "conversations.members"
	usersInfoMethod            = "users.info"
	defaultReadChatLimit       = 50
	maxReadChatLimit           = 200
	maxMemberPages             = 5
	memberPageSize             = 200
)

type conversationsInfoReply struct {
	slackReply
	Channel slackChannel `json:"channel"`
}

type conversationsMembersReply struct {
	slackReply
	Members []string `json:"members"`
}

type usersInfoReply struct {
	slackReply
	User slackUser `json:"user"`
}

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

	params := url.Values{"channel": {channelID}, "limit": {strconv.Itoa(limit)}}
	after := normalizeAfterISO(query.After)
	if after != "" {
		if t, parseErr := core.ParseUTC(after); parseErr == nil {
			params.Set("oldest", strconv.FormatInt(t.Unix(), 10)+".000000")
			params.Set("latest", c.latestBound())
		}
	}
	if until, parseErr := core.ParseUTC(query.Until); parseErr == nil {
		params.Set("latest", strconv.FormatInt(until.Unix(), 10)+".000000")
	}
	var reply messagesReply
	if err := c.getJSON(ctx, conversationsHistoryMethod, params, &reply); err != nil {
		return nil, err
	}
	msgs, err := c.parseWithPeople(ctx, reply.Messages, channelID, chType, owner.rawID)
	if err != nil {
		return nil, err
	}
	return keepAfter(msgs, after), nil
}

func (c *Connector) ReadConversation(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	return c.ReadChat(ctx, query)
}

func (c *Connector) ChatMembers(ctx context.Context, chatRef string) ([]core.SourcePerson, error) {
	channelID, ok := parseChatRef(chatRef)
	if !ok {
		return nil, c.invalidTarget(chatRef)
	}
	ids, err := c.memberIDs(ctx, channelID)
	if err != nil {
		return nil, err
	}
	people, err := c.peopleFor(ctx, ids...)
	if err != nil {
		return nil, err
	}
	list := make([]core.SourcePerson, 0, len(people))
	for _, id := range ids {
		if person, ok := people[strings.TrimSpace(id)]; ok {
			list = append(list, person)
		}
	}
	return wire.MergePeople(list), nil
}

func (c *Connector) memberIDs(ctx context.Context, channelID string) ([]string, error) {
	var ids []string
	cursor := ""
	for range maxMemberPages {
		params := url.Values{"channel": {channelID}, "limit": {strconv.Itoa(memberPageSize)}}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		var reply conversationsMembersReply
		if err := c.getJSON(ctx, conversationsMembersMethod, params, &reply); err != nil {
			return nil, err
		}
		ids = append(ids, reply.Members...)
		cursor = strings.TrimSpace(reply.ResponseMetadata.NextCursor)
		if cursor == "" {
			break
		}
	}
	return ids, nil
}

func (c *Connector) resolveChannelType(ctx context.Context, channelID string) (string, error) {
	if ch, ok := c.cachedChannel(channelID); ok {
		if chType, valid := channelTypeFor(ch); valid {
			return chType, nil
		}
	}
	var reply conversationsInfoReply
	params := url.Values{"channel": {channelID}}
	if err := c.getJSON(ctx, conversationsInfoMethod, params, &reply); err != nil {
		return "", err
	}
	c.cacheChannels(reply.Channel)
	chType, ok := channelTypeFor(reply.Channel)
	if !ok {
		return "", c.invalidTarget(chatRef(channelID))
	}
	return chType, nil
}

func (c *Connector) parseWithPeople(
	ctx context.Context, raw []slackMessage, channelID, chType, ownerID string,
) ([]core.SourceMessage, error) {
	people, err := c.peopleFor(ctx, append(senderIDs(raw), mentionedIDs(raw)...)...)
	if err != nil {
		return nil, err
	}
	return parseMessages(raw, messageScope{
		channelName: c.channelName,
		channelID:   channelID,
		channelType: chType,
		ownerID:     ownerID,
		people:      people,
	}), nil
}

func (c *Connector) peopleFor(ctx context.Context, ids ...string) (map[string]core.SourcePerson, error) {
	people := make(map[string]core.SourcePerson, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if !isValidID(id) {
			continue
		}
		if _, done := people[id]; done {
			continue
		}
		u, err := c.lookupUser(ctx, id)
		if err != nil {
			return nil, err
		}
		if u.unresolved {
			people[id] = core.SourcePerson{MessagingID: userRef(id)}
			continue
		}
		people[id] = userToPerson(u)
	}
	return people, nil
}

func (c *Connector) lookupUser(ctx context.Context, id string) (slackUser, error) {
	if u, ok := c.cachedUser(id); ok {
		return u, nil
	}
	var reply usersInfoReply
	params := url.Values{"user": {id}}
	if err := c.getReply(ctx, usersInfoMethod, params, &reply); err != nil {
		if isGlobalError(ctx, err) {
			return slackUser{}, err
		}
		return c.rememberUser(slackUser{ID: id, unresolved: true}), nil
	}
	if !reply.OK {
		code := cleanCode(reply.Error)
		if code != "" && globalUserCode(code) {
			return slackUser{}, c.apiError(code)
		}
		return c.rememberUser(slackUser{ID: id, unresolved: true}), nil
	}
	reply.User.ID = strings.TrimSpace(reply.User.ID)
	if reply.User.ID != id {
		return c.rememberUser(slackUser{ID: id, unresolved: true}), nil
	}
	return c.rememberUser(reply.User), nil
}

func (c *Connector) rememberUser(u slackUser) slackUser {
	c.cacheUsers(u)
	return u
}

func keepAfter(msgs []core.SourceMessage, after string) []core.SourceMessage {
	if after == "" {
		return msgs
	}
	out := msgs[:0]
	for _, msg := range msgs {
		if msg.ReceivedAt > after {
			out = append(out, msg)
		}
	}
	return out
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
