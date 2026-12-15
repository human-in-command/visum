// Reading summary of `to read` (ported from `assistant/noyau/lecture.py`, visum#29), pure: the code
// groups, caps, counts and dates; it never closes a to-read message. A group shown at ReadingOldShown
// checkpoints without a signal is old unread; a weekly review checkpoint is the moment the owner may
// close those in bulk. The schedule side reuses the checkpoint table of checkpoints.go.

package core

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The reading summary constants (`GROUPES_MAX`, `MONTRES_ANCIEN`, `RAISON_VU`, `CHAMP_LECTURE`).
const (
	ReadingGroupsMax    = 5
	ReadingOldShown     = 2
	ReadingSeenReason   = "seen_per_owner"
	ReadingHistoryField = "lecture"
)

// ReadingMessage is one message of the shared list as the grouping reads it.
type ReadingMessage struct {
	ID             int64
	ConversationID *int64
	ReceivedAt     string
	AuthorName     string
	AuthorPersonID *int64
	ChannelType    string
}

// ReadingPair is a message with its derived processing state.
type ReadingPair struct {
	Message ReadingMessage
	State   string
}

// ReadingChannel is the channel row a group reads its title, type and team from.
type ReadingChannel struct {
	Title       *string
	Type        string
	ExternalRef string
}

// ReadingSource is where a group comes from: a team, or its senders.
type ReadingSource struct {
	IsTeam  bool
	Team    string
	Senders []string
}

// ReadingGroup is one conversation of the to-read messages.
type ReadingGroup struct {
	ConversationID *int64
	Title          *string
	ChannelType    string
	Source         ReadingSource
	IDs            []int64
	Messages       int
	Known          bool
	LastReceived   *string
	Shown          int
}

