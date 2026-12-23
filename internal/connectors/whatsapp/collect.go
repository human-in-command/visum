// The incremental chats pass of the WhatsApp (GOWA) adapter (`collecter` of `assistant/connecteurs/whatsapp/`): the
// session check first (session.go), per-chat cursors, unchanged chats skipped, the window kept for a chat discovered
// after the first pass, the warning of a chat that failed, and the gap of a chat cut at the page bound.

package whatsapp

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

type chatCursor struct {
	TS       string   `json:"ts,omitempty"`
	Seen     []string `json:"vus,omitempty"`      //nolint:misspell // cursor key shared with Python
	Floor    string   `json:"plancher,omitempty"` // the margin never goes before it
	RereadAt string   `json:"relu_le,omitempty"`  // when its messages were last read
}

type collectState struct {
	prev             map[string]chatCursor
	next             map[string]chatCursor
	initial          bool
	now              string
	unknownThreshold string
	channelsByRef    map[string]core.SourceChannel
	channels         []core.SourceChannel
	messages         []core.SourceMessage
	warnings         []string
	reactions        []core.SourceReactions
	ignoredChats     []string
	gaps             []core.CollectionGap
}

// Collect runs one incremental chats pass across non-ignored GOWA chats.
func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	if request.Scope == core.CollectWithoutTeams || request.Scope == core.CollectNotes {
		return core.Collection{Cursors: wire.CloneCursors(request.Cursors)}, nil
	}
	prev, initial := wire.ParseChatCursors[chatCursor](request.Cursors, normalizeJID)
	next := copyChatCursorsWithPrefix(prev)
	unknownThreshold := unknownChatThreshold(prev, nil)

	if err := c.checkSession(ctx); err != nil {
		return core.Collection{}, err
	}
	rawChats, err := c.listRawChats(ctx, maxChatPages)
	if err != nil {
		return core.Collection{}, err
	}
	state := collectState{
		prev:             prev,
		next:             next,
		initial:          initial,
		now:              request.Now,
		unknownThreshold: unknownThreshold,
		channelsByRef:    map[string]core.SourceChannel{},
	}
	c.collectChats(ctx, rawChats, &state)
	c.collectReactions(ctx, request, &state)
	slices.SortStableFunc(state.messages, func(a, b core.SourceMessage) int {
		return strings.Compare(a.ReceivedAt, b.ReceivedAt)
	})
	cursors, err := buildCollectionCursors(request.Cursors, state.next)
	if err != nil {
		return core.Collection{}, err
	}
	out := core.Collection{
		Channels:             state.channels,
		Messages:             state.messages,
		Cursors:              cursors,
		Warnings:             state.warnings,
		FirstPass:            initial,
		Reactions:            state.reactions,
		IgnoredReactionChats: state.ignoredChats,
		Gaps:                 state.gaps,
	}
	if initial {
		out.InitialSections = []string{"chats"}
	}
	return out, nil
}

func (c *Connector) collectChats(ctx context.Context, rawChats []map[string]any, state *collectState) {
	owner, hasOwner := c.settings.ownerMember()
	for _, raw := range rawChats {
		jid := normalizeJID(wire.String(wire.FirstField(raw, "jid", "chat_jid", "id")))
		if jid == "" || isIgnoredJID(jid) {
			continue
		}
		prevCur, hasPrev := state.prev[jid]
		if hasPrev && chatUnchanged(raw, prevCur) && !wire.RereadDue(state.now, prevCur.TS, prevCur.RereadAt) {
			continue // its cursor is already carried over by copyChatCursorsWithPrefix
		}
		rawMsgs, cut, err := c.listLate(ctx, jid, prevCur)
		if err != nil {
			state.warnings = append(state.warnings, "whatsapp "+jid+" : "+err.Error())
			continue
		}
		readMsgs := normalizeMessages(rawMsgs, jid)
		// the first pass only marks where each chat stands: the past it does not reach is not missed
		if cut && !state.initial {
			state.noteCut(jid, prevCur.TS, hasPrev, rawMsgs, readMsgs)
		}
		retained := filterCollectedMessages(readMsgs, prevCur, hasPrev, state.initial, state.unknownThreshold)
		updateChatCursor(state.next, jid, prevCur, hasPrev, readMsgs)
		state.setFloor(jid, prevCur, hasPrev, readMsgs)
		if len(retained) == 0 {
			continue
		}
		state.messages = append(state.messages, retained...)
		channel, ok := parseChannel(raw, retained)
		if !ok {
			continue
		}
		if hasOwner {
			channel.Members = wire.MergePeople([]core.SourcePerson{owner}, channel.Members)
		}
		if _, exists := state.channelsByRef[channel.Ref]; !exists {
			state.channelsByRef[channel.Ref] = channel
			state.channels = append(state.channels, channel)
		}
	}
}

// listLate reads a chat from the margin before its cursor. A bridge answering oldest first that fills every page
// inside the margin would never get past it: the chat is then read from its cursor.
func (c *Connector) listLate(ctx context.Context, jid string, prev chatCursor) ([]map[string]any, bool, error) {
	from := readFrom(prev)
	rawMsgs, cut, err := c.listRawMessages(ctx, jid, maxMessagePages, defaultPageSize, from)
	if err != nil || !cut || from == prev.TS {
		return rawMsgs, cut, err
	}
	msg, first := parseMessage(rawMsgs[0], jid)
	end, last := parseMessage(rawMsgs[len(rawMsgs)-1], jid)
	if !first || !last || msg.ReceivedAt >= end.ReceivedAt {
		return rawMsgs, cut, nil
	}
	return c.listRawMessages(ctx, jid, maxMessagePages, defaultPageSize, prev.TS)
}

