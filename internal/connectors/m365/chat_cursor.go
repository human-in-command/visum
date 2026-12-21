// Where the reading of a chat stands (ported from the cursor half of `assistant/connecteurs/m365/analyse.py`): the last
// message seen, and what is left to read under it when a pass was cut. The shape is the one Python stores. Pure.

package m365

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const maxTeamReplyRemainders = 50

// chatGap is what is left to read in a chat: the messages after Since, up to Before included.
type chatGap struct {
	Since  string `json:"depuis"`
	Before string `json:"avant"`
}

// replyRemainder is a pending @odata.nextLink for truncated replies to one team-channel message.
type replyRemainder struct {
	Next  string `json:"next"`
	After string `json:"after,omitempty"`
}

// teamRemainder holds pending @odata.nextLink cursors for a team channel whose messages or replies exceeded the pass cap.
type teamRemainder struct {
	Next    string                    `json:"next,omitempty"`
	After   string                    `json:"after,omitempty"`
	Replies map[string]replyRemainder `json:"replies,omitempty"`
}

func (r *teamRemainder) empty() bool {
	return r == nil || (r.Next == "" && len(r.Replies) == 0)
}

func (r *teamRemainder) clone() *teamRemainder {
	if r.empty() {
		return nil
	}
	out := &teamRemainder{Next: r.Next, After: r.After}
	if len(r.Replies) > 0 {
		out.Replies = maps.Clone(r.Replies)
	}
	return out
}

func (r *teamRemainder) normalized() *teamRemainder {
	if r.empty() {
		return nil
	}
	out := &teamRemainder{Next: r.Next, After: r.After}
	if out.Next == "" {
		out.After = ""
	}
	if len(r.Replies) > 0 {
		out.Replies = maps.Clone(r.Replies)
		boundReplyRemainders(out.Replies, maxTeamReplyRemainders)
	}
	return out
}

func (r *teamRemainder) setReply(messageID string, rem replyRemainder) {
	if messageID == "" || rem.Next == "" {
		delete(r.Replies, messageID)
		return
	}
	if r.Replies == nil {
		r.Replies = map[string]replyRemainder{}
	}
	r.Replies[messageID] = rem
	boundReplyRemainders(r.Replies, maxTeamReplyRemainders)
}

func boundReplyRemainders(replies map[string]replyRemainder, limit int) {
	if len(replies) <= limit {
		return
	}
	ids := slices.Collect(maps.Keys(replies))
	slices.SortFunc(ids, func(a, b string) int {
		if ordered := instant(replies[a].After).Compare(instant(replies[b].After)); ordered != 0 {
			return ordered
		}
		return strings.Compare(a, b)
	})
	for _, id := range ids[:len(ids)-limit] {
		delete(replies, id)
	}
}

// chatCursor is the last message seen of a chat or of a team channel, as Graph wrote its instant. It is stored as
// `[instant, id]`, with the gap third when there is one, and an optional team remainder fourth.
type chatCursor struct {
	at, id    string
	gap       *chatGap
	remainder *teamRemainder
}

// MarshalJSON writes the cursor as Python does, keeping optional gap and remainder slots backwards-compatible.
func (c chatCursor) MarshalJSON() ([]byte, error) {
	fields := []any{optional(c.at), optional(c.id)}
	rem := c.remainder.normalized()
	switch {
	case rem != nil:
		fields = append(fields, c.gap, rem)
	case c.gap != nil:
		fields = append(fields, c.gap)
	}
	return json.Marshal(fields)
}

// UnmarshalJSON reads the cursor. The id, gap, and remainder may be null or omitted.
func (c *chatCursor) UnmarshalJSON(data []byte) error {
	var fields []json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if len(fields) < 2 {
		return errors.New("not the cursor of a chat")
	}
	var read chatCursor
	if err := errors.Join(json.Unmarshal(fields[0], &read.at), json.Unmarshal(fields[1], &read.id)); err != nil {
		return err
	}
	if len(fields) > 2 {
		if err := json.Unmarshal(fields[2], &read.gap); err != nil {
			return err
		}
	}
	if len(fields) > 3 {
		if err := json.Unmarshal(fields[3], &read.remainder); err != nil {
			return err
		}
		read.remainder = read.remainder.normalized()
	}
	*c = read
	return nil
}

// next is the cursor after a read down to the last message. cut is the instant of the oldest message read when it stopped
// before the cursor: everything under it is then left, a previous gap included.
func (c chatCursor) next(at, id, cut string) chatCursor {
	moved := chatCursor{at: at, id: id, gap: c.gap}
	if cut != "" {
		moved.gap = &chatGap{Since: c.at, Before: cut}
		if c.gap != nil {
			moved.gap.Since = c.gap.Since
		}
	}
	return moved
}

// after is what is left of a gap once these messages were read, nil when nothing is. Each read goes down by at least a
// millisecond, the precision of Teams: a gap always ends.
func (g chatGap) after(read []graphChatMessage, complete bool) *chatGap {
	if complete {
		return nil
	}
	oldest := ""
	for _, message := range read {
		if message.CreatedAt != "" && (oldest == "" || instant(message.CreatedAt).Before(instant(oldest))) {
			oldest = message.CreatedAt
		}
	}
	if oldest == "" {
		return &g
	}
	if !instant(oldest).Before(instant(g.Before)) {
		oldest = shiftMilliseconds(g.Before, -1)
	}
	return &chatGap{Since: g.Since, Before: oldest}
}

func shiftMilliseconds(at string, count int) string {
	return instant(at).Add(time.Duration(count) * time.Millisecond).Format("2006-01-02T15:04:05.000Z")
}

func olderBound(current, prev string) string {
	if current == "" || prev == "" {
		return ""
	}
	if instant(prev).Before(instant(current)) {
		return prev
	}
	return current
}

// startOfUnknownChat is from when a chat never seen is read: an hour before the last message seen in any chat. What is
// older is history, that was there at the previous pass.
func startOfUnknownChat(known *orderedMap[chatCursor], lastMessageAt, now string) string {
	newest := ""
	for _, one := range known.values {
		newest = latest(newest, one.at)
	}
	if newest == "" {
		return daysBefore(1, lastMessageAt, now)
	}
	return core.ToUTCISO(instant(newest).Add(-time.Hour))
}
