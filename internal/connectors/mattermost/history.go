// Paginated chat history backfill for Mattermost.
package mattermost

import (
	"context"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func (c *Connector) ListHistoryChats(ctx context.Context) ([]core.HistoryChat, bool, error) {
	var rawChannels []mmChannel
	if err := c.getJSON(ctx, myChannelsPath, nil, &rawChannels); err != nil {
		return nil, false, err
	}
	c.cacheChannels(rawChannels)
	seen := map[string]bool{}
	out := make([]core.HistoryChat, 0, len(rawChannels))
	for _, raw := range rawChannels {
		id := strings.TrimSpace(raw.ID)
		if !isValidID(id) || seen[id] {
			continue
		}
		seen[id] = true
		channel, ok := parseChannel(raw, nil, "")
		if !ok {
			continue
		}
		out = append(out, core.HistoryChat{Channel: channel})
	}
	return out, false, nil
}

func (c *Connector) PageHistoryChat(ctx context.Context, chatRef, suite, _ string) (core.HistoryChatPage, error) {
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

	params := url.Values{"per_page": {strconv.Itoa(postsPerPage)}}
	if beforeID := strings.TrimSpace(suite); beforeID != "" {
		if !isValidID(beforeID) {
			return core.HistoryChatPage{}, c.invalidTarget(beforeID)
		}
		params.Set("before", beforeID)
	}

	var list mmPostList
	if err := c.getJSON(ctx, "/channels/"+wire.QuotePath(channelID)+"/posts", params, &list); err != nil {
		return core.HistoryChatPage{}, err
	}
	c.resolveMissingUsers(ctx, list)
	messages := parsePostList(list, channelID, chType, owner.rawID, owner.username, c.cachedUser)
	oldestID, oldestISO := oldestPost(list)
	next := ""
	if len(list.Order) >= postsPerPage && oldestID != "" {
		next = oldestID
	}
	return core.HistoryChatPage{
		Messages: messages,
		Next:     next,
		Oldest:   oldestISO,
	}, nil
}

func oldestPost(list mmPostList) (string, string) {
	var oldestID string
	var oldestMS int64
	pageIDs := list.Order
	if len(pageIDs) == 0 {
		pageIDs = slices.Collect(maps.Keys(list.Posts))
	}
	for _, key := range pageIDs {
		post := list.Posts[key]
		id := strings.TrimSpace(post.ID)
		if !isValidID(id) || post.CreateAt <= 0 {
			continue
		}
		if oldestMS == 0 || post.CreateAt < oldestMS {
			oldestMS = post.CreateAt
			oldestID = id
		}
	}
	if oldestMS <= 0 {
		return "", ""
	}
	return oldestID, core.ToUTCISO(time.UnixMilli(oldestMS).UTC())
}
