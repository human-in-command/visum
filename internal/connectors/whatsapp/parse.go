// Pure parsing of GOWA payloads into core values (messages, channels, members, attachments, instants), with no
// network call and no clock.

package whatsapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
		if isAllDigits(s) {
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

func decodeJSONValue(body []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, false
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return out, true
}

func extractResults(body []byte) ([]map[string]any, *listPagination) {
	decoded, ok := decodeJSONValue(body)
	if !ok {
		return nil, nil
	}
	if list, isList := decoded.([]any); isList {
		return toObjectSlice(list), nil
	}
	obj, isObj := decoded.(map[string]any)
	if !isObj {
		return nil, nil
	}
	if res, hasRes := obj["results"]; hasRes {
		if resObj, ok := res.(map[string]any); ok {
			pag := parsePagination(resObj["pagination"])
			if data, ok := resObj["data"].([]any); ok {
				return toObjectSlice(data), pag
			}
			return nil, pag
		}
		if resList, ok := res.([]any); ok {
			return toObjectSlice(resList), nil
		}
	}
	if data, ok := obj["data"].([]any); ok {
		return toObjectSlice(data), parsePagination(obj["pagination"])
	}
	return nil, nil
}

func resultsObject(body []byte) (map[string]any, bool) {
	decoded, ok := decodeJSONValue(body)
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
		Total:  intField(m["total"]),
		Limit:  intField(m["limit"]),
		Offset: intField(m["offset"]),
	}
}

func toObjectSlice(items []any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func safeFileName(name string) string {
	clean := strings.ReplaceAll(name, "\x00", "")
	clean = strings.ReplaceAll(clean, "\\", "/")
	clean = path.Base(clean)
	clean = controlCharsRe.ReplaceAllString(clean, "_")
	clean = strings.TrimSpace(clean)
	clean = strings.TrimLeft(clean, ".")
	if clean == "" || clean == "/" {
		return "attachment"
	}
	return clean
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
	rawID := firstField(item, "jid", "lid")
	jid := normalizeJID(stringField(rawID))
	phone := explicitPhone(item["phone_number"])
	if phone == "" {
		phone = phoneFromJID(jid)
	}
	display := strings.TrimSpace(stringField(item["display_name"]))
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
	mediaType := strings.ToLower(strings.TrimSpace(stringField(raw["media_type"])))
	media, _ := raw["media"].(map[string]any)
	filename := stringField(raw["filename"])
	if filename == "" && media != nil {
		filename = stringField(media["filename"])
	}
	sizeVal := firstNonNil(raw["file_length"], mapField(media, "file_length"), mapField(media, "size"))
	if mediaType == "" && filename == "" && isZeroOrEmpty(sizeVal) {
		return core.SourceFile{}, false
	}
	size := int64(0)
	if parsed := int64Field(sizeVal); parsed != nil && *parsed > 0 {
		size = *parsed
	}
	name := safeFileName(filename)
	guessedFor := name
	if filename == "" {
		prefix := mediaType
		if prefix == "" {
			prefix = "media"
		}
		name = safeFileName(prefix + "-" + msgID)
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
	if direct := stringField(firstField(raw, "replied_to_id", "reply_to_id", "quoted_message_id")); direct != "" {
		return RefPrefix + ":" + strings.TrimPrefix(direct, RefPrefix+":")
	}
	meta := raw["context_metadata"]
	var obj map[string]any
	switch v := meta.(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			if decoded, ok := decodeJSONValue([]byte(v)); ok {
				obj, _ = decoded.(map[string]any)
			}
		}
	case map[string]any:
		obj = v
	}
	if obj != nil {
		if rid := stringField(firstField(obj, "replied_to_id", "reply_to_id")); rid != "" {
			return RefPrefix + ":" + strings.TrimPrefix(rid, RefPrefix+":")
		}
	}
	return ""
}

func parseMessage(raw map[string]any, fallbackChatJID string) (core.SourceMessage, bool) {
	if raw == nil {
		return core.SourceMessage{}, false
	}
	rawID := stringField(firstField(raw, "id", "message_id"))
	if rawID == "" {
		return core.SourceMessage{}, false
	}
	chatRaw := fallbackChatJID
	if chatRaw == "" {
		chatRaw = stringField(firstField(raw, "chat_jid", "chatJid", "jid"))
	}
	chatJID := normalizeJID(chatRaw)
	if chatJID == "" || isIgnoredJID(chatJID) {
		return core.SourceMessage{}, false
	}
	if strings.EqualFold(strings.TrimSpace(stringField(raw["media_type"])), "call") {
		return core.SourceMessage{}, false
	}
	senderJID := normalizeJID(stringField(firstField(raw, "sender_jid", "senderJid", "sender", "from_jid", "auteur_jid"))) //nolint:misspell // legacy payload field alias shared with Python
	if senderJID == "status@broadcast" {
		return core.SourceMessage{}, false
	}
	receivedAt := parseInstantISO(firstField(raw, "timestamp", "created_at", "time", "date"))
	if receivedAt == "" {
		return core.SourceMessage{}, false
	}
	fromOwner := boolField(firstField(raw, "is_from_me", "from_me", "isFromMe"))
	phone := explicitPhone(firstField(raw, "sender_phone", "phone_number", "sender_phone_number"))
	if phone == "" {
		phone = phoneFromJID(senderJID)
	}
	name := stringField(firstField(raw, "sender_display_name", "senderDisplayName", "pushname", "sender_name"))
	if name == "" {
		name = jidLocal(senderJID)
	}
	body := truncateRunes(rawStringField(firstField(raw, "content", "message", "text", "body")), core.SourceBodyMaxRunes)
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

func mergeMembers(groups ...[]core.SourcePerson) []core.SourcePerson {
	seen := map[string]bool{}
	out := []core.SourcePerson{}
	for _, group := range groups {
		for _, member := range group {
			key := memberKey(member)
			if key != "" && seen[key] {
				continue
			}
			if key != "" {
				seen[key] = true
			}
			out = append(out, member)
		}
	}
	return out
}

func memberKey(m core.SourcePerson) string {
	for _, key := range []string{m.MessagingID, m.Phone, m.AccountID, m.Mail} {
		if key != "" {
			return key
		}
	}
	return ""
}

func parseChannel(raw map[string]any, messages []core.SourceMessage) (core.SourceChannel, bool) {
	if raw == nil {
		return core.SourceChannel{}, false
	}
	jid := normalizeJID(stringField(firstField(raw, "jid", "chat_jid", "id")))
	if jid == "" || isIgnoredJID(jid) {
		return core.SourceChannel{}, false
	}
	title := stringField(firstField(raw, "name", "display_name", "title"))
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

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for index := range s {
		if count == maxRunes {
			return s[:index]
		}
		count++
	}
	return s
}
