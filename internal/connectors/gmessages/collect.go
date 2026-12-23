// The incremental chats pass (`collecter` of `assistant/connecteurs/gmessages/connecteur.py`): `GET /chats`, then the
// messages of every chat that changed, with one cursor per chat. It never marks anything read at the bridge. A chat that
// fails keeps its cursor and warns; a chat whose pages were cut reports the window it skipped as a gap; a read state is
// told only when the bridge gave it and it moved.

package gmessages

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// chatCursor is where one chat was read up to. Unread is nil until the bridge told it: an unknown state is never read
// as "read".
type chatCursor struct {
	TS       string   `json:"ts,omitempty"`
	Seen     []string `json:"vus,omitempty"` //nolint:misspell // cursor key shared with Python
	Unread   *bool    `json:"non_lu,omitempty"`
	LastID   string   `json:"dernier_id,omitempty"`
	Floor    string   `json:"plancher,omitempty"` // the margin never goes before it
	RereadAt string   `json:"relu_le,omitempty"`  // when its messages were last read
}

type collectState struct {
	prev             map[string]chatCursor
	next             map[string]chatCursor
	initial          bool
	now              string
	unknownThreshold string
	hot              map[string]bool
	channels         map[string]core.SourceChannel
	order            []string
	out              core.Collection
}

// Collect runs one chats pass over the inbox of the bridge.
func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	if request.Scope == core.CollectWithoutTeams || request.Scope == core.CollectNotes {
		return core.Collection{Cursors: wire.CloneCursors(request.Cursors)}, nil
	}
	prev, initial := wire.ParseChatCursors[chatCursor](request.Cursors, func(k string) string { return withoutPrefix(k) })
	times := make([]string, 0, len(prev))
	next := make(map[string]chatCursor, len(prev))
	for id, cur := range prev {
		times = append(times, cur.TS)
		next[RefPrefix+":"+id] = cur.clone()
	}
	state := &collectState{
		prev: prev, next: next, initial: initial, now: request.Now,
		unknownThreshold: wire.UnknownChatThreshold(times, nil),
		hot:              map[string]bool{},
		channels:         map[string]core.SourceChannel{},
	}
	for _, ref := range request.HotChats {
		state.hot[RefPrefix+":"+withoutPrefix(ref)] = true
	}
	rawChats, _, err := c.listChats(ctx, "inbox", maxChatPages)
	if err != nil {
		return core.Collection{}, err
	}
	if err := c.collectChats(ctx, rawChats, state); err != nil {
		return core.Collection{}, err
	}
	slices.SortStableFunc(state.out.Messages, func(a, b core.SourceMessage) int {
		if c := strings.Compare(a.ReceivedAt, b.ReceivedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Ref, b.Ref)
	})
	for _, ref := range state.order {
		state.out.Channels = append(state.out.Channels, state.channels[ref])
	}
	cursors, err := wire.SetChatCursors(request.Cursors, state.next)
	if err != nil {
		return core.Collection{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode gmessages cursors"}
	}
	state.out.Cursors = cursors
	if initial {
		state.out.FirstPass = true
		state.out.InitialSections = []string{"chats"}
	}
	return state.out, nil
}

func (cur chatCursor) clone() chatCursor {
	cur.Seen = slices.Clone(cur.Seen)
	if cur.Unread != nil {
		known := *cur.Unread
		cur.Unread = &known
	}
	return cur
}

// chatFacts are what `GET /chats` says of a chat, before any message is read.
type chatFacts struct {
	id, ref, lastID, lastAt string
	unread                  bool
	unreadKnown             bool
}

func readChatFacts(raw map[string]any) (chatFacts, bool) {
	id := withoutPrefix(raw["id"])
	if id == "" {
		return chatFacts{}, false
	}
	facts := chatFacts{
		id: id, ref: RefPrefix + ":" + id,
		lastID: wire.String(raw["last_message_id"]),
		lastAt: instantISO(raw["last_message_timestamp"], raw["last_message_timestamp_us"]),
	}
	facts.unread, facts.unreadKnown = raw["unread"].(bool)
	return facts, true
}

// unchanged is true when the list of chats proves that nothing arrived since the cursor.
func (f chatFacts) unchanged(prev chatCursor) bool {
	return prev.LastID != "" && prev.TS != "" && f.lastID != "" && f.lastAt != "" &&
		f.lastID == prev.LastID && f.lastAt == prev.TS
}

