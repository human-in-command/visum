package whatsapp

import (
	"encoding/json"
	"errors"
	"math"
	"mime"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

var (
	controlCharsRe = regexp.MustCompile(`[\x00-\x1f\x7f]+`)
	windowsDriveRe = regexp.MustCompile(`^[A-Za-z]:`)
	errUnsafePath  = errors.New("unsafe file path")
	mediaMIMETypes = map[string]string{
		"image":    "image/jpeg",
		"video":    "video/mp4",
		"audio":    "audio/ogg",
		"document": "application/octet-stream",
		"sticker":  "image/webp",
	}
	fallbackExtMIME = map[string]string{
		".ogg":  "audio/ogg",
		".opus": "audio/opus",
		".mp3":  "audio/mpeg",
		".m4a":  "audio/mp4",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".png":  "image/png",
		".webp": "image/webp",
		".mp4":  "video/mp4",
		".pdf":  "application/pdf",
	}
)

type listPagination struct {
	Total  *int
	Limit  *int
	Offset *int
}

func parseInstantISO(raw any) string {
	switch v := raw.(type) {
	case nil, bool:
		return ""
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return ""
		}
		return unixInstantISO(f)
	case float64:
		return unixInstantISO(v)
	case int64:
		return unixInstantISO(float64(v))
	case int:
		return unixInstantISO(float64(v))
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return ""
		}
		if wire.IsAllDigits(s) {
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return ""
			}
			return unixInstantISO(float64(n))
		}
		t, err := core.ParseUTC(s)
		if err != nil {
			return ""
		}
		return core.ToUTCISO(t)
	default:
		return ""
	}
}

func unixInstantISO(seconds float64) string {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return ""
	}
	if seconds > 1e11 {
		seconds /= 1000.0
	}
	if seconds < -62135596800 || seconds > 253402300799 {
		return ""
	}
	sec := int64(math.Floor(seconds))
	t := time.Unix(sec, 0).UTC()
	return core.ToUTCISO(t)
}

func extractResults(body []byte) ([]map[string]any, *listPagination, bool) {
	decoded, ok := wire.DecodeJSON(body)
	if !ok {
		return nil, nil, false
	}
	obj, isObj := decoded.(map[string]any)
	if !isObj {
		items, ok := listItems(decoded)
		return items, nil, ok
	}
	if res, has := obj["results"]; has {
		if resObj, isResObj := res.(map[string]any); isResObj {
			return listFromData(resObj)
		}
		if items, ok := listItems(res); ok {
			return items, nil, true
		}
	}
	return listFromData(obj)
}

func listFromData(container map[string]any) ([]map[string]any, *listPagination, bool) {
	data, present := container["data"]
	if !present {
		return nil, nil, false
	}
	items, ok := listItems(data)
	if !ok {
		return nil, nil, false
	}
	return items, parsePagination(container["pagination"]), true
}

func listItems(raw any) ([]map[string]any, bool) {
	switch typed := raw.(type) {
	case nil:
		return nil, true
	case []any:
		return wire.ToObjects(typed), true
	}
	return nil, false
}

func resultsObject(body []byte) (map[string]any, bool) {
	decoded, ok := wire.DecodeJSON(body)
	if !ok {
		return nil, false
	}
	obj, isObj := decoded.(map[string]any)
	if !isObj {
		return nil, false
	}
	if res, ok := obj["results"].(map[string]any); ok {
		return res, true
	}
	if _, ok := obj["message_id"].(string); ok {
		return obj, true
	}
	if _, ok := obj["pair_code"].(string); ok {
		return obj, true
	}
	return nil, false
}

func parsePagination(raw any) *listPagination {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	return &listPagination{
		Total:  wire.Int(m["total"]),
		Limit:  wire.Int(m["limit"]),
		Offset: wire.Int(m["offset"]),
	}
}

func mimeType(mediaType, filename string) string {
	if filename != "" {
		ext := strings.ToLower(path.Ext(filename))
		if ext != "" {
			if guessed := mime.TypeByExtension(ext); guessed != "" {
				mediaOnly, _, _ := strings.Cut(guessed, ";")
				return strings.TrimSpace(mediaOnly)
			}
			if fb, ok := fallbackExtMIME[ext]; ok {
				return fb
			}
		}
	}
	if mapped, ok := mediaMIMETypes[strings.ToLower(strings.TrimSpace(mediaType))]; ok {
		return mapped
	}
	return "application/octet-stream"
}

