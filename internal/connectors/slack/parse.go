// Pure Slack payload parsing, timestamp and reference validation, and mention detection.
package slack

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	maxIDLength     = 64
	maxSecondsDigit = 15
	maxFracDigit    = 9
	nanosDigits     = 9
)

var mrkdwnDecoder = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")

type slackUser struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	RealName   string       `json:"real_name"`
	Profile    slackProfile `json:"profile"`
	unresolved bool
}

type slackProfile struct {
	DisplayName string `json:"display_name"`
	RealName    string `json:"real_name"`
}

type slackChannel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsChannel  bool   `json:"is_channel"`
	IsGroup    bool   `json:"is_group"`
	IsIM       bool   `json:"is_im"`
	IsMPIM     bool   `json:"is_mpim"`
	IsPrivate  bool   `json:"is_private"`
	IsArchived bool   `json:"is_archived"`
	User       string `json:"user"`
}

type slackEdited struct {
	TS string `json:"ts"`
}

type slackMessage struct {
	Type        string       `json:"type"`
	Subtype     string       `json:"subtype"`
	TS          string       `json:"ts"`
	User        string       `json:"user"`
	Text        string       `json:"text"`
	ThreadTS    string       `json:"thread_ts"`
	ReplyCount  int          `json:"reply_count"`
	LatestReply string       `json:"latest_reply"`
	Edited      *slackEdited `json:"edited"`
}

type messageScope struct {
	channelID   string
	channelType string
	ownerID     string
	people      map[string]core.SourcePerson
	channelName func(id string) string
}

