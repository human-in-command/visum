// Paginated conversation history backfill for Slack.
package slack

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func (c *Connector) ListHistoryChats(ctx context.Context) ([]core.HistoryChat, bool, error) {
	rawChannels, err := c.listActiveChannels(ctx)
	if err != nil {
		return nil, false, err
	}
	owner, err := c.ownerDetails(ctx)
	if err != nil {
		return nil, false, err
	}
	seen := map[string]bool{}
	out := make([]core.HistoryChat, 0, len(rawChannels))
	for _, ch := range rawChannels {
		id := strings.TrimSpace(ch.ID)
		chType, ok := channelTypeFor(ch)
		if !ok || !isValidID(id) || seen[id] {
			continue
		}
		seen[id] = true
		channel, ok, err := c.channelOf(ctx, ch, chType, owner.rawID)
		if err != nil {
			return nil, false, err
		}
		if ok {
			out = append(out, core.HistoryChat{Channel: channel})
		}
	}
	return out, false, nil
}

func (c *Connector) channelOf(
	ctx context.Context, ch slackChannel, chType, ownerID string,
) (core.SourceChannel, bool, error) {
	people, err := c.peopleFor(ctx, ch.User)
	if err != nil {
		return core.SourceChannel{}, false, err
	}
	members, title := directMembers(ch, chType, people, ownerID)
	channel, ok := parseChannel(ch, members, title)
	return channel, ok, nil
}

func (c *Connector) PageHistoryChat(ctx context.Context, chatRef, suite, before string) (core.HistoryChatPage, error) {
	channelID, ok := parseChatRef(chatRef)
	if !ok {
		return core.HistoryChatPage{}, c.invalidTarget(chatRef)
	}
	owner, err := c.ownerDetails(ctx)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	chType, err := c.resolveChannelType(ctx, channelID)
	if err != nil {
		return core.HistoryChatPage{}, err
	}

	params := url.Values{"channel": {channelID}, "limit": {strconv.Itoa(historyPageSize)}}
	if cursor := strings.TrimSpace(suite); cursor != "" {
		params.Set("cursor", cursor)
	} else if t, parseErr := core.ParseUTC(strings.TrimSpace(before)); parseErr == nil {
		params.Set("latest", strconv.FormatInt(t.Unix(), 10)+".999999")
	}

	var reply messagesReply
	if err := c.getJSON(ctx, conversationsHistoryMethod, params, &reply); err != nil {
		return core.HistoryChatPage{}, err
	}
	messages, err := c.parseWithPeople(ctx, reply.Messages, channelID, chType, owner.rawID)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	next := ""
	if cursor := strings.TrimSpace(reply.ResponseMetadata.NextCursor); reply.HasMore && cursor != "" {
		next = cursor
	}
	return core.HistoryChatPage{
		Messages: messages,
		Next:     next,
		Oldest:   oldestISO(reply.Messages),
	}, nil
}

func oldestISO(msgs []slackMessage) string {
	oldest := oldestTS(msgs)
	if oldest == "" {
		return ""
	}
	t, _ := parseTS(oldest)
	return core.ToUTCISO(t)
}