// sameConversation reports whether two conversation ids are the same (both absent counts as same).
func sameConversation(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// conversationKey is the map key of a conversation id (0 for an absent one).
func conversationKey(id *int64) int64 {
	if id == nil {
		return 0
	}
	return *id
}

// GroupReading groups the to-read messages, one group per conversation, with its source. Order: a
// known sender first, then the most recent.
func GroupReading(pairs []ReadingPair, channels map[int64]ReadingChannel, known map[int64]bool) []ReadingGroup {
	type bucket struct {
		key  *int64
		msgs []ReadingMessage
	}
	buckets := []bucket{}
	for _, pair := range pairs {
		if pair.State != StateToRead {
			continue
		}
		found := -1
		for i := range buckets {
			if sameConversation(buckets[i].key, pair.Message.ConversationID) {
				found = i
			}
		}
		if found < 0 {
			buckets = append(buckets, bucket{key: pair.Message.ConversationID})
			found = len(buckets) - 1
		}
		buckets[found].msgs = append(buckets[found].msgs, pair.Message)
	}
	groups := []ReadingGroup{}
	for _, b := range buckets {
		var channel ReadingChannel
		if b.key != nil {
			channel = channels[*b.key]
		}
		ctype := channel.Type
		if ctype == "" {
			ctype = b.msgs[0].ChannelType
		}
		var source ReadingSource
		if ctype == "canal_equipe" && strings.Contains(channel.ExternalRef, "/") { //nolint:misspell // stored channel type, shared with Python
			source = ReadingSource{IsTeam: true, Team: strings.SplitN(channel.ExternalRef, "/", 2)[0]}
		} else {
			ordered := append([]ReadingMessage(nil), b.msgs...)
			sort.SliceStable(ordered, func(i, j int) bool {
				if ordered[i].ReceivedAt != ordered[j].ReceivedAt {
					return ordered[i].ReceivedAt < ordered[j].ReceivedAt
				}
				return ordered[i].ID < ordered[j].ID
			})
			names := []string{}
			for _, m := range ordered {
				if m.AuthorName != "" && !containsString(names, m.AuthorName) {
					names = append(names, m.AuthorName)
				}
			}
			if len(names) > 3 {
				names = names[:3]
			}
			source = ReadingSource{Senders: names}
		}
		ids := make([]int64, len(b.msgs))
		last := ""
		isKnown := false
		for i, m := range b.msgs {
			ids[i] = m.ID
			if m.ReceivedAt > last {
				last = m.ReceivedAt
			}
			if m.AuthorPersonID != nil && known[*m.AuthorPersonID] {
				isKnown = true
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		var lastPtr *string
		if last != "" {
			lastPtr = &last
		}
		groups = append(groups, ReadingGroup{
			ConversationID: b.key, Title: channel.Title, ChannelType: ctype, Source: source,
			IDs: ids, Messages: len(b.msgs), Known: isKnown, LastReceived: lastPtr,
		})
	}
	sort.SliceStable(groups, func(i, j int) bool {
		li, lj := "", ""
		if groups[i].LastReceived != nil {
			li = *groups[i].LastReceived
		}
		if groups[j].LastReceived != nil {
			lj = *groups[j].LastReceived
		}
		if li != lj {
			return li > lj
		}
		return conversationKey(groups[i].ConversationID) > conversationKey(groups[j].ConversationID)
	})
	sort.SliceStable(groups, func(i, j int) bool {
		return groups[i].Known && !groups[j].Known
	})
	return groups
}

// ReadingShownValue is the value of a history row: a JSON array of the sorted, deduplicated ids.
func ReadingShownValue(ids []int64) string {
	seen := map[int64]bool{}
	uniq := []int64{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	sort.Slice(uniq, func(i, j int) bool { return uniq[i] < uniq[j] })
	parts := make([]string, len(uniq))
	for i, id := range uniq {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// ReadingHistoryRow is one history row whose value lists the ids a checkpoint showed.
type ReadingHistoryRow struct {
	ID     *int64
	LineID *int64
	At     string
	After  string
}

// ReadingShownCounts answers "shown at N checkpoints" per conversation: a message counts the
// distinct checkpoints that showed it; a group counts its least shown message, so a new message
// makes it fresh again. Keyed by conversation id (0 for an absent one).
func ReadingShownCounts(rows []ReadingHistoryRow, groups []ReadingGroup) map[int64]int {
	byMessage := map[int64]map[string]bool{}
	for _, row := range rows {
		var ids []int64
		if err := json.Unmarshal([]byte(row.After), &ids); err != nil {
			continue
		}
		key := ""
		if row.ID != nil && *row.ID != 0 {
			key = fmt.Sprintf("id:%d", *row.ID)
		} else {
			lineID := int64(0)
			if row.LineID != nil {
				lineID = *row.LineID
			}
			key = fmt.Sprintf("row:%d|%s", lineID, row.At)
		}
		for _, id := range ids {
			set := byMessage[id]
			if set == nil {
				set = map[string]bool{}
				byMessage[id] = set
			}
			set[key] = true
		}
	}
	out := map[int64]int{}
	for _, g := range groups {
		best := 0
		for i, id := range g.IDs {
			n := len(byMessage[id])
			if i == 0 || n < best {
				best = n
			}
		}
		out[conversationKey(g.ConversationID)] = best
	}
	return out
}

// ReadingCount is a groups/messages tally of a reading summary part.
type ReadingCount struct {
	Groups   int
	Messages int
}

// ReadingSummary is the reading summary of a checkpoint: the fresh groups shown (at most the cap),
// the rest not shown, and the old unread groups.
type ReadingSummary struct {
	Groups    []ReadingGroup
	Remaining ReadingCount
	Old       []ReadingGroup
	OldCount  ReadingCount
}

// SummarizeReading splits groups into fresh and old unread, caps the fresh ones shown, and tallies
// the rest. Each group gains its shown count.
func SummarizeReading(groups []ReadingGroup, shown map[int64]int, maximum int) ReadingSummary {
	if maximum < 0 {
		maximum = 0
	}
	fresh := []ReadingGroup{}
	old := []ReadingGroup{}
	for _, g := range groups {
		g.Shown = shown[conversationKey(g.ConversationID)]
		if g.Shown >= ReadingOldShown {
			old = append(old, g)
		} else {
			fresh = append(fresh, g)
		}
	}
	shownHere := fresh
	rest := []ReadingGroup{}
	if len(fresh) > maximum {
		shownHere = fresh[:maximum]
		rest = fresh[maximum:]
	}
	count := func(list []ReadingGroup) ReadingCount {
		c := ReadingCount{Groups: len(list)}
		for _, g := range list {
			c.Messages += g.Messages
		}
		return c
	}
	return ReadingSummary{Groups: shownHere, Remaining: count(rest), Old: old, OldCount: count(old)}
}

// ReadingShownIDs lists the ids of the to-read messages a checkpoint shows: those of its fresh groups.
func ReadingShownIDs(summary ReadingSummary) []int64 {
	ids := []int64{}
	for _, g := range summary.Groups {
		ids = append(ids, g.IDs...)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// IsWeeklyReview reports whether a checkpoint is the weekly review in any scope.
func (t *ScheduleTable) IsWeeklyReview(point string, now time.Time, loc *time.Location) bool {
	for _, scope := range t.Scopes() {
		if IsWeeklyMoment("weekly_review", point, now, loc, scope.Schedule) {
			return true
		}
	}
	return false
}

// NextWeeklyReviewDate is the local date of the next weekly review, today included.
func (t *ScheduleTable) NextWeeklyReviewDate(now time.Time, loc *time.Location) string {
	return t.NextWeeklyDate("weekly_review", now, loc)
}

// SuggestMute lists the conversations to suggest moving from watch to mute: old unread now, and
// closed seen at two earlier weekly reviews (seenDays counts distinct days per conversation).
func SuggestMute(old []ReadingGroup, seenDays map[int64]int) []int64 {
	out := []int64{}
	for _, g := range old {
		if g.ConversationID != nil && seenDays[*g.ConversationID] >= 2 {
			out = append(out, *g.ConversationID)
		}
	}
	return out
}
