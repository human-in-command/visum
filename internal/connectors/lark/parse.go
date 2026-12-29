// Pure payload parsing and normalization for Lark (Feishu): no network, no clock, no I/O.
package lark

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

type rawChat struct {
	ChatID      string `json:"chat_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ChatMode    string `json:"chat_mode"`
	ChatType    string `json:"chat_type"`
	OwnerID     string `json:"owner_id"`
}

type rawChatMember struct {
	MemberID     string `json:"member_id"`
	MemberIDType string `json:"member_id_type"`
	Name         string `json:"name"`
}

type rawMessage struct {
	MessageID  string         `json:"message_id"`
	RootID     string         `json:"root_id"`
	ParentID   string         `json:"parent_id"`
	ThreadID   string         `json:"thread_id"`
	ChatID     string         `json:"chat_id"`
	MsgType    string         `json:"msg_type"`
	CreateTime string         `json:"create_time"`
	UpdateTime string         `json:"update_time"`
	Deleted    bool           `json:"deleted"`
	Updated    bool           `json:"updated"`
	Sender     rawSender      `json:"sender"`
	Body       rawMessageBody `json:"body"`
	Mentions   []rawMention   `json:"mentions"`
}

type rawSender struct {
	ID         string `json:"id"`
	IDType     string `json:"id_type"`
	SenderType string `json:"sender_type"`
}

type rawMessageBody struct {
	Content string `json:"content"`
}

type rawMention struct {
	Key    string `json:"key"`
	ID     string `json:"id"`
	IDType string `json:"id_type"`
	Name   string `json:"name"`
}

func isValidID(id string) bool {
	return id != "" && !wire.HasUnsafeRefChars(id)
}

func channelRef(chatID string) string {
	return RefPrefix + ":" + chatID
}

func messageRef(chatID, msgID string) string {
	return RefPrefix + ":" + chatID + "/" + msgID
}

func stripRefPrefix(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	body, hasPrefix := strings.CutPrefix(trimmed, RefPrefix+":")
	if !hasPrefix || !isValidID(body) {
		return "", false
	}
	return body, true
}

func parseChatRef(raw string) (string, bool) {
	return stripRefPrefix(raw)
}

func stripChatPrefix(raw string) string {
	id, ok := stripRefPrefix(raw)
	if ok {
		return id
	}
	trimmed := strings.TrimSpace(raw)
	if isValidID(trimmed) {
		return trimmed
	}
	return ""
}

func parseMessageRef(raw string) (chatID, msgID string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	rest, hasPrefix := strings.CutPrefix(trimmed, RefPrefix+":")
	if !hasPrefix {
		return "", "", false
	}
	chatID, msgID, hasSlash := strings.Cut(rest, "/")
	if !hasSlash || !isValidID(chatID) || !isValidID(msgID) {
		return "", "", false
	}
	return chatID, msgID, true
}

func parseAttachmentID(raw string) (resourceType, fileKey string, ok bool) {
	kind, key, hasColon := strings.Cut(strings.TrimSpace(raw), ":")
	if !hasColon || !isValidID(key) {
		return "", "", false
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "image":
		return "image", key, true
	case "file", "audio", "media":
		return "file", key, true
	default:
		return "", "", false
	}
}

func channelTypeForMode(chatMode string) string {
	switch strings.ToLower(strings.TrimSpace(chatMode)) {
	case "p2p":
		return core.ChannelTypeChat1a1
	default:
		return core.ChannelTypeGroupChat
	}
}

func parseMillisISO(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || n <= 0 {
		return ""
	}
	if n < 100_000_000_000 {
		return core.ToUTCISO(time.Unix(n, 0).UTC())
	}
	return core.ToUTCISO(time.UnixMilli(n).UTC())
}

func parseChannel(chat rawChat, members []core.SourcePerson) (core.SourceChannel, bool) {
	chatID := strings.TrimSpace(chat.ChatID)
	if !isValidID(chatID) {
		return core.SourceChannel{}, false
	}
	return core.SourceChannel{
		Ref:     channelRef(chatID),
		Type:    channelTypeForMode(chat.ChatMode),
		Title:   strings.TrimSpace(chat.Name),
		Members: members,
	}, true
}

func parseMessage(
	raw rawMessage, fallbackChatID, channelType, ownerOpenID, ownerName string,
) (core.SourceMessage, bool) {
	if raw.Deleted {
		return core.SourceMessage{}, false
	}
	chatID := cmp.Or(strings.TrimSpace(raw.ChatID), strings.TrimSpace(fallbackChatID))
	msgID := strings.TrimSpace(raw.MessageID)
	if !isValidID(chatID) || !isValidID(msgID) {
		return core.SourceMessage{}, false
	}
	receivedAt := parseMillisISO(raw.CreateTime)
	if receivedAt == "" {
		return core.SourceMessage{}, false
	}

	body, attachments := parseMessageBody(raw.MsgType, raw.Body.Content, raw.Mentions)
	body = wire.TruncateRunes(strings.TrimSpace(body), core.SourceBodyMaxRunes)

	senderID := strings.TrimSpace(raw.Sender.ID)
	senderType := strings.ToLower(strings.TrimSpace(raw.Sender.SenderType))
	fromOwner := senderType != "app" && ownerOpenID != "" && senderID != "" && senderID == ownerOpenID

	var author core.SourcePerson
	authorAppID := ""
	if senderType == "app" {
		authorAppID = senderID
	} else if isValidID(senderID) {
		author = core.SourcePerson{MessagingID: RefPrefix + ":" + senderID}
		if fromOwner && ownerName != "" {
			author.Name = ownerName
		}
	}

	var editedAt string
	if raw.Updated {
		if ts := parseMillisISO(raw.UpdateTime); ts != "" && ts != receivedAt {
			editedAt = ts
		}
	}

	replyTo := ""
	if parentID := strings.TrimSpace(raw.ParentID); isValidID(parentID) {
		replyTo = messageRef(chatID, parentID)
	}

	msg := core.SourceMessage{
		ChannelRef:     channelRef(chatID),
		Ref:            messageRef(chatID, msgID),
		ReplyToRef:     replyTo,
		Author:         author,
		AuthorAppID:    authorAppID,
		FromOwner:      fromOwner,
		ReceivedAt:     receivedAt,
		Body:           body,
		HasAttachments: len(attachments) > 0,
		Attachments:    attachments,
		MentionsOwner:  computeMentionsOwner(channelType, ownerOpenID, raw.Mentions),
		EditedAt:       editedAt,
	}
	return msg, true
}

func computeMentionsOwner(channelType, ownerOpenID string, mentions []rawMention) *bool {
	if channelType != core.ChannelTypeGroupChat || ownerOpenID == "" {
		return nil
	}
	mentioned := false
	for _, m := range mentions {
		key := strings.TrimSpace(m.Key)
		id := strings.TrimSpace(m.ID)
		if strings.EqualFold(key, "@_all") || strings.EqualFold(id, "all") {
			continue
		}
		if id == ownerOpenID {
			mentioned = true
			break
		}
	}
	return &mentioned
}

func parseMessages(
	rawMsgs []rawMessage, chatID, channelType, ownerOpenID, ownerName string,
) []core.SourceMessage {
	msgs := make([]core.SourceMessage, 0, len(rawMsgs))
	for _, raw := range rawMsgs {
		if msg, ok := parseMessage(raw, chatID, channelType, ownerOpenID, ownerName); ok {
			msgs = append(msgs, msg)
		}
	}
	slices.SortStableFunc(msgs, func(a, b core.SourceMessage) int {
		return strings.Compare(a.ReceivedAt, b.ReceivedAt)
	})
	return msgs
}
