package gmessages

import (
	"encoding/json"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	fullListEvery = time.Hour
	fullListKey   = "chats_full_at"
)

func fullListDue(now string, cursors core.ConnectorCursors) bool {
	var last string
	if json.Unmarshal(cursors[fullListKey], &last) != nil {
		return true
	}
	at, errNow := core.ParseUTC(now)
	before, errLast := core.ParseUTC(last)
	return errNow != nil || errLast != nil || before.After(at) || at.Sub(before) >= fullListEvery
}

func (s *collectState) dueChats() map[string]string {
	due := map[string]string{}
	for id, cur := range s.prev {
		if cur.TS != "" && (s.hot[RefPrefix+":"+id] || wire.RereadDue(s.now, cur.TS, cur.RereadAt)) {
			due[id] = cur.TS
		}
	}
	return due
}

func earliest(due map[string]string) string {
	first := ""
	for _, ts := range due {
		if first == "" || ts < first {
			first = ts
		}
	}
	return first
}

func pageTail(items []map[string]any) (chatFacts, bool) {
	for i := len(items) - 1; i >= 0; i-- {
		if isIgnoredChat(items[i]) || wire.Bool(items[i]["pinned"]) {
			continue
		}
		if facts, ok := readChatFacts(items[i]); ok {
			return facts, true
		}
	}
	return chatFacts{}, false
}

func (f chatFacts) quiet(prev chatCursor) bool {
	if f.lastAt == "" || f.lastAt > prev.TS || (f.lastID != "" && prev.LastID != "" && f.lastID != prev.LastID) {
		return false
	}
	_, changed := f.readStateChange(prev, true)
	return !changed
}

func reachedKnown(page listPage, prev map[string]chatCursor, floor string) bool {
	if page.changedBelow {
		return false
	}
	tail, ok := pageTail(page.items)
	if !ok {
		return false
	}
	cur, known := prev[tail.id]
	return known && tail.quiet(cur) && (floor == "" || tail.lastAt < floor)
}

func (s *collectState) settleAbsent(rawChats []map[string]any, due map[string]string) {
	tail, ok := pageTail(rawChats)
	if !ok || tail.lastAt == "" {
		return
	}
	listed := map[string]bool{}
	for _, raw := range rawChats {
		listed[withoutPrefix(raw["id"])] = true
	}
	for id, ts := range due {
		ref := RefPrefix + ":" + id
		if cur, known := s.next[ref]; known && !listed[id] && ts > tail.lastAt {
			cur.RereadAt = s.now
			s.next[ref] = cur
		}
	}
}
