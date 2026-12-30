// Never closes a to-read message: the owner closes old unread groups in bulk at a weekly review (visum#29).

package core

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	ReadingGroupsMax    = 5
	ReadingOldShown     = 2
	ReadingSeenReason   = "seen_per_owner"
	ReadingHistoryField = "lecture"
)

type ReadingMessage struct {
	ID             int64
	ConversationID *int64
	ReceivedAt     string
	AuthorName     string
	AuthorPersonID *int64
	ChannelType    string
}

type ReadingPair struct {
	Message ReadingMessage
	State   string
}

type ReadingChannel struct {
	Title       *string
	Type        string
	ExternalRef string
}

type ReadingSource struct {
	IsTeam  bool
	Team    string
	Senders []string
}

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

// Both absent counts as the same.
func sameConversation(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// 0 for an absent one.
func conversationKey(id *int64) int64 {
	if id == nil {
		return 0
	}
	return *id
}

type readingBucket struct {
	key  *int64
	msgs []ReadingMessage
}

func GroupReading(pairs []ReadingPair, channels map[int64]ReadingChannel, known map[int64]bool) []ReadingGroup {
	buckets := bucketReadingPairs(pairs)
	groups := make([]ReadingGroup, 0, len(buckets))
	for _, b := range buckets {
		groups = append(groups, buildReadingGroup(b, channels, known))
	}
	sortReadingGroups(groups)
	return groups
}

func bucketReadingPairs(pairs []ReadingPair) []readingBucket {
	buckets := []readingBucket{}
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
			buckets = append(buckets, readingBucket{key: pair.Message.ConversationID})
			found = len(buckets) - 1
		}
		buckets[found].msgs = append(buckets[found].msgs, pair.Message)
	}
	return buckets
}

func buildReadingGroup(b readingBucket, channels map[int64]ReadingChannel, known map[int64]bool) ReadingGroup {
	var channel ReadingChannel
	if b.key != nil {
		channel = channels[*b.key]
	}
	ctype := channel.Type
	if ctype == "" {
		ctype = b.msgs[0].ChannelType
	}
	ids, lastPtr, isKnown := readingGroupMetrics(b.msgs, known)
	return ReadingGroup{
		ConversationID: b.key, Title: channel.Title, ChannelType: ctype,
		Source: readingGroupSource(ctype, channel, b.msgs),
		IDs:    ids, Messages: len(b.msgs), Known: isKnown, LastReceived: lastPtr,
	}
}

func readingGroupSource(ctype string, channel ReadingChannel, msgs []ReadingMessage) ReadingSource {
	if ctype == "canal_equipe" && strings.Contains(channel.ExternalRef, "/") { //nolint:misspell // stored channel type, shared with Python
		return ReadingSource{IsTeam: true, Team: strings.SplitN(channel.ExternalRef, "/", 2)[0]}
	}
	ordered := append([]ReadingMessage(nil), msgs...)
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
	return ReadingSource{Senders: names}
}

func readingGroupMetrics(msgs []ReadingMessage, known map[int64]bool) ([]int64, *string, bool) {
	ids := make([]int64, len(msgs))
	last := ""
	isKnown := false
	for i, m := range msgs {
		ids[i] = m.ID
		if m.ReceivedAt > last {
			last = m.ReceivedAt
		}
		if m.AuthorPersonID != nil && known[*m.AuthorPersonID] {
			isKnown = true
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if last == "" {
		return ids, nil, isKnown
	}
	return ids, &last, isKnown
}

func sortReadingGroups(groups []ReadingGroup) {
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
}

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

type ReadingHistoryRow struct {
	ID     *int64
	LineID *int64
	At     string
	After  string
}

// Keyed by conversation id; 0 for an absent one.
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

type ReadingCount struct {
	Groups   int
	Messages int
}

type ReadingSummary struct {
	Groups    []ReadingGroup
	Remaining ReadingCount
	Old       []ReadingGroup
	OldCount  ReadingCount
}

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

func ReadingShownIDs(summary ReadingSummary) []int64 {
	ids := []int64{}
	for _, g := range summary.Groups {
		ids = append(ids, g.IDs...)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (t *ScheduleTable) IsWeeklyReview(point string, now time.Time, loc *time.Location) bool {
	for _, scope := range t.Scopes() {
		if IsWeeklyMoment("weekly_review", point, now, loc, scope.Schedule) {
			return true
		}
	}
	return false
}

func (t *ScheduleTable) NextWeeklyReviewDate(now time.Time, loc *time.Location) string {
	return t.NextWeeklyDate("weekly_review", now, loc)
}

func SuggestMute(old []ReadingGroup, seenDays map[int64]int) []int64 {
	out := []int64{}
	for _, g := range old {
		if g.ConversationID != nil && seenDays[*g.ConversationID] >= 2 {
			out = append(out, *g.ConversationID)
		}
	}
	return out
}