func readFrom(prev chatCursor) string {
	return wire.ReadFrom(prev.TS, cmp.Or(prev.Floor, prev.TS))
}

// setFloor records where the margin of a chat stops: where the first pass left it, or the threshold that filtered a
// chat discovered later.
func (s *collectState) setFloor(jid string, prev chatCursor, hasPrev bool, readMsgs []core.SourceMessage) {
	key := RefPrefix + ":" + jid
	cur := s.next[key]
	threshold := ""
	if !hasPrev && !s.initial {
		threshold = cmp.Or(s.unknownThreshold, unknownChatThreshold(nil, readMsgs))
	}
	cur.Floor = cmp.Or(prev.Floor, prev.TS, threshold, cur.TS)
	cur.RereadAt = s.now
	s.next[key] = cur
}

// noteCut tells the chat whose pages were all full: its gap, when messages the pass would have kept are skipped. A
// chat with no cursor keeps only what is recent enough, so older messages cut there are not missed.
func (s *collectState) noteCut(jid, cursor string, hasPrev bool, rawMsgs []map[string]any, readMsgs []core.SourceMessage) {
	floor := cursor
	if !hasPrev {
		floor = cmp.Or(s.unknownThreshold, unknownChatThreshold(nil, readMsgs))
	}
	answered := make([]string, 0, len(rawMsgs))
	for _, raw := range rawMsgs {
		if msg, ok := parseMessage(raw, jid); ok {
			answered = append(answered, msg.ReceivedAt)
		}
	}
	gap, warning := wire.PageCut(RefPrefix+":"+jid, cursor, floor, answered)
	if gap != nil {
		s.gaps = append(s.gaps, *gap)
	}
	if warning != "" {
		s.warnings = append(s.warnings, "whatsapp "+jid+" : "+warning)
	}
}

// collectReactions re-reads the last messages of each chat in request.ReactionChats, for their
// reactions alone. No extra call when the list is empty: collection and cursors stay unchanged.
// A chat read error warns and continues without failing the pass; the chat is reported as
// ignored so its reread cursor advances. A chat that yields no messages still emits an empty
// Reactions entry so its cursor advances per the core.SourceReactions contract.
func (c *Connector) collectReactions(ctx context.Context, request core.CollectRequest, state *collectState) {
	if len(request.ReactionChats) == 0 {
		return
	}
	for _, ref := range request.ReactionChats {
		jid := normalizeJID(ref)
		if jid == "" || isIgnoredJID(jid) {
			continue
		}
		rawMsgs, _, err := c.listRawMessages(ctx, jid, 1, defaultReadChatLimit, "")
		if err != nil {
			state.warnings = append(state.warnings, "whatsapp "+jid+" : "+err.Error())
			state.ignoredChats = append(state.ignoredChats, ref)
			continue
		}
		msgs := normalizeMessages(rawMsgs, jid)
		if len(msgs) == 0 {
			state.reactions = append(state.reactions, core.SourceReactions{ChannelRef: ref, Reactions: []core.SourceReaction{}})
			continue
		}
		for _, msg := range msgs {
			reactions := msg.Reactions
			if reactions == nil {
				reactions = []core.SourceReaction{}
			}
			state.reactions = append(state.reactions, core.SourceReactions{
				ChannelRef: ref,
				MessageRef: msg.Ref,
				Reactions:  reactions,
			})
		}
	}
}

func copyChatCursorsWithPrefix(prev map[string]chatCursor) map[string]chatCursor {
	next := make(map[string]chatCursor, len(prev))
	for jid, cur := range prev {
		cur.Seen = slices.Clone(cur.Seen)
		next[RefPrefix+":"+jid] = cur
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
		out := make([]core.SourceMessage, 0, len(readMsgs))
		for _, msg := range readMsgs {
			if !seen[msg.Ref] && (from == "" || msg.ReceivedAt >= from) {
				out = append(out, msg)
			}
		}
		return out
	}
	if initial {
		return slices.Clone(readMsgs)
	}
	threshold := unknownThreshold
	if threshold == "" {
		threshold = unknownChatThreshold(nil, readMsgs)
	}
	out := make([]core.SourceMessage, 0, len(readMsgs))
	for _, msg := range readMsgs {
		if threshold == "" || msg.ReceivedAt >= threshold {
			out = append(out, msg)
		}
	}
	return out
}

func updateChatCursor(
	next map[string]chatCursor, jid string, prev chatCursor, hasPrev bool, readMsgs []core.SourceMessage,
) {
	key := RefPrefix + ":" + jid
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
	if !hasPrev && latestTS == "" && len(readMsgs) > 0 {
		latestTS = readMsgs[len(readMsgs)-1].ReceivedAt
	}
	next[key] = chatCursor{TS: latestTS, Seen: seen}
}

func buildCollectionCursors(base core.ConnectorCursors, chats map[string]chatCursor) (core.ConnectorCursors, error) {
	cursors, err := wire.SetChatCursors(base, chats)
	if err != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode whatsapp cursors"}
	}
	return cursors, nil
}
