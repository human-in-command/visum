// Incremental chat collection via listConvos/getMessages and getLog cursor for Bluesky.
package bluesky

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	listConvosNSID    = "chat.bsky.convo.listConvos"
	getConvoNSID      = "chat.bsky.convo.getConvo"
	getMessagesNSID   = "chat.bsky.convo.getMessages"
	getLogNSID        = "chat.bsky.convo.getLog"
	defaultPageLimit  = 50
	maxListConvoPages = 5
	maxLogPages       = 10
	maxSeenMessages   = 200
)

type chatCursor struct {
	LogCursor string   `json:"log_cursor,omitempty"`
	Seen      []string `json:"seen,omitempty"`
}

type listConvosResponse struct {
	Convos []atConvo `json:"convos"`
	Cursor string    `json:"cursor"`
}

type getMessagesResponse struct {
	Messages        []atMessageView `json:"messages"`
	RelatedProfiles []atProfile     `json:"relatedProfiles"`
	Cursor          string          `json:"cursor"`
}

type getLogResponse struct {
	Logs   []atLogEntry `json:"logs"`
	Cursor string       `json:"cursor"`
}

type collectState struct {
	ownerDID      string
	seen          []string
	seenSet       map[string]bool
	readRefs      []string
	channelsByRef map[string]core.SourceChannel
	channels      []core.SourceChannel
	messages      []core.SourceMessage
	warnings      []string
	maxRev        string
}

func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	if request.Scope == core.CollectWithoutTeams || request.Scope == core.CollectNotes {
		return core.Collection{Cursors: wire.CloneCursors(request.Cursors)}, nil
	}
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return core.Collection{}, err
	}
	prev := parseChatCursor(request.Cursors)
	state := newCollectState(sess.did, prev.Seen)

	var nextCursor string
	firstPass := prev.LogCursor == ""
	if firstPass {
		nextCursor, err = c.collectFirstPass(ctx, state)
	} else {
		nextCursor, err = c.collectIncremental(ctx, prev.LogCursor, state)
	}
	if err != nil {
		return core.Collection{}, err
	}

	slices.SortStableFunc(state.messages, func(a, b core.SourceMessage) int {
		return strings.Compare(a.ReceivedAt, b.ReceivedAt)
	})
	ensureMessageChannels(state)
	cursors, err := encodeChatCursor(request.Cursors, chatCursor{
		LogCursor: nextCursor,
		Seen:      wire.TrimSeen(state.seen, state.readRefs, maxSeenMessages),
	})
	if err != nil {
		return core.Collection{}, err
	}

	out := core.Collection{
		Channels:  state.channels,
		Messages:  state.messages,
		Cursors:   cursors,
		Warnings:  state.warnings,
		FirstPass: firstPass,
	}
	if firstPass {
		out.InitialSections = []string{"chats"}
	}
	return out, nil
}

func newCollectState(ownerDID string, prevSeen []string) *collectState {
	seen := slices.Clone(prevSeen)
	seenSet := make(map[string]bool, len(seen))
	for _, ref := range seen {
		seenSet[ref] = true
	}
	return &collectState{
		ownerDID:      ownerDID,
		seen:          seen,
		seenSet:       seenSet,
		channelsByRef: map[string]core.SourceChannel{},
	}
}

func (c *Connector) collectFirstPass(ctx context.Context, state *collectState) (string, error) {
	logResp, logErr := c.fetchLog(ctx, "")
	if logErr != nil && isGlobalCollectError(ctx, logErr) {
		return "", logErr
	}
	if err := c.scanConvos(ctx, state); err != nil {
		return "", err
	}
	if logErr != nil {
		if state.maxRev == "" {
			return "", logErr
		}
		state.warnings = append(state.warnings, "bluesky getLog: "+logErr.Error())
		return state.maxRev, nil
	}
	if cur := strings.TrimSpace(logResp.Cursor); cur != "" {
		return cur, nil
	}
	return state.maxRev, nil
}

