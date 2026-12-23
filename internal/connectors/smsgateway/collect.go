// The incremental inbox pass (`collecter` of `assistant/connecteurs/sms_gateway/connecteur.py`): the health read first
// (collect_health.go), then bounded `GET /inbox` pages with a `from` cursor and per-channel timestamps. On any read
// failure (including an unreadable 200 answer), the pass fails with an error so cursors stay untouched. An inbox cut
// at the page bound is a gap.

package smsgateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// Collect runs one inbox pass (`GET /inbox`) and updates per-channel and `depuis` cursors.
func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	if request.Scope == core.CollectWithoutTeams || request.Scope == core.CollectNotes {
		return core.Collection{Cursors: wire.CloneCursors(request.Cursors)}, nil
	}
	healthWarning, err := c.passHealth(ctx)
	if err != nil {
		return core.Collection{}, err
	}
	prevChats, hasChats := parseChatStamps(request.Cursors)
	// the floor lives in the chats map: of the SMS cursors, only that section is saved
	floor := prevChats[core.CursorFloorKey]
	delete(prevChats, core.CursorFloorKey)
	since := max(
		parseStringCursor(request.Cursors["depuis"]),
		parseStringCursor(request.Cursors["sms_depuis"]),
		maxStamp(prevChats),
	)
	initial := !hasChats && since == ""
	bound := 0
	if initial {
		bound = defaultInitialLimit
		if request.MailLimit > 0 {
			bound = min(max(request.MailLimit, 1), maxInitialLimit)
		}
	}
	floor = cmp.Or(floor, since)
	rawMsgs, cut, err := c.listLate(ctx, since, floor, bound)
	if err != nil {
		return core.Collection{}, err
	}
	messages := normalizeMessages(rawMsgs, c.settings.defaultCountryCode)
	channelsByRef := make(map[string]core.SourceChannel, len(messages))
	var order []string
	nextChats := make(map[string]string, len(prevChats))
	maps.Copy(nextChats, prevChats)
	for _, msg := range messages {
		if _, exists := channelsByRef[msg.ChannelRef]; !exists {
			order = append(order, msg.ChannelRef)
		}
		// the newest message names the channel: an older one read again must not bring a former name back
		channelsByRef[msg.ChannelRef] = channelFromMessage(msg)
		if msg.ReceivedAt > nextChats[msg.ChannelRef] {
			nextChats[msg.ChannelRef] = msg.ReceivedAt
		}
	}
	channels := make([]core.SourceChannel, 0, len(order))
	for _, ref := range order {
		channels = append(channels, channelsByRef[ref])
	}
	newest := max(maxStamp(nextChats), since)
	if floor = cmp.Or(floor, newest); floor != "" {
		nextChats[core.CursorFloorKey] = floor
	}
	cursors, err := buildCursors(request.Cursors, nextChats, newest)
	if err != nil {
		return core.Collection{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode sms_gateway cursors"}
	}
	out := core.Collection{
		Channels:  channels,
		Messages:  messages,
		Cursors:   cursors,
		FirstPass: initial,
	}
	if healthWarning != "" {
		out.Warnings = []string{healthWarning}
	}
	for _, item := range unreadableMessages(rawMsgs) {
		out.Warnings = append(out.Warnings, c.tr.T("msg.sms_gateway.message_unreadable",
			core.StringParam("champ", item.Field), core.StringParam("ref", item.Ref))) //nolint:misspell // catalogue parameter
		out.Gaps = append(out.Gaps, item.Gap)
	}
	// the first pass only marks where the inbox stands: the past it does not reach is not missed
	if cut && !initial {
		c.noteCut(&out, since, rawMsgs)
	}
	if initial {
		out.InitialSections = []string{"chats"}
	}
	return out, nil
}

// listLate reads the inbox from the margin before since. A gateway answering oldest first that fills every page inside
// the margin would never get past it: the inbox is then read from since.
func (c *Connector) listLate(ctx context.Context, since, floor string, bound int) ([]map[string]any, bool, error) {
	from := wire.ReadFrom(since, floor)
	rawMsgs, cut, err := c.listInbox(ctx, from, bound, maxPages)
	if err != nil || !cut || from == since {
		return rawMsgs, cut, err
	}
	answered := c.instants(rawMsgs)
	if len(answered) == 0 || answered[0] >= answered[len(answered)-1] {
		return rawMsgs, cut, nil
	}
	return c.listInbox(ctx, since, bound, maxPages)
}

// instants are when the messages were received, in the order the gateway answered them.
func (c *Connector) instants(rawMsgs []map[string]any) []string {
	answered := make([]string, 0, len(rawMsgs))
	for _, raw := range rawMsgs {
		if msg, ok := parseMessage(raw, c.settings.defaultCountryCode); ok {
			answered = append(answered, msg.ReceivedAt)
		}
	}
	return answered
}

// noteCut tells an inbox whose pages were all full: its gap, when messages since the cursor are skipped.
func (c *Connector) noteCut(out *core.Collection, since string, rawMsgs []map[string]any) {
	gap, warning := wire.PageCut(inboxChannel, since, since, c.instants(rawMsgs))
	if gap != nil {
		out.Gaps = append(out.Gaps, *gap)
	}
	if warning != "" {
		out.Warnings = append(out.Warnings, "sms_gateway "+inboxChannel+" : "+warning)
	}
}

func parseStringCursor(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func parseChatStamps(cursors core.ConnectorCursors) (prev map[string]string, hasChats bool) {
	prev = map[string]string{}
	trimmed := bytes.TrimSpace(cursors["chats"])
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return prev, false
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil || rawMap == nil {
		return prev, false
	}
	for key, rawVal := range rawMap {
		ref := strings.TrimSpace(key)
		if ref == "" {
			continue
		}
		var ts string
		if err := json.Unmarshal(bytes.TrimSpace(rawVal), &ts); err != nil {
			continue
		}
		if ts = strings.TrimSpace(ts); ts != "" {
			prev[ref] = ts
		}
	}
	return prev, true
}

func maxStamp(stamps map[string]string) string {
	best := ""
	for _, ts := range stamps {
		if ts > best {
			best = ts
		}
	}
	return best
}

func buildCursors(base core.ConnectorCursors, chats map[string]string, since string) (core.ConnectorCursors, error) {
	cursors, err := wire.SetChatCursors(base, chats)
	if err != nil {
		return nil, err
	}
	if since != "" {
		encoded, err := json.Marshal(since)
		if err != nil {
			return nil, err
		}
		cursors["depuis"] = encoded
	}
	return cursors, nil
}
