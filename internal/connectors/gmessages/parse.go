package gmessages

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

type listPage struct {
	items        []map[string]any
	hasMore      bool
	nextCursor   string
	changedBelow bool
}

// ok is false for anything else: an unexpected answer is never an empty list.
func parseList(body []byte) (listPage, bool) {
	decoded, ok := wire.DecodeJSON(body)
	if !ok {
		return listPage{}, false
	}
	if list, isList := decoded.([]any); isList {
		return listPage{items: wire.ToObjects(list)}, true
	}
	obj, isObj := decoded.(map[string]any)
	if !isObj {
		return listPage{}, false
	}
	if res, has := obj["results"]; has {
		switch typed := res.(type) {
		case []any:
			return listPage{items: wire.ToObjects(typed)}, true
		case map[string]any:
			return listFromData(typed["data"], typed["pagination"], typed)
		}
		return listPage{}, false
	}
	return listFromData(obj["data"], obj["pagination"], obj)
}

func listFromData(data, pagination any, container map[string]any) (listPage, bool) {
	if _, present := container["data"]; !present {
		return listPage{}, false
	}
	var page listPage
	switch typed := data.(type) {
	case nil:
	case []any:
		page.items = wire.ToObjects(typed)
	default:
		return listPage{}, false
	}
	if pag, ok := pagination.(map[string]any); ok {
		page.hasMore = wire.Bool(pag["has_more"])
		page.nextCursor = wire.String(pag["next_cursor"])
		page.changedBelow = wire.Bool(pag["changed_below"])
	}
	return page, true
}

func parseObject(body []byte) (map[string]any, bool) {
	decoded, ok := wire.DecodeJSON(body)
	if !ok {
		return nil, false
	}
	obj, isObj := decoded.(map[string]any)
	if !isObj {
		return nil, false
	}
	res, ok := obj["results"].(map[string]any)
	return res, ok
}

func withoutPrefix(ref any) string {
	s := wire.String(ref)
	if len(s) >= len(RefPrefix)+1 && strings.EqualFold(s[:len(RefPrefix)+1], RefPrefix+":") {
		return strings.TrimSpace(s[len(RefPrefix)+1:])
	}
	return s
}

func channelRef(conversationID any) string {
	if id := withoutPrefix(conversationID); id != "" {
		return RefPrefix + ":" + id
	}
	return ""
}

func messageRef(messageID any) string { return channelRef(messageID) }

// An RFC 3339 text or an epoch (seconds, milliseconds or microseconds); "" when unreadable.
func instantISO(value, fallbackUS any) string {
	switch typed := value.(type) {
	case nil, bool:
	case string:
		s := strings.TrimSpace(typed)
		if s == "" {
			break
		}
		if n := wire.Int64(s); n != nil && strings.Trim(s, "-0123456789") == "" {
			return epochISO(float64(*n))
		}
		if t, err := core.ParseUTC(s); err == nil {
			return core.ToUTCISO(t)
		}
	default:
		if n := wire.Int64(value); n != nil {
			if iso := epochISO(float64(*n)); iso != "" {
				return iso
			}
		}
		if f, ok := numberAsFloat(value); ok {
			if iso := epochISO(f); iso != "" {
				return iso
			}
		}
	}
	if n := wire.Int64(fallbackUS); n != nil && *n > 0 {
		return epochISO(float64(*n) / 1e6)
	}
	return ""
}

func numberAsFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case interface{ Float64() (float64, error) }:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func epochISO(value float64) string {
	seconds := value
	switch {
	case math.Abs(value) >= 1e14:
		seconds = value / 1e6
	case math.Abs(value) >= 1e11:
		seconds = value / 1e3
	}
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < -62135596800 || seconds > 253402300799 {
		return ""
	}
	return core.ToUTCISO(time.Unix(int64(math.Floor(seconds)), 0).UTC())
}

func isIgnoredChat(raw map[string]any) bool {
	return ignoredChatStatuses[strings.ToLower(wire.String(raw["status"]))]
}

func isAutomatedChat(chat map[string]any) bool {
	return chat != nil && !wire.Bool(chat["is_group"]) && wire.Bool(chat["read_only"])
}

func chatParticipants(chat map[string]any) []map[string]any {
	list, _ := chat["participants"].([]any)
	return wire.ToObjects(list)
}