func isValidID(id string) bool {
	if len(id) == 0 || len(id) > maxIDLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func digitsBetween(s string, lo, hi int) bool {
	if len(s) < lo || len(s) > hi {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func tsParts(ts string) (secs, nanos int64, ok bool) {
	secPart, fracPart, found := strings.Cut(ts, ".")
	if !found || !digitsBetween(secPart, 1, maxSecondsDigit) || !digitsBetween(fracPart, 1, maxFracDigit) {
		return 0, 0, false
	}
	secs, err := strconv.ParseInt(secPart, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	padded := fracPart + strings.Repeat("0", nanosDigits-len(fracPart))
	nanos, err = strconv.ParseInt(padded, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return secs, nanos, true
}

func isValidTS(ts string) bool {
	_, _, ok := tsParts(ts)
	return ok
}

func parseTS(ts string) (time.Time, bool) {
	secs, nanos, ok := tsParts(ts)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(secs, nanos).UTC(), true
}

func compareTS(a, b string) int {
	sa, na, _ := tsParts(a)
	sb, nb, _ := tsParts(b)
	return cmp.Or(cmp.Compare(sa, sb), cmp.Compare(na, nb))
}

func oldestTS(msgs []slackMessage) string {
	oldest := ""
	for _, msg := range msgs {
		if isValidTS(msg.TS) && (oldest == "" || compareTS(msg.TS, oldest) < 0) {
			oldest = msg.TS
		}
	}
	return oldest
}

func chatRef(channelID string) string {
	return RefPrefix + ":" + channelID
}

func messageRef(channelID, ts string) string {
	return RefPrefix + ":" + channelID + ":" + ts
}

func userRef(userID string) string {
	return RefPrefix + ":" + userID
}

func parseChatRef(raw string) (string, bool) {
	id, hasPrefix := strings.CutPrefix(strings.TrimSpace(raw), RefPrefix+":")
	if !hasPrefix || !isValidID(id) {
		return "", false
	}
	return id, true
}

func parseSendTarget(raw string) (channelID, threadTS string, ok bool) {
	rest, hasPrefix := strings.CutPrefix(strings.TrimSpace(raw), RefPrefix+":")
	if !hasPrefix {
		return "", "", false
	}
	ch, thread, hasColon := strings.Cut(rest, ":")
	if !hasColon {
		if !isValidID(ch) {
			return "", "", false
		}
		return ch, "", true
	}
	if !isValidID(ch) || !isValidTS(thread) {
		return "", "", false
	}
	return ch, thread, true
}

func stripChatPrefix(raw string) string {
	if id, ok := parseChatRef(raw); ok {
		return id
	}
	if trimmed := strings.TrimSpace(raw); isValidID(trimmed) {
		return trimmed
	}
	return ""
}

func channelTypeFor(ch slackChannel) (string, bool) {
	switch {
	case ch.IsArchived:
		return "", false
	case ch.IsIM:
		return core.ChannelTypeChat1a1, true
	case ch.IsMPIM:
		return core.ChannelTypeGroupChat, true
	case ch.IsChannel || ch.IsGroup || ch.IsPrivate:
		return core.ChannelTypeTeam, true
	default:
		return "", false
	}
}

func userDisplayName(u slackUser) string {
	return cmp.Or(
		strings.TrimSpace(u.Profile.DisplayName),
		strings.TrimSpace(u.Profile.RealName),
		strings.TrimSpace(u.RealName),
		strings.TrimSpace(u.Name),
		strings.TrimSpace(u.ID),
	)
}

func userToPerson(u slackUser) core.SourcePerson {
	id := strings.TrimSpace(u.ID)
	return core.SourcePerson{
		Name:        userDisplayName(u),
		MessagingID: userRef(id),
	}
}

func parseChannel(ch slackChannel, members []core.SourcePerson, title string) (core.SourceChannel, bool) {
	id := strings.TrimSpace(ch.ID)
	if !isValidID(id) {
		return core.SourceChannel{}, false
	}
	chType, ok := channelTypeFor(ch)
	if !ok {
		return core.SourceChannel{}, false
	}
	return core.SourceChannel{
		Ref:     chatRef(id),
		Type:    chType,
		Title:   cmp.Or(strings.TrimSpace(title), strings.TrimSpace(ch.Name), id),
		Members: members,
	}, true
}

func humanSubtype(subtype string) bool {
	switch subtype {
	case "", "thread_broadcast", "file_share", "me_message":
		return true
	default:
		return false
	}
}

func parseMessage(msg slackMessage, scope messageScope) (core.SourceMessage, bool) {
	tsTime, ok := parseTS(msg.TS)
	userID := strings.TrimSpace(msg.User)
	if !humanSubtype(msg.Subtype) || !ok || !isValidID(userID) || !isValidID(scope.channelID) {
		return core.SourceMessage{}, false
	}
	editedAt := ""
	if msg.Edited != nil {
		if editedTime, valid := parseTS(msg.Edited.TS); valid {
			editedAt = core.ToUTCISO(editedTime)
		}
	}
	replyTo := ""
	if isValidTS(msg.ThreadTS) && msg.ThreadTS != msg.TS {
		replyTo = messageRef(scope.channelID, msg.ThreadTS)
	}
	author, known := scope.people[userID]
	if !known {
		author = core.SourcePerson{MessagingID: userRef(userID)}
	}
	return core.SourceMessage{
		ChannelRef:    chatRef(scope.channelID),
		Ref:           messageRef(scope.channelID, msg.TS),
		ReplyToRef:    replyTo,
		Author:        author,
		FromOwner:     scope.ownerID != "" && userID == scope.ownerID,
		ReceivedAt:    core.ToUTCISO(tsTime),
		Body:          wire.TruncateRunes(renderText(msg.Text, scope.people, scope.channelName), core.SourceBodyMaxRunes),
		MentionsOwner: computeMentionsOwner(scope.channelType, scope.ownerID, msg.Text),
		EditedAt:      editedAt,
	}, true
}

func parseMessages(msgs []slackMessage, scope messageScope) []core.SourceMessage {
	ordered := slices.Clone(msgs)
	slices.SortStableFunc(ordered, func(a, b slackMessage) int {
		return compareTS(a.TS, b.TS)
	})
	out := make([]core.SourceMessage, 0, len(ordered))
	for _, msg := range ordered {
		if parsed, ok := parseMessage(msg, scope); ok {
			out = append(out, parsed)
		}
	}
	return out
}

func computeMentionsOwner(channelType, ownerID, text string) *bool {
	if channelType == core.ChannelTypeChat1a1 || ownerID == "" {
		return nil
	}
	mentioned := containsUserMention(text, ownerID)
	return &mentioned
}

func containsUserMention(text, userID string) bool {
	needle := "<@" + userID
	for offset := 0; offset < len(text); {
		idx := strings.Index(text[offset:], needle)
		if idx < 0 {
			return false
		}
		end := offset + idx + len(needle)
		if end < len(text) && (text[end] == '>' || text[end] == '|') {
			return true
		}
		offset = end
	}
	return false
}

func senderIDs(msgs []slackMessage) []string {
	ids := make([]string, 0, len(msgs))
	for _, msg := range msgs {
		ids = append(ids, msg.User)
	}
	return ids
}