// readStateChange is the read state to tell: only when the bridge gave it now, had given it before, and it moved.
func (f chatFacts) readStateChange(prev chatCursor, hasPrev bool) (core.SourceReadState, bool) {
	if !hasPrev || prev.Unread == nil || !f.unreadKnown || *prev.Unread == f.unread {
		return core.SourceReadState{}, false
	}
	return core.SourceReadState{ChannelRef: f.ref, Unread: f.unread, LastMessageRef: messageRef(f.lastID)}, true
}

func (c *Connector) collectChats(ctx context.Context, rawChats []map[string]any, state *collectState) error {
	for _, raw := range rawChats {
		if isIgnoredChat(raw) {
			continue
		}
		facts, ok := readChatFacts(raw)
		if !ok {
			continue
		}
		if _, safe := conversationID(facts.id); !safe {
			state.out.Warnings = append(state.out.Warnings, "gmessages : a conversation with an unusable reference was skipped")
			continue
		}
		if err := c.collectChat(ctx, raw, facts, state); err != nil {
			return err
		}
	}
	return nil
}

// collectChat reads one chat. Only a dead connection is an error; a chat that cannot be read warns and keeps its cursor.
func (c *Connector) collectChat(ctx context.Context, raw map[string]any, facts chatFacts, state *collectState) error {
	reader := c.phones()
	c.owner.learn(reader.ownerPhonesOfChat(raw))
	prevCur, hasPrev := state.prev[facts.id]
	change, changed := facts.readStateChange(prevCur, hasPrev)
	if hasPrev && !state.hot[facts.ref] && facts.unchanged(prevCur) &&
		!wire.RereadDue(state.now, prevCur.TS, prevCur.RereadAt) {
		if changed {
			state.out.ReadStates = append(state.out.ReadStates, change)
		}
		state.next[facts.ref] = withUnread(prevCur, facts)
		return nil
	}
	reread := hasPrev && prevCur.Unread != nil && *prevCur.Unread && facts.unreadKnown && facts.unread
	since, stopBefore := "", ""
	if hasPrev {
		if reread {
			stopBefore = readFrom(prevCur)
		} else {
			since = readFrom(prevCur)
		}
	}
	rawMsgs, cut, err := c.listMessages(ctx, facts.id, maxMessagePages, pageSize, since, stopBefore)
	if err != nil {
		var ce *core.ConnectorError
		if errors.As(err, &ce) && ce.Code == core.CodeAuthRequired {
			return err
		}
		state.out.Warnings = append(state.out.Warnings, "gmessages "+facts.id+" : "+err.Error())
		return nil // the cursor of this chat stays where it was; the other chats are still read
	}
	if changed {
		state.out.ReadStates = append(state.out.ReadStates, change)
	}
	read := reader.normalizeMessages(rawMsgs, raw, facts.id)
	if cut && hasPrev {
		// pages that reached the cursor skipped only what was already read
		if gap := cutGap(facts.ref, prevCur.TS, read); gap.To == "" || gap.To > prevCur.TS {
			state.out.Warnings = append(state.out.Warnings, "gmessages "+facts.id+" : older messages were cut after the page limit")
			state.out.Gaps = append(state.out.Gaps, gap)
		}
	}
	retained := filterCollected(read, prevCur, hasPrev, state)
	if hasPrev {
		if ref, ok := lastKnownReadIncomingRef(read, retained); ok {
			readTrue := true
			state.out.ReadStates = append(state.out.ReadStates, core.SourceReadState{
				ChannelRef: facts.ref,
				MessageRef: ref,
				Read:       &readTrue,
			})
		}
	}
	next := advanceCursor(prevCur, hasPrev, facts, read)
	threshold := ""
	if !hasPrev && !state.initial {
		threshold = state.threshold(read)
	}
	// where the margin stops: where the first pass left the chat, or the threshold that filtered a chat found later
	next.Floor = cmp.Or(prevCur.Floor, prevCur.TS, threshold, next.TS)
	next.RereadAt = state.now
	state.next[facts.ref] = next
	if len(retained) > 0 {
		state.out.Messages = append(state.out.Messages, retained...)
		c.addChannel(state, raw, retained)
	}
	return nil
}