func safeServerPath(raw string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, '\x00') || controlCharsRe.MatchString(raw) {
		return "", errUnsafePath
	}
	s := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(s, "/") || windowsDriveRe.MatchString(s) {
		return "", errUnsafePath
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") ||
		strings.Contains("/"+cleaned+"/", "/../") {
		return "", errUnsafePath
	}
	return cleaned, nil
}

func memberFromJID(rawJID, name, explicitTel string) core.SourcePerson {
	jid := normalizeJID(rawJID)
	phone := explicitPhone(explicitTel)
	if phone == "" {
		phone = phoneFromJID(jid)
	}
	display := strings.TrimSpace(name)
	if display == "" {
		display = jidLocal(jid)
		if display == "" {
			display = jid
		}
	}
	return core.SourcePerson{
		Name:        display,
		Phone:       phone,
		MessagingID: messagingID(jid),
	}
}

func memberFromParticipant(item map[string]any) core.SourcePerson {
	if item == nil {
		return core.SourcePerson{}
	}
	rawID := wire.FirstField(item, "jid", "lid")
	jid := normalizeJID(wire.String(rawID))
	phone := explicitPhone(item["phone_number"])
	if phone == "" {
		phone = phoneFromJID(jid)
	}
	display := strings.TrimSpace(wire.String(item["display_name"]))
	if display == "" {
		display = jidLocal(jid)
	}
	return core.SourcePerson{
		Name:        display,
		Phone:       phone,
		MessagingID: messagingID(jid),
	}
}

func parseAttachment(raw map[string]any, chatJID, msgID string) (core.SourceFile, bool) {
	mediaType := strings.ToLower(strings.TrimSpace(wire.String(raw["media_type"])))
	media, _ := raw["media"].(map[string]any)
	filename := wire.String(raw["filename"])
	if filename == "" && media != nil {
		filename = wire.String(media["filename"])
	}
	sizeVal := wire.FirstNonNil(raw["file_length"], wire.MapField(media, "file_length"), wire.MapField(media, "size"))
	if mediaType == "" && filename == "" && wire.IsZeroOrEmpty(sizeVal) {
		return core.SourceFile{}, false
	}
	size := int64(0)
	if parsed := wire.Int64(sizeVal); parsed != nil && *parsed > 0 {
		size = *parsed
	}
	name := wire.SafeFileName(filename)
	guessedFor := name
	if filename == "" {
		prefix := mediaType
		if prefix == "" {
			prefix = "media"
		}
		name = wire.SafeFileName(prefix + "-" + msgID)
		guessedFor = ""
	}
	return core.SourceFile{
		ID:   chatJID + "::" + msgID,
		Name: name,
		Type: mimeType(mediaType, guessedFor),
		Size: size,
	}, true
}

func parseReplyTo(raw map[string]any) string {
	if direct := wire.String(wire.FirstField(raw, "replied_to_id", "reply_to_id", "quoted_message_id")); direct != "" {
		return RefPrefix + ":" + strings.TrimPrefix(direct, RefPrefix+":")
	}
	meta := raw["context_metadata"]
	var obj map[string]any
	switch v := meta.(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			if decoded, ok := wire.DecodeJSON([]byte(v)); ok {
				obj, _ = decoded.(map[string]any)
			}
		}
	case map[string]any:
		obj = v
	}
	if obj != nil {
		if rid := wire.String(wire.FirstField(obj, "replied_to_id", "reply_to_id")); rid != "" {
			return RefPrefix + ":" + strings.TrimPrefix(rid, RefPrefix+":")
		}
	}
	return ""
}

