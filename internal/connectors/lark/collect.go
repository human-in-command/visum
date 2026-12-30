// Chat collection and per-conversation cursor management for Lark (Feishu).
package lark

import (
	"cmp"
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
	chatsPath    = "/open-apis/im/v1/chats"
	messagesPath = "/open-apis/im/v1/messages"

	maxChatPages       = 20
	maxMessagePages    = 3
	chatPageSize       = 100
	maxMessagePageSize = 50
	maxSeenPerChat     = 200
)

type chatCursor struct {
	TS       string   `json:"ts,omitempty"`
	Seen     []string `json:"vus,omitempty"` //nolint:misspell // cursor key shared with other connectors
	Floor    string   `json:"plancher,omitempty"`
	RereadAt string   `json:"relu_le,omitempty"`
}

type chatListData struct {
	Items     []rawChat `json:"items"`
	PageToken string    `json:"page_token"`
	HasMore   bool      `json:"has_more"`
}

type messageListData struct {
	Items     []rawMessage `json:"items"`
	PageToken string       `json:"page_token"`
	HasMore   bool         `json:"has_more"`
}

type collectState struct {
	prev             map[string]chatCursor
	next             map[string]chatCursor
	initial          bool
	now              string
	unknownThreshold string
	ownerID          string
	ownerName        string
	ownerPerson      core.SourcePerson
	hasOwner         bool
	channelsByRef    map[string]core.SourceChannel
	channels         []core.SourceChannel
	messages         []core.SourceMessage
	warnings         []string
	gaps             []core.CollectionGap
}

func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	if request.Scope == core.CollectWithoutTeams || request.Scope == core.CollectNotes {
		return core.Collection{Cursors: wire.CloneCursors(request.Cursors)}, nil
	}
	prev, initial := wire.ParseChatCursors[chatCursor](request.Cursors, stripChatPrefix)
	next := copyChatCursorsWithPrefix(prev)
	unknownThreshold := unknownChatThreshold(prev, nil)

	owner, err := c.Owner(ctx)
	if err != nil {
		return core.Collection{}, err
	}
	rawChats, truncated, err := c.listRawChats(ctx, maxChatPages)
	if err != nil {
		return core.Collection{}, err
	}

	ownerID := ownerOpenIDFromAccount(owner)
	state := collectState{
		prev:             prev,
		next:             next,
		initial:          initial,
		now:              request.Now,
		unknownThreshold: unknownThreshold,
		ownerID:          ownerID,
		ownerName:        owner.Name,
		ownerPerson:      ownerPersonFromAccount(owner),
		hasOwner:         ownerID != "",
		channelsByRef:    map[string]core.SourceChannel{},
	}
	if truncated {
		state.warnings = append(state.warnings,
			"lark: chat list stopped after "+strconv.Itoa(maxChatPages)+" pages, some groups were not read")
	}
	if err := c.collectChats(ctx, rawChats, &state); err != nil {
		return core.Collection{}, err
	}

	slices.SortStableFunc(state.messages, func(a, b core.SourceMessage) int {
		return strings.Compare(a.ReceivedAt, b.ReceivedAt)
	})
	cursors, err := buildCollectionCursors(request.Cursors, state.next)
	if err != nil {
		return core.Collection{}, err
	}
	out := core.Collection{
		Channels:  state.channels,
		Messages:  state.messages,
		Cursors:   cursors,
		Warnings:  state.warnings,
		FirstPass: initial,
		Gaps:      state.gaps,
	}
	if initial {
		out.InitialSections = []string{"chats"}
	}
	return out, nil
}

