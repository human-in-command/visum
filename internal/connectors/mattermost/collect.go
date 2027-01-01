// Incremental chat collection and per-channel cursor management for Mattermost.
package mattermost

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	myChannelsPath    = "/users/me/channels"
	postsPerPage      = 60
	maxSeenPerChannel = 200
)

type chatCursor struct {
	SinceMS int64    `json:"since_ms,omitempty"`
	Seen    []string `json:"vus,omitempty"` //nolint:misspell // cursor key shared with other connectors
}

type collectState struct {
	prev          map[string]chatCursor
	next          map[string]chatCursor
	initial       bool
	owner         ownerInfo
	channelsByRef map[string]core.SourceChannel
	channels      []core.SourceChannel
	messages      []core.SourceMessage
	warnings      []string
}

func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	if request.Scope == core.CollectWithoutTeams || request.Scope == core.CollectNotes {
		return core.Collection{Cursors: wire.CloneCursors(request.Cursors)}, nil
	}
	prev, initial := wire.ParseChatCursors[chatCursor](request.Cursors, stripChatPrefix)
	next := copyChatCursorsWithPrefix(prev)

	owner, err := c.ownerDetails(ctx)
	if err != nil {
		return core.Collection{}, err
	}
	var rawChannels []mmChannel
	if err := c.getJSON(ctx, myChannelsPath, nil, &rawChannels); err != nil {
		return core.Collection{}, err
	}
	c.cacheChannels(rawChannels)

	state := collectState{
		prev:          prev,
		next:          next,
		initial:       initial,
		owner:         owner,
		channelsByRef: map[string]core.SourceChannel{},
	}
	if err := c.collectChannels(ctx, rawChannels, &state); err != nil {
		return core.Collection{}, err
	}

	slices.SortStableFunc(state.messages, func(a, b core.SourceMessage) int {
		return strings.Compare(a.ReceivedAt, b.ReceivedAt)
	})
	cursors, err := wire.SetChatCursors(request.Cursors, state.next)
	if err != nil {
		return core.Collection{}, err
	}
	out := core.Collection{
		Channels:  state.channels,
		Messages:  state.messages,
		Cursors:   cursors,
		Warnings:  state.warnings,
		FirstPass: initial,
	}
	if initial {
		out.InitialSections = []string{"chats", core.SectionForChannelType(core.ChannelTypeTeam)}
	}
	return out, nil
}

func (c *Connector) collectChannels(ctx context.Context, rawChannels []mmChannel, state *collectState) error {
	seenChannels := map[string]bool{}
	activeCount := 0
	var lastErr error
	for _, ch := range rawChannels {
		id := strings.TrimSpace(ch.ID)
		if ch.DeleteAt > 0 || !isValidID(id) || seenChannels[id] {
			continue
		}
		chType, ok := channelTypeFor(ch.Type)
		if !ok {
			continue
		}
		seenChannels[id] = true
		activeCount++

		prevCur, hasPrev := state.prev[id]
		list, err := c.fetchChannelPosts(ctx, id, prevCur.SinceMS)
		if err != nil {
			if isGlobalCollectError(ctx, err) {
				return err
			}
			lastErr = err
			state.warnings = append(state.warnings, "mattermost "+id+": "+err.Error())
			continue
		}

		members, _ := c.fetchChannelUsersBestEffort(ctx, id)
		c.resolveMissingUsers(ctx, list)
		rawPosts := orderedPosts(list)
		msgs := parsePostList(list, id, chType, state.owner.rawID, state.owner.username, c.cachedUser)
		retained := filterCollectedPosts(msgs, rawPosts, prevCur, hasPrev)
		updateChannelCursor(state.next, id, prevCur, rawPosts, msgs)
		if len(retained) == 0 {
			continue
		}
		state.messages = append(state.messages, retained...)
		titleFallback := directTitleFallback(ch, members, state.owner.rawID)
		channel, ok := parseChannel(ch, members, titleFallback)
		if !ok {
			continue
		}
		if _, exists := state.channelsByRef[channel.Ref]; !exists {
			state.channelsByRef[channel.Ref] = channel
			state.channels = append(state.channels, channel)
		}
	}
	if activeCount > 0 && len(state.warnings) == activeCount && lastErr != nil {
		return lastErr
	}
	return nil
}

