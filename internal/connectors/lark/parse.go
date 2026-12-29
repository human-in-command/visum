// Pure payload parsing and normalization for Lark (Feishu): no network, no clock, no I/O.
package lark

import (
	"cmp"
	"encoding/json"
	"mime"
	"path/filepath"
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

func parseMessageBody(msgType, rawContent string, mentions []rawMention) (string, []core.SourceFile) {
	kind := strings.ToLower(strings.TrimSpace(msgType))
	switch kind {
	case "text":
		return parseTextContent(rawContent, mentions), nil
	case "post":
		return parsePostContent(rawContent, mentions)
	case "file":
		return parseFileContent(rawContent)
	case "image":
		return parseImageContent(rawContent)
	case "audio":
		return parseAudioContent(rawContent)
	case "media":
		return parseMediaContent(rawContent)
	case "interactive":
		return parseInteractiveContent(rawContent), nil
	case "share_chat":
		return "[shared chat]", nil
	case "share_user":
		return "[shared contact]", nil
	case "sticker":
		return "[sticker]", nil
	default:
		if kind == "" {
			return "", nil
		}
		return "[lark:" + kind + "]", nil
	}
}

func parseTextContent(rawContent string, mentions []rawMention) string {
	var body struct {
		Text string `json:"text"`
	}
	text := rawContent
	if json.Unmarshal([]byte(rawContent), &body) == nil {
		text = body.Text
	}
	return replaceMentionPlaceholders(text, mentions)
}

func replaceMentionPlaceholders(text string, mentions []rawMention) string {
	for _, m := range mentions {
		key := strings.TrimSpace(m.Key)
		name := strings.TrimSpace(m.Name)
		if key == "" || name == "" {
			continue
		}
		replacement := "@" + strings.TrimPrefix(name, "@")
		text = strings.ReplaceAll(text, key, replacement)
	}
	return text
}

type postLocaleBody struct {
	Title   string            `json:"title"`
	Content [][]postTextBlock `json:"content"`
}

type postTextBlock struct {
	Tag      string `json:"tag"`
	Text     string `json:"text"`
	Href     string `json:"href"`
	UserID   string `json:"user_id"`
	UserName string `json:"user_name"`
	ImageKey string `json:"image_key"`
	FileKey  string `json:"file_key"`
}

func parsePostContent(rawContent string, mentions []rawMention) (string, []core.SourceFile) {
	post, ok := decodePostBody(rawContent)
	if !ok {
		return "[post]", nil
	}
	var lines []string
	if title := strings.TrimSpace(post.Title); title != "" {
		lines = append(lines, title)
	}
	var files []core.SourceFile
	for _, para := range post.Content {
		line, paraFiles := formatPostParagraph(para)
		if line != "" {
			lines = append(lines, line)
		}
		files = append(files, paraFiles...)
	}
	text := replaceMentionPlaceholders(strings.Join(lines, "\n"), mentions)
	if text == "" && len(files) > 0 {
		text = "[post]"
	}
	return text, files
}

func formatPostParagraph(para []postTextBlock) (string, []core.SourceFile) {
	var b strings.Builder
	var files []core.SourceFile
	for _, elem := range para {
		if file, ok := appendPostBlock(&b, elem); ok {
			files = append(files, file)
		}
	}
	return strings.TrimSpace(b.String()), files
}

func appendPostBlock(b *strings.Builder, elem postTextBlock) (core.SourceFile, bool) {
	switch strings.ToLower(strings.TrimSpace(elem.Tag)) {
	case "text", "md":
		b.WriteString(elem.Text)
	case "a":
		b.WriteString(formatPostLink(elem.Text, elem.Href))
	case "at":
		if label := cmp.Or(strings.TrimSpace(elem.UserName), strings.TrimSpace(elem.UserID)); label != "" {
			b.WriteString("@" + strings.TrimPrefix(label, "@"))
		}
	case "img":
		if key := strings.TrimSpace(elem.ImageKey); isValidID(key) {
			return core.SourceFile{
				ID:   "image:" + key,
				Name: wire.SafeFileName(key + ".png"),
				Type: "image/png",
			}, true
		}
	case "media":
		if key := strings.TrimSpace(elem.FileKey); isValidID(key) {
			return core.SourceFile{
				ID:   "file:" + key,
				Name: wire.SafeFileName(key),
				Type: "application/octet-stream",
			}, true
		}
	}
	return core.SourceFile{}, false
}

func formatPostLink(rawText, rawHref string) string {
	t := strings.TrimSpace(rawText)
	h := strings.TrimSpace(rawHref)
	switch {
	case t != "" && h != "" && t != h:
		return t + " (" + h + ")"
	case t != "":
		return t
	default:
		return h
	}
}

func decodePostBody(rawContent string) (postLocaleBody, bool) {
	var rawMap map[string]json.RawMessage
	if json.Unmarshal([]byte(rawContent), &rawMap) != nil || len(rawMap) == 0 {
		return postLocaleBody{}, false
	}
	if _, hasContent := rawMap["content"]; hasContent {
		var direct postLocaleBody
		if json.Unmarshal([]byte(rawContent), &direct) == nil {
			return direct, true
		}
	}
	if _, hasTitle := rawMap["title"]; hasTitle {
		var direct postLocaleBody
		if json.Unmarshal([]byte(rawContent), &direct) == nil {
			return direct, true
		}
	}
	for _, preferred := range []string{"en_us", "zh_cn", "ja_jp"} {
		if encoded, exists := rawMap[preferred]; exists {
			var locale postLocaleBody
			if json.Unmarshal(encoded, &locale) == nil {
				return locale, true
			}
		}
	}
	keys := make([]string, 0, len(rawMap))
	for k := range rawMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		var locale postLocaleBody
		if json.Unmarshal(rawMap[k], &locale) == nil {
			return locale, true
		}
	}
	return postLocaleBody{}, false
}