func (c *Connector) scanConvos(ctx context.Context, state *collectState) error {
	convos, _, err := c.listConvos(ctx, maxListConvoPages)
	if err != nil {
		return err
	}
	activeCount := 0
	var lastErr error
	for _, convo := range convos {
		id := strings.TrimSpace(convo.ID)
		if !isValidID(id) {
			continue
		}
		activeCount++
		state.recordRev(convo.Rev)
		resp, err := c.fetchMessages(ctx, id, defaultPageLimit, "")
		if err != nil {
			if isGlobalCollectError(ctx, err) {
				return err
			}
			lastErr = err
			state.warnings = append(state.warnings, "bluesky "+id+": "+err.Error())
			continue
		}
		c.cacheProfiles(resp.RelatedProfiles)
		added := state.addMessages(resp.Messages, id, c.cachedProfile)
		if added > 0 {
			if ch, ok := parseConvo(convo, state.ownerDID); ok {
				state.addChannel(ch)
			}
		}
	}
	if activeCount > 0 && len(state.warnings) == activeCount && lastErr != nil {
		return lastErr
	}
	return nil
}

func (c *Connector) collectIncremental(ctx context.Context, startCursor string, state *collectState) (string, error) {
	cur := startCursor
	for range maxLogPages {
		resp, err := c.fetchLog(ctx, cur)
		if err != nil {
			return "", err
		}
		if err := c.processLogEntries(ctx, resp.Logs, state); err != nil {
			return "", err
		}
		next := strings.TrimSpace(resp.Cursor)
		if next == "" {
			next = state.maxRev
		}
		if next != "" {
			cur = next
		}
		if len(resp.Logs) == 0 || strings.TrimSpace(resp.Cursor) == "" || strings.TrimSpace(resp.Cursor) == startCursor {
			break
		}
		startCursor = strings.TrimSpace(resp.Cursor)
	}
	return cur, nil
}

func (c *Connector) processLogEntries(ctx context.Context, entries []atLogEntry, state *collectState) error {
	for _, entry := range entries {
		state.recordRev(entry.Rev)
		c.cacheProfiles(entry.RelatedProfiles)
		if strings.TrimSpace(entry.Type) != logCreateMessageType || entry.Message == nil {
			continue
		}
		convoID := strings.TrimSpace(entry.ConvoID)
		if !isValidID(convoID) {
			continue
		}
		msgID := strings.TrimSpace(entry.Message.ID)
		if !isValidID(msgID) || state.seenSet[messageRef(convoID, msgID)] {
			continue
		}
		if err := c.ensureConvoChannel(ctx, convoID, state); err != nil {
			return err
		}
		state.addMessages([]atMessageView{*entry.Message}, convoID, c.cachedProfile)
	}
	return nil
}

func (c *Connector) ensureConvoChannel(ctx context.Context, convoID string, state *collectState) error {
	ref := chatRef(convoID)
	if _, exists := state.channelsByRef[ref]; exists {
		return nil
	}
	if convo, ok := c.cachedConvo(convoID); ok {
		if ch, valid := parseConvo(convo, state.ownerDID); valid {
			state.addChannel(ch)
			return nil
		}
	}
	convo, err := c.fetchConvo(ctx, convoID)
	if err != nil {
		if isGlobalCollectError(ctx, err) {
			return err
		}
		state.warnings = append(state.warnings, "bluesky "+convoID+": "+err.Error())
		state.addChannel(core.SourceChannel{
			Ref:  ref,
			Type: core.ChannelTypeChat1a1,
		})
		return nil
	}
	if ch, valid := parseConvo(convo, state.ownerDID); valid {
		state.addChannel(ch)
	}
	return nil
}

func (s *collectState) addMessages(raw []atMessageView, convoID string, lookup func(string) (atProfile, bool)) int {
	added := 0
	for _, item := range chronological(raw) {
		s.recordRev(item.Rev)
		msg, ok := parseMessage(item, convoID, s.ownerDID, lookup)
		if !ok {
			continue
		}
		s.readRefs = append(s.readRefs, msg.Ref)
		if s.seenSet[msg.Ref] {
			continue
		}
		s.seenSet[msg.Ref] = true
		s.seen = append(s.seen, msg.Ref)
		s.messages = append(s.messages, msg)
		added++
	}
	return added
}