func parseMessage(raw map[string]any, fallbackChatJID string) (core.SourceMessage, bool) {
	if raw == nil {
		return core.SourceMessage{}, false
	}
	rawID := wire.String(wire.FirstField(raw, "id", "message_id"))
	if rawID == "" {
		return core.SourceMessage{}, false
	}
	chatRaw := fallbackChatJID
	if chatRaw == "" {
		chatRaw = wire.String(wire.FirstField(raw, "chat_jid", "chatJid", "jid"))
	}
	chatJID := normalizeJID(chatRaw)
	if chatJID == "" || isIgnoredJID(chatJID) {
		return core.SourceMessage{}, false
	}
	if strings.EqualFold(strings.TrimSpace(wire.String(raw["media_type"])), "call") {
		return core.SourceMessage{}, false
	}
	senderJID := normalizeJID(wire.String(wire.FirstField(raw, "sender_jid", "senderJid", "sender", "from_jid", "auteur_jid"))) //nolint:misspell // legacy payload field alias shared with Python
	if senderJID == "status@broadcast" {
		return core.SourceMessage{}, false
	}
	receivedAt := parseInstantISO(wire.FirstField(raw, "timestamp", "created_at", "time", "date"))
	if receivedAt == "" {
		return core.SourceMessage{}, false
	}
	fromOwner := wire.Bool(wire.FirstField(raw, "is_from_me", "from_me", "isFromMe"))
	phone := explicitPhone(wire.FirstField(raw, "sender_phone", "phone_number", "sender_phone_number"))
	if phone == "" {
		phone = phoneFromJID(senderJID)
	}
	name := wire.String(wire.FirstField(raw, "sender_display_name", "senderDisplayName", "pushname", "sender_name"))
	if name == "" {
		name = jidLocal(senderJID)
	}
	body := wire.TruncateRunes(wire.RawString(wire.FirstField(raw, "content", "message", "text", "body")), core.SourceBodyMaxRunes)
	var attachments []core.SourceFile
	if file, ok := parseAttachment(raw, chatJID, rawID); ok {
		attachments = []core.SourceFile{file}
	}
	channelRef := RefPrefix + ":" + chatJID
	return core.SourceMessage{
		ChannelRef:      channelRef,
		Ref:             RefPrefix + ":" + rawID,
		ConversationRef: channelRef,
		ReplyToRef:      parseReplyTo(raw),
		Author: core.SourcePerson{
			Name:        name,
			Phone:       phone,
			MessagingID: messagingID(senderJID),
		},
		FromOwner:      fromOwner,
		ReceivedAt:     receivedAt,
		Body:           body,
		HasAttachments: len(attachments) > 0,
		Attachments:    attachments,
		Reactions:      parseReactions(raw["reactions"]),
	}, true
}

func membersFromMessages(messages []core.SourceMessage) []core.SourcePerson {
	seen := make(map[string]bool, len(messages))
	out := make([]core.SourcePerson, 0, len(messages))
	for _, msg := range messages {
		key := msg.Author.MessagingID
		if key == "" {
			key = msg.Author.Phone
		}
		if key != "" && seen[key] {
			continue
		}
		if key != "" {
			seen[key] = true
		}
		out = append(out, msg.Author)
	}
	return out
}

func parseChannel(raw map[string]any, messages []core.SourceMessage) (core.SourceChannel, bool) {
	if raw == nil {
		return core.SourceChannel{}, false
	}
	jid := normalizeJID(wire.String(wire.FirstField(raw, "jid", "chat_jid", "id")))
	if jid == "" || isIgnoredJID(jid) {
		return core.SourceChannel{}, false
	}
	title := wire.String(wire.FirstField(raw, "name", "display_name", "title"))
	members := membersFromMessages(messages)
	kind := chatType(jid)
	if kind == core.ChannelTypeChat1a1 {
		counterpart := memberFromJID(jid, title, "")
		if !slices.ContainsFunc(members, func(m core.SourcePerson) bool {
			return m.MessagingID == counterpart.MessagingID
		}) {
			members = append(members, counterpart)
		}
	}
	if title == "" {
		ref := RefPrefix + ":" + jid
		for _, member := range members {
			if member.MessagingID == ref && member.Name != "" {
				title = member.Name
				break
			}
		}
	}
	if title == "" {
		title = jidLocal(jid)
	}
	return core.SourceChannel{
		Ref:     RefPrefix + ":" + jid,
		Type:    kind,
		Title:   title,
		Members: members,
	}, true
}