func (c *Connector) collectChats(ctx context.Context, rawChats []rawChat, state *collectState) error {
	seenChats := map[string]bool{}
	for _, chat := range rawChats {
		chatID := strings.TrimSpace(chat.ChatID)
		if !isValidID(chatID) || seenChats[chatID] {
			continue
		}
		seenChats[chatID] = true
		c.chatModes.set(chatID, chat.ChatMode)

		prevCur, hasPrev := state.prev[chatID]
		from := readFrom(prevCur)
		rawMsgs, cut, err := c.listRawMessages(ctx, chatID, maxMessagePages, maxMessagePageSize, from, "")
		if err != nil {
			if isGlobalCollectError(ctx, err) {
				return err
			}
			state.warnings = append(state.warnings, "lark "+chatID+": "+err.Error())
			continue
		}

		withReplies, threadWarnings, err := c.withThreadReplies(ctx, chatID, rawMsgs, from)
		if err != nil {
			return err
		}
		state.warnings = append(state.warnings, threadWarnings...)

		chType := channelTypeForMode(chat.ChatMode)
		readMsgs := parseMessages(withReplies, chatID, chType, state.ownerID, state.ownerName)
		if cut && !state.initial {
			state.noteCut(chatID, prevCur.TS, hasPrev, rawMsgs, readMsgs)
		}
		retained := filterCollectedMessages(readMsgs, prevCur, hasPrev, state.initial, state.unknownThreshold)
		updateChatCursor(state.next, chatID, prevCur, hasPrev, readMsgs)
		state.setFloor(chatID, prevCur, hasPrev, readMsgs)
		if len(retained) == 0 {
			continue
		}
		state.messages = append(state.messages, retained...)
		members := collectMembers(retained, state.ownerPerson, state.hasOwner)
		channel, ok := parseChannel(chat, members)
		if !ok {
			continue
		}
		if _, exists := state.channelsByRef[channel.Ref]; !exists {
			state.channelsByRef[channel.Ref] = channel
			state.channels = append(state.channels, channel)
		}
	}
	return nil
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

func (c *Connector) listRawChats(ctx context.Context, maxPages int) ([]rawChat, bool, error) {
	all := []rawChat{}
	pageToken := ""
	for range maxPages {
		params := url.Values{"page_size": {strconv.Itoa(chatPageSize)}}
		if pageToken != "" {
			params.Set("page_token", pageToken)
		}
		var page chatListData
		if err := c.api.getJSON(ctx, chatsPath, params, &page); err != nil {
			return nil, false, err
		}
		all = append(all, page.Items...)
		if !page.HasMore || strings.TrimSpace(page.PageToken) == "" {
			return all, false, nil
		}
		pageToken = strings.TrimSpace(page.PageToken)
	}
	return all, true, nil
}

func (c *Connector) listRawMessages(
	ctx context.Context, chatID string, maxPages, pageSize int, startISO, endISO string,
) ([]rawMessage, bool, error) {
	if pageSize < 1 {
		pageSize = 1
	}
	if pageSize > maxMessagePageSize {
		pageSize = maxMessagePageSize
	}
	params := url.Values{
		"container_id_type": {"chat"},
		"container_id":      {chatID},
		"sort_type":         {"ByCreateTimeDesc"},
		"page_size":         {strconv.Itoa(pageSize)},
	}
	if startSec := unixSecondsParam(startISO); startSec != "" {
		params.Set("start_time", startSec)
	}
	if endSec := unixSecondsParam(endISO); endSec != "" {
		params.Set("end_time", endSec)
	}
	return c.listMessagePages(ctx, params, maxPages)
}

func unixSecondsParam(iso string) string {
	trimmed := strings.TrimSpace(iso)
	if trimmed == "" {
		return ""
	}
	t, err := core.ParseUTC(trimmed)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(t.Unix(), 10)
}

func readFrom(prev chatCursor) string {
	return wire.ReadFrom(prev.TS, cmp.Or(prev.Floor, prev.TS))
}

func (s *collectState) setFloor(chatID string, prev chatCursor, hasPrev bool, readMsgs []core.SourceMessage) {
	key := channelRef(chatID)
	cur := s.next[key]
	threshold := ""
	if !hasPrev && !s.initial {
		threshold = cmp.Or(s.unknownThreshold, unknownChatThreshold(nil, readMsgs))
	}
	cur.Floor = cmp.Or(prev.Floor, prev.TS, threshold, cur.TS)
	cur.RereadAt = s.now
	s.next[key] = cur
}

func (s *collectState) noteCut(
	chatID, cursor string, hasPrev bool, rawMsgs []rawMessage, readMsgs []core.SourceMessage,
) {
	floor := cursor
	if !hasPrev {
		floor = cmp.Or(s.unknownThreshold, unknownChatThreshold(nil, readMsgs))
	}
	answered := make([]string, 0, len(rawMsgs))
	for _, raw := range rawMsgs {
		if ts := parseMillisISO(raw.CreateTime); ts != "" {
			answered = append(answered, ts)
		}
	}
	gap, warning := wire.PageCut(channelRef(chatID), cursor, floor, answered)
	if gap != nil {
		s.gaps = append(s.gaps, *gap)
	}
	if warning != "" {
		s.warnings = append(s.warnings, "lark "+chatID+": "+warning)
	}
}

func copyChatCursorsWithPrefix(prev map[string]chatCursor) map[string]chatCursor {
	next := make(map[string]chatCursor, len(prev))
	for chatID, cur := range prev {
		cur.Seen = slices.Clone(cur.Seen)
		next[channelRef(chatID)] = cur
	}
	return next
}

func unknownChatThreshold(prev map[string]chatCursor, readMsgs []core.SourceMessage) string {
	cursorTimes := make([]string, 0, len(prev))
	for _, cur := range prev {
		cursorTimes = append(cursorTimes, cur.TS)
	}
	messageTimes := make([]string, 0, len(readMsgs))
	for _, msg := range readMsgs {
		messageTimes = append(messageTimes, msg.ReceivedAt)
	}
	return wire.UnknownChatThreshold(cursorTimes, messageTimes)
}

func filterCollectedMessages(
	readMsgs []core.SourceMessage, prev chatCursor, hasPrev, initial bool, unknownThreshold string,
) []core.SourceMessage {
	if hasPrev {
		seen := make(map[string]bool, len(prev.Seen))
		for _, ref := range prev.Seen {
			seen[ref] = true
		}
		from := readFrom(prev)
		lastRead := cmp.Or(prev.RereadAt, prev.TS)
		out := make([]core.SourceMessage, 0, len(readMsgs))
		for _, msg := range readMsgs {
			edited := msg.EditedAt != "" && msg.EditedAt > lastRead
			if (!seen[msg.Ref] || edited) && (from == "" || msg.ReceivedAt >= from) {
				out = append(out, msg)
			}
		}
		return out
	}
	if initial {
		return slices.Clone(readMsgs)
	}
	threshold := cmp.Or(unknownThreshold, unknownChatThreshold(nil, readMsgs))
	out := make([]core.SourceMessage, 0, len(readMsgs))
	for _, msg := range readMsgs {
		if threshold == "" || msg.ReceivedAt >= threshold {
			out = append(out, msg)
		}
	}
	return out
}

func updateChatCursor(
	next map[string]chatCursor, chatID string, prev chatCursor, hasPrev bool, readMsgs []core.SourceMessage,
) {
	key := channelRef(chatID)
	if len(readMsgs) == 0 {
		if _, exists := next[key]; !exists {
			next[key] = chatCursor{TS: prev.TS, Seen: slices.Clone(prev.Seen)}
		}
		return
	}
	latestTS := prev.TS
	seen := slices.Clone(prev.Seen)
	seenSet := make(map[string]bool, len(seen))
	for _, ref := range seen {
		seenSet[ref] = true
	}
	read := make([]string, 0, len(readMsgs))
	for _, msg := range readMsgs {
		read = append(read, msg.Ref)
		if msg.ReceivedAt > latestTS {
			latestTS = msg.ReceivedAt
		}
		if !seenSet[msg.Ref] {
			seenSet[msg.Ref] = true
			seen = append(seen, msg.Ref)
		}
	}
	seen = wire.TrimSeen(seen, read, maxSeenPerChat)
	if !hasPrev && latestTS == "" {
		latestTS = readMsgs[len(readMsgs)-1].ReceivedAt
	}
	next[key] = chatCursor{TS: latestTS, Seen: seen}
}

func buildCollectionCursors(base core.ConnectorCursors, chats map[string]chatCursor) (core.ConnectorCursors, error) {
	cursors, err := wire.SetChatCursors(base, chats)
	if err != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode lark cursors"}
	}
	return cursors, nil
}

func ownerPersonFromAccount(owner core.SourceAccount) core.SourcePerson {
	openID := ownerOpenIDFromAccount(owner)
	if openID == "" {
		return core.SourcePerson{}
	}
	return core.SourcePerson{
		Name:        owner.Name,
		Mail:        owner.Mail,
		MessagingID: RefPrefix + ":" + openID,
	}
}

func collectMembers(msgs []core.SourceMessage, owner core.SourcePerson, hasOwner bool) []core.SourcePerson {
	var groups [][]core.SourcePerson
	if hasOwner {
		groups = append(groups, []core.SourcePerson{owner})
	}
	authors := make([]core.SourcePerson, 0, len(msgs))
	for _, msg := range msgs {
		if msg.Author.MessagingID != "" {
			authors = append(authors, msg.Author)
		}
	}
	groups = append(groups, authors)
	return wire.MergePeople(groups...)
}