// cutGap is the window the page limit left unread: from where the chat was read up to, to the oldest message the pages
// reached. The cursor moves past it, so the ledger keeps it (#766). An unknown bound stays "" for the store to complete.
func cutGap(ref, readUpTo string, read []core.SourceMessage) core.CollectionGap {
	oldest := ""
	for _, msg := range read {
		if msg.ReceivedAt != "" && (oldest == "" || msg.ReceivedAt < oldest) {
			oldest = msg.ReceivedAt
		}
	}
	return core.CollectionGap{Channel: ref, From: readUpTo, To: oldest, Reason: core.GapPageLimit}
}

// lastKnownReadIncomingRef returns the newest already-known incoming message that the phone now marks read, so that
// reading an older message before a newer message arrived on an unread chat still updates lu_source.
func lastKnownReadIncomingRef(read, retained []core.SourceMessage) (string, bool) {
	retainedRefs := make(map[string]bool, len(retained))
	for _, msg := range retained {
		retainedRefs[msg.Ref] = true
	}
	lastRef := ""
	for _, msg := range read {
		if !retainedRefs[msg.Ref] && !msg.FromOwner && msg.Read != nil && *msg.Read {
			lastRef = msg.Ref
		}
	}
	return lastRef, lastRef != ""
}

// withUnread is the cursor with the read state the bridge gave now, when it gave one.
func withUnread(prev chatCursor, facts chatFacts) chatCursor {
	cur := prev.clone()
	if facts.unreadKnown {
		known := facts.unread
		cur.Unread = &known
	}
	return cur
}

func (c *Connector) addChannel(state *collectState, raw map[string]any, retained []core.SourceMessage) {
	channel, ok := c.phones().channel(raw, retained)
	if !ok {
		return
	}
	if owner, hasOwner := c.ownerMember(); hasOwner {
		channel.Members = c.phones().mergeMembers([]core.SourcePerson{owner}, channel.Members)
	}
	if _, exists := state.channels[channel.Ref]; !exists {
		state.channels[channel.Ref] = channel
		state.order = append(state.order, channel.Ref)
	}
}

func readFrom(prev chatCursor) string {
	return wire.ReadFrom(prev.TS, cmp.Or(prev.Floor, prev.TS))
}

// threshold is since when the messages of a chat discovered after the first pass are kept.
func (s *collectState) threshold(read []core.SourceMessage) string {
	if s.unknownThreshold != "" {
		return s.unknownThreshold
	}
	times := make([]string, 0, len(read))
	for _, msg := range read {
		times = append(times, msg.ReceivedAt)
	}
	return wire.UnknownChatThreshold(nil, times)
}

func filterCollected(read []core.SourceMessage, prev chatCursor, hasPrev bool, state *collectState) []core.SourceMessage {
	switch {
	case hasPrev:
		from := readFrom(prev)
		out := make([]core.SourceMessage, 0, len(read))
		for _, msg := range read {
			if !slices.Contains(prev.Seen, msg.Ref) && (from == "" || msg.ReceivedAt >= from) {
				out = append(out, msg)
			}
		}
		return out
	case state.initial:
		return slices.Clone(read)
	}
	threshold := state.threshold(read)
	out := make([]core.SourceMessage, 0, len(read))
	for _, msg := range read {
		if threshold == "" || msg.ReceivedAt >= threshold {
			out = append(out, msg)
		}
	}
	return out
}

// advanceCursor moves a chat cursor over the messages that were read, retained or not.
func advanceCursor(prev chatCursor, hasPrev bool, facts chatFacts, read []core.SourceMessage) chatCursor {
	cur := prev.clone()
	latest := cur.TS
	if facts.lastAt > latest {
		latest = facts.lastAt
	}
	refs := make([]string, 0, len(read))
	for _, msg := range read {
		refs = append(refs, msg.Ref)
		if msg.ReceivedAt > latest {
			latest = msg.ReceivedAt
		}
		if !slices.Contains(cur.Seen, msg.Ref) {
			cur.Seen = append(cur.Seen, msg.Ref)
		}
	}
	cur.TS = latest
	cur.Seen = wire.TrimSeen(cur.Seen, refs, maxSeenPerChat)
	cur = withUnread(cur, facts)
	if facts.lastID != "" {
		cur.LastID = facts.lastID
	} else if !hasPrev {
		cur.LastID = ""
	}
	return cur
}