func (c *Connector) fetchChannelPosts(ctx context.Context, channelID string, sinceMS int64) (mmPostList, error) {
	params := url.Values{}
	if sinceMS > 0 {
		params.Set("since", strconv.FormatInt(sinceMS, 10))
	} else {
		params.Set("per_page", strconv.Itoa(postsPerPage))
	}
	var list mmPostList
	err := c.getJSON(ctx, "/channels/"+wire.QuotePath(channelID)+"/posts", params, &list)
	return list, err
}

func (c *Connector) fetchChannelUsersBestEffort(ctx context.Context, channelID string) ([]core.SourcePerson, error) {
	params := url.Values{
		"in_channel": {channelID},
		"page":       {"0"},
		"per_page":   {"100"},
	}
	var users []mmUser
	if err := c.getJSON(ctx, "/users", params, &users); err != nil {
		return nil, err
	}
	c.cacheUsers(users)
	members := make([]core.SourcePerson, 0, len(users))
	for _, u := range users {
		if isValidID(strings.TrimSpace(u.ID)) {
			members = append(members, userToPerson(u))
		}
	}
	return wire.MergePeople(members), nil
}

func directTitleFallback(ch mmChannel, members []core.SourcePerson, ownerRawID string) string {
	if strings.ToUpper(strings.TrimSpace(ch.Type)) != "D" {
		return ""
	}
	ownerRef := userRef(ownerRawID)
	for _, m := range members {
		if m.MessagingID != "" && m.MessagingID != ownerRef && m.Name != "" {
			return m.Name
		}
	}
	return ""
}

func filterCollectedPosts(msgs []core.SourceMessage, rawPosts []mmPost, prev chatCursor, hasPrev bool) []core.SourceMessage {
	if !hasPrev || len(prev.Seen) == 0 {
		return msgs
	}
	seen := make(map[string]bool, len(prev.Seen))
	for _, ref := range prev.Seen {
		seen[ref] = true
	}
	editedAfter := make(map[string]bool)
	for _, post := range rawPosts {
		if post.EditAt > 0 && post.UpdateAt > prev.SinceMS {
			editedAfter[messageRef(post.ChannelID, post.ID)] = true
		}
	}
	out := make([]core.SourceMessage, 0, len(msgs))
	for _, msg := range msgs {
		if !seen[msg.Ref] || editedAfter[msg.Ref] {
			out = append(out, msg)
		}
	}
	return out
}

func updateChannelCursor(next map[string]chatCursor, channelID string, prev chatCursor, rawPosts []mmPost, msgs []core.SourceMessage) {
	maxTS := prev.SinceMS
	for _, post := range rawPosts {
		if post.CreateAt > maxTS {
			maxTS = post.CreateAt
		}
		if post.UpdateAt > maxTS {
			maxTS = post.UpdateAt
		}
	}
	seen := slices.Clone(prev.Seen)
	seenSet := make(map[string]bool, len(seen))
	for _, ref := range seen {
		seenSet[ref] = true
	}
	readRefs := make([]string, 0, len(msgs))
	for _, msg := range msgs {
		readRefs = append(readRefs, msg.Ref)
		if !seenSet[msg.Ref] {
			seenSet[msg.Ref] = true
			seen = append(seen, msg.Ref)
		}
	}
	seen = wire.TrimSeen(seen, readRefs, maxSeenPerChannel)
	next[chatRef(channelID)] = chatCursor{
		SinceMS: maxTS,
		Seen:    seen,
	}
}

func copyChatCursorsWithPrefix(prev map[string]chatCursor) map[string]chatCursor {
	next := make(map[string]chatCursor, len(prev))
	for id, cur := range prev {
		cur.Seen = slices.Clone(cur.Seen)
		next[chatRef(id)] = cur
	}
	return next
}

func isGlobalCollectError(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	var ce *core.ConnectorError
	if !errors.As(err, &ce) {
		return false
	}
	return ce.Code == core.CodeAuthRequired || ce.Code == core.CodeRateLimited
}
