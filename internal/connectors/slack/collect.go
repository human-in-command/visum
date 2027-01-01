// Incremental chat collection and per-conversation cursors for Slack.
package slack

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
	usersConversationsMethod   = "users.conversations"
	conversationsHistoryMethod = "conversations.history"
	conversationsRepliesMethod = "conversations.replies"
	activeConversationTypes    = "public_channel,private_channel,mpim,im"
	maxChannelPages            = 10
	channelPageSize            = 200
	historyPageSize            = 100
	maxHistoryPages            = 5
	maxReplyPages              = 5
	maxSeenPerChannel          = 200
)

type chatCursor struct {
	OldestTS  string   `json:"oldest_ts,omitempty"`
	Seen      []string `json:"vus,omitempty"` //nolint:misspell // cursor key shared with other connectors
	ThreadsTS string   `json:"fils_ts,omitempty"`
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

type usersConversationsReply struct {
	slackReply
	Channels []slackChannel `json:"channels"`
}

type messagesReply struct {
	slackReply
	Messages []slackMessage `json:"messages"`
	HasMore  bool           `json:"has_more"`
}

func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	if request.Scope == core.CollectWithoutTeams || request.Scope == core.CollectNotes {
		return core.Collection{Cursors: wire.CloneCursors(request.Cursors)}, nil
	}
	prev, initial := wire.ParseChatCursors[chatCursor](request.Cursors, stripChatPrefix)
	owner, err := c.ownerDetails(ctx)
	if err != nil {
		return core.Collection{}, err
	}
	rawChannels, err := c.listActiveChannels(ctx)
	if err != nil {
		return core.Collection{}, err
	}
	state := collectState{
		prev:          prev,
		next:          copyChatCursorsWithPrefix(prev),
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

func (c *Connector) listActiveChannels(ctx context.Context) ([]slackChannel, error) {
	var out []slackChannel
	cursor := ""
	for range maxChannelPages {
		params := url.Values{
			"types":            {activeConversationTypes},
			"exclude_archived": {"true"},
			"limit":            {strconv.Itoa(channelPageSize)},
		}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		var reply usersConversationsReply
		if err := c.getJSON(ctx, usersConversationsMethod, params, &reply); err != nil {
			return nil, err
		}
		c.cacheChannels(reply.Channels...)
		out = append(out, reply.Channels...)
		cursor = strings.TrimSpace(reply.ResponseMetadata.NextCursor)
		if cursor == "" {
			break
		}
	}
	return out, nil
}

func (c *Connector) collectChannels(ctx context.Context, rawChannels []slackChannel, state *collectState) error {
	seen := map[string]bool{}
	active, failed := 0, 0
	var lastErr error
	for _, ch := range rawChannels {
		id := strings.TrimSpace(ch.ID)
		chType, ok := channelTypeFor(ch)
		if !ok || !isValidID(id) || seen[id] {
			continue
		}
		seen[id] = true
		active++
		if err := c.collectChannel(ctx, ch, chType, state); err != nil {
			if isGlobalError(ctx, err) {
				return err
			}
			failed++
			lastErr = err
			state.warnings = append(state.warnings, "slack "+id+": "+err.Error())
		}
	}
	if active > 0 && failed == active {
		return lastErr
	}
	return nil
}

func (c *Connector) collectChannel(ctx context.Context, ch slackChannel, chType string, state *collectState) error {
	id := strings.TrimSpace(ch.ID)
	cursor := state.prev[id]
	since := cursor.OldestTS
	if !isValidTS(since) {
		since = ""
	}
	threadsSince := cursor.ThreadsTS
	if !isValidTS(threadsSince) {
		threadsSince = since
	}
	raw, parents, ceiling, truncated, err := c.fetchChannel(ctx, id, since)
	if err != nil {
		return err
	}
	if truncated {
		state.warnings = append(state.warnings, truncationWarning(id, maxHistoryPages))
	}
	replies, failed, err := c.fetchReplies(ctx, id, parents, threadsSince, state)
	if err != nil {
		return err
	}
	all := mergeByTS(raw, replies)
	people, err := c.peopleFor(ctx, append(append(senderIDs(all), mentionedIDs(all)...), ch.User)...)
	if err != nil {
		return err
	}
	msgs := parseMessages(all, messageScope{
		channelName: c.channelName,
		channelID:   id,
		channelType: chType,
		ownerID:     state.owner.rawID,
		people:      people,
	})
	retained := dropSeen(msgs, cursor.Seen)
	next := advanceCursor(cursor, raw, msgs)
	next.ThreadsTS = threadWatermark(threadsSince, parents, ceiling, failed)
	state.next[chatRef(id)] = next
	if len(retained) == 0 {
		return nil
	}
	state.messages = append(state.messages, retained...)
	members, title := directMembers(ch, chType, people, state.owner.rawID)
	channel, ok := parseChannel(ch, members, title)
	if !ok {
		return nil
	}
	if _, exists := state.channelsByRef[channel.Ref]; !exists {
		state.channelsByRef[channel.Ref] = channel
		state.channels = append(state.channels, channel)
	}
	return nil
}

func (c *Connector) fetchHistory(ctx context.Context, channelID, oldest string) ([]slackMessage, bool, error) {
	params := url.Values{"channel": {channelID}, "limit": {strconv.Itoa(historyPageSize)}}
	if oldest != "" {
		params.Set("oldest", oldest)
		params.Set("inclusive", "false")
	}
	return c.fetchMessagePages(ctx, conversationsHistoryMethod, params, maxHistoryPages)
}

func (c *Connector) fetchMessagePages(
	ctx context.Context, method string, params url.Values, maxPages int,
) ([]slackMessage, bool, error) {
	var out []slackMessage
	for range maxPages {
		var reply messagesReply
		if err := c.getJSON(ctx, method, params, &reply); err != nil {
			return nil, false, err
		}
		out = append(out, reply.Messages...)
		cursor := strings.TrimSpace(reply.ResponseMetadata.NextCursor)
		if !reply.HasMore || cursor == "" {
			return out, false, nil
		}
		params.Set("cursor", cursor)
	}
	return out, true, nil
}

func truncationWarning(scope string, pages int) string {
	return "slack " + scope + ": stopped after " + strconv.Itoa(pages) + " pages, some messages were not read"
}

func (c *Connector) fetchReplies(
	ctx context.Context, channelID string, parents []slackMessage, oldest string, state *collectState,
) ([]slackMessage, bool, error) {
	var out []slackMessage
	failed := false
	for _, parent := range parents {
		if parent.ReplyCount <= 0 || !isValidTS(parent.TS) || !threadHasNew(parent, oldest) {
			continue
		}
		replies, truncated, err := c.fetchThread(ctx, channelID, parent.TS, oldest)
		if err != nil {
			if isGlobalError(ctx, err) {
				return nil, false, err
			}
			failed = true
			state.warnings = append(state.warnings, "slack "+channelID+" thread "+parent.TS+": "+err.Error())
			continue
		}
		if truncated {
			state.warnings = append(state.warnings, truncationWarning(channelID+" thread "+parent.TS, maxReplyPages))
		}
		for _, reply := range replies {
			if reply.TS != parent.TS && (oldest == "" || compareTS(reply.TS, oldest) > 0) {
				out = append(out, reply)
			}
		}
	}
	return out, failed, nil
}

func (c *Connector) fetchThread(ctx context.Context, channelID, threadTS, oldest string) ([]slackMessage, bool, error) {
	params := url.Values{"channel": {channelID}, "ts": {threadTS}, "limit": {strconv.Itoa(historyPageSize)}}
	if oldest != "" {
		params.Set("oldest", oldest)
	}
	return c.fetchMessagePages(ctx, conversationsRepliesMethod, params, maxReplyPages)
}

func threadHasNew(parent slackMessage, oldest string) bool {
	return oldest == "" || parent.LatestReply == "" || compareTS(parent.LatestReply, oldest) > 0
}

var systemUsers = map[string]bool{"USLACKBOT": true, "USLACK": true}

func directMembers(
	ch slackChannel, chType string, people map[string]core.SourcePerson, ownerID string,
) ([]core.SourcePerson, string) {
	if chType != core.ChannelTypeChat1a1 || !isValidID(strings.TrimSpace(ch.User)) {
		return nil, ""
	}
	person := people[strings.TrimSpace(ch.User)]
	if id := strings.TrimSpace(ch.User); id == ownerID || systemUsers[id] {
		return nil, person.Name
	}
	return []core.SourcePerson{person}, person.Name
}

func dropSeen(msgs []core.SourceMessage, seen []string) []core.SourceMessage {
	if len(seen) == 0 {
		return msgs
	}
	known := make(map[string]bool, len(seen))
	for _, ref := range seen {
		known[ref] = true
	}
	out := make([]core.SourceMessage, 0, len(msgs))
	for _, msg := range msgs {
		if !known[msg.Ref] {
			out = append(out, msg)
		}
	}
	return out
}

func advanceCursor(prev chatCursor, history []slackMessage, msgs []core.SourceMessage) chatCursor {
	latest := prev.OldestTS
	for _, msg := range history {
		if isValidTS(msg.TS) && compareTS(msg.TS, latest) > 0 {
			latest = msg.TS
		}
	}
	seen := slices.Clone(prev.Seen)
	known := make(map[string]bool, len(seen))
	for _, ref := range seen {
		known[ref] = true
	}
	readRefs := make([]string, 0, len(msgs))
	for _, msg := range msgs {
		readRefs = append(readRefs, msg.Ref)
		if !known[msg.Ref] {
			known[msg.Ref] = true
			seen = append(seen, msg.Ref)
		}
	}
	seen = wire.TrimSeen(seen, readRefs, maxSeenPerChannel)
	return chatCursor{OldestTS: latest, Seen: seen}
}

func copyChatCursorsWithPrefix(prev map[string]chatCursor) map[string]chatCursor {
	next := make(map[string]chatCursor, len(prev))
	for id, cur := range prev {
		cur.Seen = slices.Clone(cur.Seen)
		next[chatRef(id)] = cur
	}
	return next
}