func ownerParticipantIDs(chat map[string]any) []string {
	var ids []string
	for _, p := range chatParticipants(chat) {
		if wire.Bool(p["is_me"]) {
			if id := wire.String(p["id"]); id != "" {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func (p phoneReader) ownerPhonesOfChat(chat map[string]any) []string {
	var phones []string
	for _, item := range chatParticipants(chat) {
		if !wire.Bool(item["is_me"]) {
			continue
		}
		phone := p.participantPhone(item["number"], item["formatted_number"], item["identifier_type"])
		if phone != "" && !slices.Contains(phones, phone) {
			phones = append(phones, phone)
		}
	}
	return phones
}

func (p phoneReader) matches(item map[string]any, participantID, phone, number string) bool {
	if id := cleanText(participantID); id != "" && cleanText(item["id"]) == id {
		return true
	}
	if phone != "" {
		if own := p.participantPhone(item["number"], item["formatted_number"], item["identifier_type"]); own == phone {
			return true
		}
	}
	if num := cleanText(number); num != "" && phone == "" {
		return cleanText(item["number"]) == num || cleanText(item["formatted_number"]) == num
	}
	return false
}

func (p phoneReader) matchingParticipants(
	source []map[string]any, participantID, phone, number string,
) []map[string]any {
	var visible, hidden []map[string]any
	for _, item := range source {
		if !p.matches(item, participantID, phone, number) {
			continue
		}
		if v, ok := item["is_visible"].(bool); ok && !v {
			hidden = append(hidden, item)
		} else {
			visible = append(visible, item)
		}
	}
	return append(visible, hidden...)
}

func (p phoneReader) isSingleCounterpart(chat map[string]any) bool {
	if chat == nil || wire.Bool(chat["is_group"]) {
		return false
	}
	keys := map[string]bool{}
	for _, item := range chatParticipants(chat) {
		if wire.Bool(item["is_me"]) {
			continue
		}
		key := p.participantPhone(item["number"], item["formatted_number"], item["identifier_type"])
		for _, fallback := range []string{cleanText(item["number"]), cleanText(item["formatted_number"]), cleanText(item["id"])} {
			if key == "" {
				key = fallback
			}
		}
		if key != "" {
			keys[key] = true
		}
	}
	return len(keys) <= 1
}

type nameQuery struct {
	direct                               []any
	phone, number, formatted, participID string
	isOwner                              bool
	chat                                 map[string]any
	participants                         []map[string]any
}

// A name is a label only, never an identity.
func (p phoneReader) resolveName(q nameQuery) string {
	source := q.participants
	if source == nil {
		source = chatParticipants(q.chat)
	}
	candidates := slices.Clone(q.direct)
	for _, item := range p.matchingParticipants(source, q.participID, q.phone, q.number) {
		candidates = append(candidates, item["name"], item["first_name"])
	}
	counterpart := !q.isOwner && p.isSingleCounterpart(q.chat)
	if counterpart {
		candidates = append(candidates, q.chat["name"])
	}
	for _, candidate := range candidates {
		if clean := cleanText(candidate); !p.isNumberName(clean, q.phone, q.number, q.formatted) {
			return clean
		}
	}
	if q.phone != "" {
		return q.phone
	}
	fallbacks := append([]any{q.formatted, q.number}, q.direct...)
	if counterpart {
		fallbacks = append(fallbacks, q.chat["name"])
	}
	for _, candidate := range fallbacks {
		if clean := cleanText(candidate); clean != "" && clean != unknownSenderMarker {
			return clean
		}
	}
	return ""
}

// The display name is only a label.
func (p phoneReader) participantMember(item, chat map[string]any, participants []map[string]any) core.SourcePerson {
	owner := wire.Bool(item["is_me"])
	phone, id := "", ""
	if owner || !isAutomatedChat(chat) {
		phone = p.participantPhone(item["number"], item["formatted_number"], item["identifier_type"])
		if phone == "" {
			id = p.fallbackIdentifier(item["number"], item["formatted_number"], item["identifier_type"])
		}
	}
	name := p.resolveName(nameQuery{
		direct: []any{item["name"], item["first_name"]}, phone: phone,
		number: wire.RawString(item["number"]), formatted: wire.RawString(item["formatted_number"]),
		participID: wire.RawString(item["id"]), isOwner: owner, chat: chat, participants: participants,
	})
	return core.SourcePerson{Name: name, Phone: phone, MessagingID: messagingID(cmp.Or(phone, id))}
}

func (p phoneReader) mergeMembers(groups ...[]core.SourcePerson) []core.SourcePerson {
	byKey := map[string]int{}
	out := []core.SourcePerson{}
	for _, group := range groups {
		for _, member := range group {
			key := wire.PersonKey(member)
			if at, seen := byKey[key]; key != "" && seen {
				if p.isNumberName(out[at].Name, out[at].Phone, "", "") && !p.isNumberName(member.Name, member.Phone, "", "") {
					out[at].Name = member.Name
				}
				continue
			}
			if key == "" && strings.TrimSpace(member.Name) == "" {
				continue
			}
			if key != "" {
				byKey[key] = len(out)
			}
			out = append(out, member)
		}
	}
	return out
}

func membersFromMessages(messages []core.SourceMessage) []core.SourcePerson {
	var out []core.SourcePerson
	for _, msg := range messages {
		if msg.Author.Phone != "" || msg.Author.MessagingID != "" {
			out = append(out, msg.Author)
		}
	}
	return out
}

func (p phoneReader) channel(raw map[string]any, messages []core.SourceMessage) (core.SourceChannel, bool) {
	if raw == nil || isIgnoredChat(raw) {
		return core.SourceChannel{}, false
	}
	id := withoutPrefix(raw["id"])
	if id == "" {
		return core.SourceChannel{}, false
	}
	kind := core.ChannelTypeChat1a1
	if wire.Bool(raw["is_group"]) {
		kind = core.ChannelTypeGroupChat
	}
	var known []core.SourcePerson
	for _, item := range chatParticipants(raw) {
		if v, ok := item["is_visible"].(bool); ok && !v && !wire.Bool(item["is_me"]) {
			continue
		}
		if member := p.participantMember(item, raw, nil); member.Phone != "" || member.MessagingID != "" {
			known = append(known, member)
		}
	}
	title := cleanText(raw["name"])
	if title == "" {
		var others []string
		for _, item := range chatParticipants(raw) {
			if wire.Bool(item["is_me"]) {
				continue
			}
			if name := p.participantMember(item, raw, nil).Name; name != "" && !slices.Contains(others, name) {
				others = append(others, name)
			}
		}
		title = strings.Join(others[:min(len(others), 3)], ", ")
	}
	if title == "" {
		title = id
	}
	var unread *bool
	if v, ok := raw["unread"].(bool); ok {
		unread = &v
	}
	return core.SourceChannel{
		Ref:     RefPrefix + ":" + id,
		Type:    kind,
		Title:   title,
		Unread:  unread,
		Members: p.mergeMembers(known, membersFromMessages(messages)),
	}, true
}
