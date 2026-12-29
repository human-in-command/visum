package gmessages

import (
	"cmp"
	"mime"
	"path"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func attachmentName(filename any, partID string) string {
	if wire.String(filename) == "" {
		return wire.SafeFileName("attachment-" + wire.SafeFileName(partID))
	}
	return wire.SafeFileName(wire.String(filename))
}

func attachmentType(mimeType any, name string) string {
	if declared := wire.String(mimeType); declared != "" {
		return declared
	}
	if guessed := mime.TypeByExtension(strings.ToLower(path.Ext(name))); guessed != "" {
		media, _, _ := strings.Cut(guessed, ";")
		return strings.TrimSpace(media)
	}
	return "application/octet-stream"
}

func attachmentFiles(raw map[string]any, convID, msgID string) []core.SourceFile {
	list, _ := raw["attachments"].([]any)
	var files []core.SourceFile
	for _, att := range wire.ToObjects(list) {
		partID := wire.String(att["id"])
		if partID == "" {
			continue
		}
		var size int64
		if n := wire.Int64(att["size"]); n != nil && *n > 0 {
			size = *n
		}
		name := attachmentName(att["filename"], partID)
		files = append(files, core.SourceFile{
			ID:   convID + "::" + msgID + "::" + partID,
			Name: name,
			Type: attachmentType(att["mime_type"], name),
			Size: size,
		})
	}
	return files
}

// sender is who wrote a message, and whether that is the owner: told by the identity of the participant, never by a name.
func (p phoneReader) sender(raw, chat map[string]any, direction string) (core.SourcePerson, bool) {
	senderID := cleanText(raw["sender_participant_id"])
	fromOwner := wire.Bool(raw["is_from_me"]) || direction == "outgoing" ||
		(senderID != "" && slices.Contains(ownerParticipantIDs(chat), senderID))
	number, formatted, kind := raw["sender_number"], raw["sender_formatted_number"], raw["sender_identifier_type"]
	if senderID != "" && chat != nil {
		if found := p.matchingParticipants(chatParticipants(chat), senderID, "", ""); len(found) > 0 {
			first := found[0]
			if cleanText(number) == "" && cleanText(formatted) == "" {
				number, formatted = first["number"], first["formatted_number"]
			}
			if t := strings.ToLower(wire.String(kind)); t == "" || t == "unknown" {
				if own := wire.String(first["identifier_type"]); own != "" {
					kind = own
				}
			}
		}
	}
	phone, id := "", ""
	if fromOwner || !isAutomatedChat(chat) {
		phone = p.participantPhone(number, formatted, kind)
		if phone == "" {
			id = p.fallbackIdentifier(number, formatted, kind)
		}
	}
	name := p.resolveName(nameQuery{
		direct: []any{raw["sender_name"]}, phone: phone, number: wire.RawString(number),
		formatted: wire.RawString(formatted), participID: senderID, isOwner: fromOwner, chat: chat,
	})
	return core.SourcePerson{Name: name, Phone: phone, MessagingID: messagingID(cmp.Or(phone, id))}, fromOwner
}

func (p phoneReader) message(raw, chat map[string]any, conversationID string) (core.SourceMessage, bool) {
	if raw == nil || wire.Bool(raw["is_tombstone"]) || wire.Bool(raw["is_deleted"]) {
		return core.SourceMessage{}, false
	}
	direction := strings.ToLower(wire.String(raw["direction"]))
	if direction == "system" || direction == "deleted" {
		return core.SourceMessage{}, false
	}
	msgID := withoutPrefix(raw["id"])
	convID := withoutPrefix(wire.FirstNonNil(nonEmpty(conversationID), nonEmpty(wire.String(raw["conversation_id"])),
		chat["id"]))
	if msgID == "" || convID == "" || (chat != nil && isIgnoredChat(chat)) {
		return core.SourceMessage{}, false
	}
	receivedAt := instantISO(raw["timestamp"], raw["timestamp_us"])
	if receivedAt == "" {
		return core.SourceMessage{}, false
	}
	author, fromOwner := p.sender(raw, chat, direction)
	files := attachmentFiles(raw, convID, msgID)
	channel := RefPrefix + ":" + convID
	msg := core.SourceMessage{
		ChannelRef:      channel,
		Ref:             RefPrefix + ":" + msgID,
		ConversationRef: channel,
		Author:          author,
		FromOwner:       fromOwner,
		ReceivedAt:      receivedAt,
		Subject:         wire.String(raw["subject"]),
		Body:            wire.TruncateRunes(wire.RawString(raw["text"]), core.SourceBodyMaxRunes),
		HasAttachments:  len(files) > 0,
		Attachments:     files,
		Read:            messageReadState(raw, receivedAt, fromOwner, chat),
	}
	if reply := messageRef(raw["reply_to_id"]); reply != "" {
		msg.ReplyToRef = reply
	}
	return msg, true
}

func boolPtr(v bool) *bool { return &v }

// The read state: true, false, or nil when unknown.
func messageReadState(raw map[string]any, receivedAt string, fromOwner bool, chat map[string]any) *bool {
	if fromOwner {
		return boolPtr(true)
	}
	status := strings.ToUpper(wire.String(raw["status"]))
	if unread, hasUnread := chatUnread(chat); hasUnread {
		if !unread {
			return boolPtr(true)
		}
		markedAt := instantISO(chat["marked_unread_timestamp"], nil)
		msgID := wire.String(raw["id"])
		lastID := wire.String(chat["last_message_id"])
		if markedAt != "" && ((lastID != "" && msgID == lastID) || (receivedAt != "" && receivedAt >= markedAt)) {
			return boolPtr(false)
		}
		return boolPtr(status == "INCOMING_DISPLAYED")
	}
	if status == "INCOMING_DISPLAYED" {
		return boolPtr(true)
	}
	if strings.HasPrefix(status, "INCOMING_") {
		return boolPtr(false)
	}
	return nil
}

func chatUnread(chat map[string]any) (bool, bool) {
	if chat == nil {
		return false, false
	}
	v, ok := chat["unread"].(bool)
	return v, ok
}

func nonEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (p phoneReader) normalizeMessages(raws []map[string]any, chat map[string]any, conversationID string) []core.SourceMessage {
	out := make([]core.SourceMessage, 0, len(raws))
	for _, raw := range raws {
		if msg, ok := p.message(raw, chat, conversationID); ok {
			out = append(out, msg)
		}
	}
	slices.SortStableFunc(out, func(a, b core.SourceMessage) int {
		if c := strings.Compare(a.ReceivedAt, b.ReceivedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Ref, b.Ref)
	})
	return out
}