func parseFileContent(rawContent string) (string, []core.SourceFile) {
	var body struct {
		FileKey  string `json:"file_key"`
		FileName string `json:"file_name"`
	}
	if json.Unmarshal([]byte(rawContent), &body) != nil {
		return "[file]", nil
	}
	key := strings.TrimSpace(body.FileKey)
	if !isValidID(key) {
		return "[file]", nil
	}
	name := wire.SafeFileName(cmp.Or(strings.TrimSpace(body.FileName), key))
	file := core.SourceFile{
		ID:   "file:" + key,
		Name: name,
		Type: mimeFromName(name, "application/octet-stream"),
	}
	return "[file: " + name + "]", []core.SourceFile{file}
}

func parseImageContent(rawContent string) (string, []core.SourceFile) {
	var body struct {
		ImageKey string `json:"image_key"`
	}
	if json.Unmarshal([]byte(rawContent), &body) != nil {
		return "[image]", nil
	}
	key := strings.TrimSpace(body.ImageKey)
	if !isValidID(key) {
		return "[image]", nil
	}
	file := core.SourceFile{
		ID:   "image:" + key,
		Name: wire.SafeFileName(key + ".png"),
		Type: "image/png",
	}
	return "[image]", []core.SourceFile{file}
}

func parseAudioContent(rawContent string) (string, []core.SourceFile) {
	var body struct {
		FileKey string `json:"file_key"`
	}
	if json.Unmarshal([]byte(rawContent), &body) != nil {
		return "[audio]", nil
	}
	key := strings.TrimSpace(body.FileKey)
	if !isValidID(key) {
		return "[audio]", nil
	}
	file := core.SourceFile{
		ID:   "file:" + key,
		Name: wire.SafeFileName(key + ".opus"),
		Type: "audio/opus",
	}
	return "[audio]", []core.SourceFile{file}
}

func parseMediaContent(rawContent string) (string, []core.SourceFile) {
	var body struct {
		FileKey  string `json:"file_key"`
		FileName string `json:"file_name"`
	}
	if json.Unmarshal([]byte(rawContent), &body) != nil {
		return "[media]", nil
	}
	key := strings.TrimSpace(body.FileKey)
	if !isValidID(key) {
		return "[media]", nil
	}
	name := wire.SafeFileName(cmp.Or(strings.TrimSpace(body.FileName), key+".mp4"))
	file := core.SourceFile{
		ID:   "file:" + key,
		Name: name,
		Type: mimeFromName(name, "video/mp4"),
	}
	return "[media: " + name + "]", []core.SourceFile{file}
}

func parseInteractiveContent(rawContent string) string {
	var card struct {
		Title  string `json:"title"`
		Header struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
		} `json:"header"`
	}
	if json.Unmarshal([]byte(rawContent), &card) == nil {
		if title := cmp.Or(strings.TrimSpace(card.Header.Title.Content), strings.TrimSpace(card.Title)); title != "" {
			return "[interactive: " + title + "]"
		}
	}
	return "[interactive card]"
}

func mimeFromName(name, fallback string) string {
	if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
		if guessed := mime.TypeByExtension(ext); guessed != "" {
			mediaType, _, err := mime.ParseMediaType(guessed)
			if err == nil && mediaType != "" {
				return mediaType
			}
		}
	}
	return fallback
}
