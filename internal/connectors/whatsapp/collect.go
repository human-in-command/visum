// The incremental chats pass of the WhatsApp (GOWA) adapter (`collecter` of `assistant/connecteurs/whatsapp/`): per-chat
// cursors, the window kept for a chat discovered after the first pass, and the warning of a chat that failed.

package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type chatCursor struct {
	TS   string   `json:"ts,omitempty"`
	Seen []string `json:"vus,omitempty"` //nolint:misspell // cursor key shared with Python
}

type collectState struct {
	prev             map[string]chatCursor
	next             map[string]chatCursor
	initial          bool
	unknownThreshold string
	channelsByRef    map[string]core.SourceChannel
	channels         []core.SourceChannel
	messages         []core.SourceMessage
	warnings         []string
}

// Collect runs one incremental chats pass across non-ignored GOWA chats.
func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	if request.Scope == core.CollectWithoutTeams || request.Scope == core.CollectNotes {
		return core.Collection{Cursors: cloneCursors(request.Cursors)}, nil
	}
	prev, initial := parseChatCursors(request.Cursors)
	next := copyChatCursorsWithPrefix(prev)
	unknownThreshold := unknownChatThreshold(prev, nil)

	rawChats, err := c.listRawChats(ctx, maxChatPages)
	if err != nil {
		return core.Collection{}, err
	}
	state := collectState{
		prev:             prev,
		next:             next,
		initial:          initial,
		unknownThreshold: unknownThreshold,
		channelsByRef:    map[string]core.SourceChannel{},
	}
	c.collectChats(ctx, rawChats, &state)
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
	}
	if initial {
		out.InitialSections = []string{"chats"}
	}
	return out, nil
}

func (c *Connector) collectChats(ctx context.Context, rawChats []map[string]any, state *collectState) {
	owner, hasOwner := c.settings.ownerMember()
	for _, raw := range rawChats {
		jid := normalizeJID(stringField(firstField(raw, "jid", "chat_jid", "id")))
		if jid == "" || isIgnoredJID(jid) {
			continue
		}
		prevCur, hasPrev := state.prev[jid]
		rawMsgs, err := c.listRawMessages(ctx, jid, maxMessagePages, defaultPageSize, prevCur.TS)
		if err != nil {
			state.warnings = append(state.warnings, "whatsapp "+jid+" : "+err.Error())
			continue
		}
		readMsgs := normalizeMessages(rawMsgs, jid)
		retained := filterCollectedMessages(readMsgs, prevCur, hasPrev, state.initial, state.unknownThreshold)
		updateChatCursor(state.next, jid, prevCur, hasPrev, readMsgs)
		if len(retained) == 0 {
			continue
		}
		state.messages = append(state.messages, retained...)
		channel, ok := parseChannel(raw, retained)
		if !ok {
			continue
		}
		if hasOwner {
			channel.Members = mergeMembers([]core.SourcePerson{owner}, channel.Members)
		}
		if _, exists := state.channelsByRef[channel.Ref]; !exists {
			state.channelsByRef[channel.Ref] = channel
			state.channels = append(state.channels, channel)
		}
	}
}

func parseChatCursors(cursors core.ConnectorCursors) (prev map[string]chatCursor, initial bool) {
	prev = map[string]chatCursor{}
	rawChats, ok := cursors["chats"]
	trimmed := bytes.TrimSpace(rawChats)
	if !ok || len(trimmed) == 0 || string(trimmed) == "null" {
		return prev, true
	}
	var decoded map[string]chatCursor
	if err := json.Unmarshal(trimmed, &decoded); err != nil || decoded == nil {
		return prev, true
	}
	for key, cur := range decoded {
		if jid := normalizeJID(key); jid != "" {
			prev[jid] = chatCursor{TS: cur.TS, Seen: slices.Clone(cur.Seen)}
		}
	}
	return prev, false
}

func copyChatCursorsWithPrefix(prev map[string]chatCursor) map[string]chatCursor {
	next := make(map[string]chatCursor, len(prev))
	for jid, cur := range prev {
		next[RefPrefix+":"+jid] = chatCursor{TS: cur.TS, Seen: slices.Clone(cur.Seen)}
	}
	return next
}

func unknownChatThreshold(prev map[string]chatCursor, readMsgs []core.SourceMessage) string {
	pivot := ""
	delta := time.Hour
	for _, cur := range prev {
		if cur.TS > pivot {
			pivot = cur.TS
		}
	}
	if pivot == "" {
		delta = 24 * time.Hour
		for _, msg := range readMsgs {
			if msg.ReceivedAt > pivot {
				pivot = msg.ReceivedAt
			}
		}
	}
	if pivot == "" {
		return ""
	}
	t, err := core.ParseUTC(pivot)
	if err != nil {
		return ""
	}
	return core.ToUTCISO(t.Add(-delta))
}

func filterCollectedMessages(
	readMsgs []core.SourceMessage, prev chatCursor, hasPrev, initial bool, unknownThreshold string,
) []core.SourceMessage {
	if hasPrev {
		seen := make(map[string]bool, len(prev.Seen))
		for _, ref := range prev.Seen {
			seen[ref] = true
		}
		out := make([]core.SourceMessage, 0, len(readMsgs))
		for _, msg := range readMsgs {
			if !seen[msg.Ref] && (prev.TS == "" || msg.ReceivedAt >= prev.TS) {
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
	for _, msg := range readMsgs {
		if msg.ReceivedAt > latestTS {
			latestTS = msg.ReceivedAt
		}
		if !seenSet[msg.Ref] {
			seenSet[msg.Ref] = true
			seen = append(seen, msg.Ref)
		}
	}
	if len(seen) > maxSeenPerChat {
		seen = seen[len(seen)-maxSeenPerChat:]
	}
	if !hasPrev && latestTS == "" && len(readMsgs) > 0 {
		latestTS = readMsgs[len(readMsgs)-1].ReceivedAt
	}
	next[key] = chatCursor{TS: latestTS, Seen: seen}
}

func cloneCursors(src core.ConnectorCursors) core.ConnectorCursors {
	out := make(core.ConnectorCursors, len(src))
	maps.Copy(out, src)
	return out
}

func buildCollectionCursors(base core.ConnectorCursors, chats map[string]chatCursor) (core.ConnectorCursors, error) {
	cursors := cloneCursors(base)
	encodedChats, err := json.Marshal(chats)
	if err != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode whatsapp cursors"}
	}
	cursors["v"] = json.RawMessage("1")
	cursors["chats"] = encodedChats
	return cursors, nil
}
