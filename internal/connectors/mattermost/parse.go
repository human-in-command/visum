// Pure Mattermost v4 payload parsing, reference validation, and mention detection.
package mattermost

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

type mmUser struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Email     string `json:"email"`
	Nickname  string `json:"nickname"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type mmChannel struct {
	ID          string `json:"id"`
	CreateAt    int64  `json:"create_at"`
	UpdateAt    int64  `json:"update_at"`
	DeleteAt    int64  `json:"delete_at"`
	Type        string `json:"type"`
	DisplayName string `json:"display_name"`
	Name        string `json:"name"`
	Header      string `json:"header"`
}

type mmPost struct {
	ID        string `json:"id"`
	CreateAt  int64  `json:"create_at"`
	UpdateAt  int64  `json:"update_at"`
	EditAt    int64  `json:"edit_at"`
	DeleteAt  int64  `json:"delete_at"`
	UserID    string `json:"user_id"`
	ChannelID string `json:"channel_id"`
	RootID    string `json:"root_id"`
	Message   string `json:"message"`
	Type      string `json:"type"`
}

type mmPostList struct {
	Order []string          `json:"order"`
	Posts map[string]mmPost `json:"posts"`
}

func isValidID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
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

func chatRef(channelID string) string {
	return RefPrefix + ":" + channelID
}

func messageRef(channelID, postID string) string {
	return RefPrefix + ":" + channelID + ":" + postID
}

func userRef(userID string) string {
	return RefPrefix + ":" + userID
}

func parseChatRef(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	id, hasPrefix := strings.CutPrefix(trimmed, RefPrefix+":")
	if !hasPrefix || !isValidID(id) {
		return "", false
	}
	return id, true
}

func parseSendTarget(raw string) (channelID, rootID string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	rest, hasPrefix := strings.CutPrefix(trimmed, RefPrefix+":")
	if !hasPrefix {
		return "", "", false
	}
	ch, root, hasColon := strings.Cut(rest, ":")
	if !hasColon {
		if !isValidID(ch) {
			return "", "", false
		}
		return ch, "", true
	}
	if !isValidID(ch) || !isValidID(root) {
		return "", "", false
	}
	return ch, root, true
}

func stripChatPrefix(raw string) string {
	if id, ok := parseChatRef(raw); ok {
		return id
	}
	trimmed := strings.TrimSpace(raw)
	if isValidID(trimmed) {
		return trimmed
	}
	return ""
}

func channelTypeFor(mmType string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(mmType)) {
	case "D":
		return core.ChannelTypeChat1a1, true
	case "G":
		return core.ChannelTypeGroupChat, true
	case "P", "O":
		return core.ChannelTypeTeam, true
	default:
		return "", false
	}
}

func userDisplayName(u mmUser) string {
	full := strings.TrimSpace(strings.TrimSpace(u.FirstName) + " " + strings.TrimSpace(u.LastName))
	return cmp.Or(full, strings.TrimSpace(u.Nickname), strings.TrimSpace(u.Username), strings.TrimSpace(u.ID))
}

func userToPerson(u mmUser) core.SourcePerson {
	id := strings.TrimSpace(u.ID)
	email := strings.ToLower(strings.TrimSpace(u.Email))
	return core.SourcePerson{
		Name:        userDisplayName(u),
		Mail:        email,
		MessagingID: userRef(id),
	}
}

func parseChannel(ch mmChannel, members []core.SourcePerson, titleFallback string) (core.SourceChannel, bool) {
	if ch.DeleteAt > 0 {
		return core.SourceChannel{}, false
	}
	id := strings.TrimSpace(ch.ID)
	if !isValidID(id) {
		return core.SourceChannel{}, false
	}
	chType, ok := channelTypeFor(ch.Type)
	if !ok {
		return core.SourceChannel{}, false
	}
	title := cmp.Or(strings.TrimSpace(ch.DisplayName), titleFallback, strings.TrimSpace(ch.Name))
	return core.SourceChannel{
		Ref:     chatRef(id),
		Type:    chType,
		Title:   title,
		Members: members,
	}, true
}

func parsePost(
	post mmPost, fallbackChannelID, channelType, ownerRawID, ownerUsername string, lookupUser func(string) (mmUser, bool),
) (core.SourceMessage, bool) {
	if post.DeleteAt > 0 || strings.HasPrefix(strings.TrimSpace(post.Type), "system_") {
		return core.SourceMessage{}, false
	}
	channelID := cmp.Or(strings.TrimSpace(post.ChannelID), strings.TrimSpace(fallbackChannelID))
	postID := strings.TrimSpace(post.ID)
	if !isValidID(channelID) || !isValidID(postID) || post.CreateAt <= 0 {
		return core.SourceMessage{}, false
	}
	receivedAt := core.ToUTCISO(time.UnixMilli(post.CreateAt).UTC())
	editedAt := ""
	if post.EditAt > 0 {
		editedAt = core.ToUTCISO(time.UnixMilli(post.EditAt).UTC())
	}
	replyTo := ""
	if rootID := strings.TrimSpace(post.RootID); rootID != "" && isValidID(rootID) {
		replyTo = messageRef(channelID, rootID)
	}

	userID := strings.TrimSpace(post.UserID)
	fromOwner := ownerRawID != "" && userID != "" && userID == ownerRawID
	var author core.SourcePerson
	if isValidID(userID) {
		if lookupUser != nil {
			if u, ok := lookupUser(userID); ok {
				author = userToPerson(u)
			} else {
				author = core.SourcePerson{MessagingID: userRef(userID)}
			}
		} else {
			author = core.SourcePerson{MessagingID: userRef(userID)}
		}
	}

	return core.SourceMessage{
		ChannelRef:    chatRef(channelID),
		Ref:           messageRef(channelID, postID),
		ReplyToRef:    replyTo,
		Author:        author,
		FromOwner:     fromOwner,
		ReceivedAt:    receivedAt,
		Body:          wire.TruncateRunes(post.Message, core.SourceBodyMaxRunes),
		MentionsOwner: computeMentionsOwner(channelType, ownerUsername, post.Message),
		EditedAt:      editedAt,
	}, true
}

func computeMentionsOwner(channelType, ownerUsername, body string) *bool {
	if channelType == core.ChannelTypeChat1a1 || ownerUsername == "" {
		return nil
	}
	mentioned := containsUserMention(body, ownerUsername)
	return &mentioned
}

func containsUserMention(body, username string) bool {
	if username == "" || body == "" {
		return false
	}
	lowerBody := strings.ToLower(body)
	target := "@" + strings.ToLower(username)
	offset := 0
	for {
		idx := strings.Index(lowerBody[offset:], target)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(target)
		if validMentionBoundaryBefore(lowerBody, start) && validMentionBoundaryAfter(lowerBody, end) {
			return true
		}
		offset = start + 1
	}
}

func validMentionBoundaryBefore(text string, start int) bool {
	if start == 0 {
		return true
	}
	prev := lastRune(text[:start])
	return !unicode.IsLetter(prev) && !unicode.IsDigit(prev) && prev != '_'
}

func validMentionBoundaryAfter(text string, end int) bool {
	if end >= len(text) {
		return true
	}
	next := firstRune(text[end:])
	if next == '.' {
		next = firstRune(text[end+1:])
	}
	return !isUsernameRune(next)
}

func isUsernameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.'
}

func lastRune(s string) rune {
	var last rune
	for _, r := range s {
		last = r
	}
	return last
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func orderedPosts(list mmPostList) []mmPost {
	out := make([]mmPost, 0, len(list.Posts))
	seen := make(map[string]bool, len(list.Order))
	for _, id := range list.Order {
		if post, ok := list.Posts[id]; ok {
			out = append(out, post)
			seen[id] = true
		}
	}
	if len(seen) < len(list.Posts) {
		for id, post := range list.Posts {
			if !seen[id] {
				out = append(out, post)
			}
		}
	}
	return out
}

func parsePostList(
	list mmPostList, channelID, channelType, ownerRawID, ownerUsername string, lookupUser func(string) (mmUser, bool),
) []core.SourceMessage {
	raw := orderedPosts(list)
	slices.SortFunc(raw, func(a, b mmPost) int {
		return cmp.Or(cmp.Compare(a.CreateAt, b.CreateAt), strings.Compare(a.ID, b.ID))
	})
	msgs := make([]core.SourceMessage, 0, len(raw))
	for _, post := range raw {
		if msg, ok := parsePost(post, channelID, channelType, ownerRawID, ownerUsername, lookupUser); ok {
			msgs = append(msgs, msg)
		}
	}
	return msgs
}