func (s *collectState) addChannel(ch core.SourceChannel) {
	if _, exists := s.channelsByRef[ch.Ref]; exists {
		return
	}
	s.channelsByRef[ch.Ref] = ch
	s.channels = append(s.channels, ch)
}

func (s *collectState) recordRev(rev string) {
	trimmed := strings.TrimSpace(rev)
	if trimmed > s.maxRev {
		s.maxRev = trimmed
	}
}

func ensureMessageChannels(state *collectState) {
	for _, msg := range state.messages {
		if _, exists := state.channelsByRef[msg.ChannelRef]; !exists {
			state.addChannel(core.SourceChannel{
				Ref:  msg.ChannelRef,
				Type: core.ChannelTypeChat1a1,
			})
		}
	}
}

func (c *Connector) listConvos(ctx context.Context, maxPages int) ([]atConvo, bool, error) {
	var all []atConvo
	cursor := ""
	truncated := false
	for page := range maxPages {
		params := url.Values{"limit": {strconv.Itoa(defaultPageLimit)}}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		var resp listConvosResponse
		if err := c.chatGetJSON(ctx, listConvosNSID, params, &resp); err != nil {
			return nil, false, err
		}
		c.cacheConvos(resp.Convos)
		for _, cv := range resp.Convos {
			c.cacheProfiles(cv.Members)
		}
		all = append(all, resp.Convos...)
		next := strings.TrimSpace(resp.Cursor)
		if next == "" || next == cursor || len(resp.Convos) == 0 {
			break
		}
		if page == maxPages-1 {
			truncated = true
			break
		}
		cursor = next
	}
	return all, truncated, nil
}

func (c *Connector) fetchConvo(ctx context.Context, convoID string) (atConvo, error) {
	params := url.Values{"convoId": {convoID}}
	var resp struct {
		Convo atConvo `json:"convo"`
	}
	if err := c.chatGetJSON(ctx, getConvoNSID, params, &resp); err != nil {
		return atConvo{}, err
	}
	c.cacheConvos([]atConvo{resp.Convo})
	c.cacheProfiles(resp.Convo.Members)
	return resp.Convo, nil
}

func (c *Connector) fetchMessages(ctx context.Context, convoID string, limit int, cursor string) (getMessagesResponse, error) {
	params := url.Values{
		"convoId": {convoID},
		"limit":   {strconv.Itoa(limit)},
	}
	if cursor != "" {
		params.Set("cursor", cursor)
	}
	var resp getMessagesResponse
	err := c.chatGetJSON(ctx, getMessagesNSID, params, &resp)
	return resp, err
}

func (c *Connector) fetchLog(ctx context.Context, cursor string) (getLogResponse, error) {
	var params url.Values
	if cursor != "" {
		params = url.Values{"cursor": {cursor}}
	}
	var resp getLogResponse
	err := c.chatGetJSON(ctx, getLogNSID, params, &resp)
	return resp, err
}

func parseChatCursor(cursors core.ConnectorCursors) chatCursor {
	if len(cursors) == 0 {
		return chatCursor{}
	}
	raw := bytes.TrimSpace(cursors["chats"])
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		return chatCursor{}
	}
	var cur chatCursor
	if json.Unmarshal(raw, &cur) != nil {
		return chatCursor{}
	}
	return cur
}

func encodeChatCursor(base core.ConnectorCursors, cur chatCursor) (core.ConnectorCursors, error) {
	out := wire.CloneCursors(base)
	if out == nil {
		out = core.ConnectorCursors{}
	}
	encoded, err := json.Marshal(cur)
	if err != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode bluesky cursor"}
	}
	out["chats"] = json.RawMessage(encoded)
	return out, nil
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
