// Pure mapping between Google Messages protobuf payloads (gmproto) and the bridge REST wire types.
// Performs zero network, disk, or clock I/O.
package bridge

import (
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

// MediaDescriptor holds server-side attachment decryption metadata kept in memory only.
// Decryption keys are never serialized into REST responses or logs.
type MediaDescriptor struct {
	ConversationID         string
	MessageID              string
	PartID                 string
	ActionMessageID        string
	MediaID                string
	DecryptionKey          []byte
	ThumbnailMediaID       string
	ThumbnailDecryptionKey []byte
	InlineData             []byte
	Filename               string
	MimeType               string
	Size                   int64
}

// MediaKey uniquely identifies one cached attachment descriptor.
type MediaKey struct {
	ConversationID string
	MessageID      string
	PartID         string
}

// FormatMicrosUTC formats a Google Messages microsecond epoch timestamp as UTC RFC3339.
func FormatMicrosUTC(us int64) string {
	if us <= 0 {
		return ""
	}
	return time.UnixMicro(us).UTC().Format(time.RFC3339)
}

// SanitizeFilename strips directory traversal, path separators, NULs, control characters, and leading dots.
func SanitizeFilename(name string) string {
	cleaned := strings.ReplaceAll(name, "\x00", "")
	cleaned = strings.ReplaceAll(cleaned, "\\", "/")
	cleaned = path.Base(cleaned)
	var b strings.Builder
	b.Grow(len(cleaned))
	for _, r := range cleaned {
		switch {
		case r < 0x20 || r == 0x7f || r == '"' || r == ';' || r == '/' || r == '\\':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	for {
		next := strings.TrimLeft(strings.TrimSpace(out), ".")
		if next == out {
			break
		}
		out = next
	}
	if out == "" || out == "." || out == ".." || strings.Trim(out, "_") == "" {
		return "attachment"
	}
	return out
}

// SanitizeASCIIFilename returns a header-safe ASCII filename for Content-Disposition.
func SanitizeASCIIFilename(name string) string {
	safe := SanitizeFilename(name)
	var b strings.Builder
	b.Grow(len(safe))
	for i := 0; i < len(safe); i++ {
		c := safe[i]
		if c >= 0x20 && c <= 0x7e && c != '"' && c != '\\' && c != ';' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "attachment"
	}
	return out
}

// ConversationProtocolString maps gmproto.ConversationType to the REST protocol string.
func ConversationProtocolString(t gmproto.ConversationType) string {
	switch t {
	case gmproto.ConversationType_SMS:
		return "sms"
	case gmproto.ConversationType_RCS:
		return "rcs"
	case gmproto.ConversationType_UNKNOWN_CONVERSATION_TYPE:
		return "unknown"
	default:
		return "unknown"
	}
}

// ConversationStatusString maps gmproto.ConversationStatus to the REST status string.
func ConversationStatusString(s gmproto.ConversationStatus) string {
	switch s {
	case gmproto.ConversationStatus_ACTIVE:
		return "active"
	case gmproto.ConversationStatus_ARCHIVED:
		return "archived"
	case gmproto.ConversationStatus_DELETED:
		return "deleted"
	case gmproto.ConversationStatus_KEEP_ARCHIVED:
		return "keep_archived"
	case gmproto.ConversationStatus_SPAM_FOLDER:
		return "spam"
	case gmproto.ConversationStatus_BLOCKED_FOLDER:
		return "blocked"
	case gmproto.ConversationStatus_CROSS_COUNTRY_FOLDER:
		return "cross_country"
	case gmproto.ConversationStatus_TRASH_FOLDER:
		return "trash"
	case gmproto.ConversationStatus_UNKNOWN_CONVERSATION_STATUS:
		return "unknown"
	default:
		return "unknown"
	}
}

// MessageProtocolString maps Google Messages' numeric message type to the REST protocol string.
func MessageProtocolString(t int64) string {
	switch t {
	case 1:
		return "sms"
	case 2, 3:
		return "mms"
	case 4:
		return "rcs"
	default:
		return "unknown"
	}
}

// MapParticipant converts one gmproto.Participant to its REST representation.
func MapParticipant(p *gmproto.Participant) Participant {
	if p == nil {
		return Participant{}
	}
	idInfo := p.GetID()
	name := strings.TrimSpace(p.GetFullName())
	first := strings.TrimSpace(p.GetFirstName())
	if name == "" {
		name = first
	}
	idType := "unknown"
	if idInfo != nil {
		idType = strings.ToLower(idInfo.GetType().String())
	}
	return Participant{
		ID:              idInfo.GetParticipantID(),
		Number:          idInfo.GetNumber(),
		FormattedNumber: p.GetFormattedNumber(),
		IdentifierType:  idType,
		Name:            name,
		FirstName:       first,
		IsMe:            p.GetIsMe(),
		IsVisible:       p.GetIsVisible(),
		ContactID:       p.GetContactID(),
		SIMNumber:       p.GetSimPayload().GetSIMNumber(),
	}
}

// MapConversation converts one gmproto.Conversation to its REST representation.
// Latest-message preview text is intentionally omitted so callers always read messages at the source.
func MapConversation(conv *gmproto.Conversation) Chat {
	if conv == nil {
		return Chat{Participants: []Participant{}}
	}
	convID := conv.GetConversationID()
	if convID == "" {
		convID = conv.GetSomeKindOfGroupID().GetConversationID()
	}
	latestID := conv.GetLatestMessageID()
	if latestID == "" {
		latestID = conv.GetLatestMessageAnotherID().GetMessageID()
	}
	participants := make([]Participant, 0, len(conv.GetParticipants()))
	for _, p := range conv.GetParticipants() {
		if p != nil {
			participants = append(participants, MapParticipant(p))
		}
	}
	lastTS := conv.GetLastMessageTimestamp()
	return Chat{
		ID:                    convID,
		Name:                  conv.GetName(),
		IsGroup:               conv.GetIsGroupChat(),
		Protocol:              ConversationProtocolString(conv.GetType()),
		Status:                ConversationStatusString(conv.GetStatus()),
		ReadOnly:              conv.GetReadOnly(),
		Unread:                conv.GetUnread(),
		Pinned:                conv.GetPinned(),
		LastMessageID:         latestID,
		LastMessageTimestamp:  FormatMicrosUTC(lastTS),
		LastMessageTimestampU: lastTS,
		MarkedUnreadTimestamp: FormatMicrosUTC(conv.GetMarkedUnreadTimestamp()),
		DefaultOutgoingID:     conv.GetDefaultOutgoingID(),
		Participants:          participants,
	}
}

func resolveSenderParticipant(msg *gmproto.Message, conv *gmproto.Conversation) *gmproto.Participant {
	if sp := msg.GetSenderParticipant(); sp != nil {
		return sp
	}
	pid := msg.GetParticipantID()
	if pid == "" || conv == nil {
		return nil
	}
	var matched *gmproto.Participant
	for _, p := range conv.GetParticipants() {
		if p != nil && p.GetID().GetParticipantID() == pid {
			matched = p
			if p.GetIsVisible() {
				return p
			}
		}
	}
	if matched == nil {
		return nil
	}
	if num := matched.GetID().GetNumber(); num != "" {
		for _, p := range conv.GetParticipants() {
			if p != nil && p.GetIsVisible() && p.GetID().GetNumber() == num {
				return p
			}
		}
	}
	return matched
}

func resolveMediaMIME(mc *gmproto.MediaContent) string {
	if mt, ok := libgm.FormatToMediaType[mc.GetFormat()]; ok && mt.Format != "" {
		return mt.Format
	}
	if raw := strings.TrimSpace(mc.GetMimeType()); raw != "" {
		return raw
	}
	return "application/octet-stream"
}

func resolveMediaFilename(mc *gmproto.MediaContent, idx int) string {
	if raw := strings.TrimSpace(mc.GetMediaName()); raw != "" {
		return SanitizeFilename(raw)
	}
	ext := ""
	if mt, ok := libgm.FormatToMediaType[mc.GetFormat()]; ok && mt.Extension != "" {
		ext = "." + mt.Extension
	}
	return fmt.Sprintf("attachment-%d%s", idx, ext)
}

func safePartID(actionMessageID, msgID string, idx int) string {
	raw := strings.TrimSpace(actionMessageID)
	if raw == "" {
		if msgID != "" {
			return fmt.Sprintf("part-%s-%d", msgID, idx)
		}
		return fmt.Sprintf("part-%d", idx)
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch {
		case r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == ' ' || r == ':':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	cleaned := b.String()
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.Trim(cleaned, "_") == "" {
		return fmt.Sprintf("part-%d", idx)
	}
	return cleaned
}

// MapMessage converts one gmproto.Message to its REST representation plus server-side media descriptors.
func MapMessage(msg *gmproto.Message, fallbackConvID string, conv *gmproto.Conversation) (Message, []MediaDescriptor) {
	if msg == nil {
		return Message{Attachments: []Attachment{}, Reactions: []Reaction{}}, nil
	}
	msgID := msg.GetMessageID()
	if msgID == "" {
		msgID = msg.GetAnotherMessageID().GetMessageID()
	}
	convID := msg.GetConversationID()
	if convID == "" {
		convID = msg.GetSomeKindOfGroupID().GetConversationID()
	}
	if convID == "" {
		convID = fallbackConvID
	}

	statusEnum := msg.GetMessageStatus().GetStatus()
	statusName := statusEnum.String()
	direction := "unknown"
	var isFromMe, isTombstone, isDeleted bool
	switch {
	case statusEnum >= 1 && statusEnum < 100:
		direction = "outgoing"
		isFromMe = true
	case statusEnum >= 100 && statusEnum < 200:
		direction = "incoming"
	case statusEnum >= 200 && statusEnum < 300:
		direction = "system"
		isTombstone = true
	case statusEnum == gmproto.MessageStatusType_MESSAGE_DELETED:
		direction = "deleted"
		isDeleted = true
	}

	sender := resolveSenderParticipant(msg, conv)
	senderPID := msg.GetParticipantID()
	var senderNum, senderFmt, senderType, senderName string
	if sender != nil {
		if senderPID == "" {
			senderPID = sender.GetID().GetParticipantID()
		}
		senderNum = sender.GetID().GetNumber()
		senderFmt = sender.GetFormattedNumber()
		if sender.GetID() != nil {
			senderType = strings.ToLower(sender.GetID().GetType().String())
		}
		senderName = strings.TrimSpace(sender.GetFullName())
		if senderName == "" {
			senderName = strings.TrimSpace(sender.GetFirstName())
		}
		if direction == "unknown" && sender.GetIsMe() {
			isFromMe = true
		}
	}

	var textParts []string
	attachments := make([]Attachment, 0)
	var descriptors []MediaDescriptor

	addMedia := func(mc *gmproto.MediaContent, actionID string, idx int) {
		if mc == nil {
			return
		}
		partID := safePartID(actionID, msgID, idx)
		mimeType := resolveMediaMIME(mc)
		filename := resolveMediaFilename(mc, idx)
		available := mc.GetMediaID() != "" || mc.GetThumbnailMediaID() != "" || len(mc.GetMediaData()) > 0
		thumbOnly := mc.GetMediaID() == "" && mc.GetThumbnailMediaID() != ""
		downloadPath := fmt.Sprintf("/chats/%s/messages/%s/attachments/%s",
			url.PathEscape(convID), url.PathEscape(msgID), url.PathEscape(partID))
		att := Attachment{
			ID:              partID,
			Filename:        filename,
			MimeType:        mimeType,
			Size:            mc.GetSize(),
			Available:       available,
			IsThumbnailOnly: thumbOnly,
			DownloadPath:    downloadPath,
		}
		if dims := mc.GetDimensions(); dims != nil {
			att.Width = dims.GetWidth()
			att.Height = dims.GetHeight()
		}
		attachments = append(attachments, att)
		descriptors = append(descriptors, MediaDescriptor{
			ConversationID:         convID,
			MessageID:              msgID,
			PartID:                 partID,
			ActionMessageID:        strings.TrimSpace(actionID),
			MediaID:                mc.GetMediaID(),
			DecryptionKey:          append([]byte(nil), mc.GetDecryptionKey()...),
			ThumbnailMediaID:       mc.GetThumbnailMediaID(),
			ThumbnailDecryptionKey: append([]byte(nil), mc.GetThumbnailDecryptionKey()...),
			InlineData:             append([]byte(nil), mc.GetMediaData()...),
			Filename:               filename,
			MimeType:               mimeType,
			Size:                   mc.GetSize(),
		})
	}

	for idx, info := range msg.GetMessageInfo() {
		if info == nil {
			continue
		}
		switch data := info.GetData().(type) {
		case *gmproto.MessageInfo_MessageContent:
			if t := data.MessageContent.GetContent(); t != "" {
				textParts = append(textParts, t)
			}
		case *gmproto.MessageInfo_MediaContent:
			addMedia(data.MediaContent, info.GetActionMessageID(), idx)
		case *gmproto.MessageInfo_LocationContent:
			if t := data.LocationContent.GetMessageContent().GetContent(); t != "" {
				textParts = append(textParts, t)
			}
			if mc := data.LocationContent.GetMediaContent(); mc != nil {
				addMedia(mc, info.GetActionMessageID(), idx)
			}
		}
	}

	reactions := make([]Reaction, 0, len(msg.GetReactions()))
	for _, r := range msg.GetReactions() {
		if r == nil {
			continue
		}
		emoji := strings.TrimSpace(r.GetData().GetUnicode())
		if emoji == "" && r.GetData().GetType() != gmproto.EmojiType_REACTION_TYPE_UNSPECIFIED {
			emoji = strings.ToLower(r.GetData().GetType().String())
		}
		pids := make([]string, len(r.GetParticipantIDs()))
		copy(pids, r.GetParticipantIDs())
		reactions = append(reactions, Reaction{
			Emoji:          emoji,
			ParticipantIDs: pids,
		})
	}

	var lp *LinkPreview
	if rawLP := msg.GetLinkPreview(); rawLP != nil && rawLP.GetURL() != "" {
		lp = &LinkPreview{
			URL:         rawLP.GetURL(),
			Title:       rawLP.GetTitle(),
			Description: rawLP.GetDescription(),
			Domain:      rawLP.GetDomain(),
		}
	}

	tsUS := msg.GetTimestamp()
	return Message{
		ID:                    msgID,
		ConversationID:        convID,
		TmpID:                 msg.GetTmpID(),
		Timestamp:             FormatMicrosUTC(tsUS),
		TimestampUS:           tsUS,
		Protocol:              MessageProtocolString(msg.GetType()),
		Direction:             direction,
		IsFromMe:              isFromMe,
		IsTombstone:           isTombstone,
		IsDeleted:             isDeleted,
		Status:                statusName,
		SenderParticipantID:   senderPID,
		SenderNumber:          senderNum,
		SenderFormattedNumber: senderFmt,
		SenderIdentifierType:  senderType,
		SenderName:            senderName,
		Subject:               msg.GetSubject(),
		Text:                  strings.Join(textParts, "\n"),
		ReplyToID:             msg.GetReplyMessage().GetMessageID(),
		Attachments:           attachments,
		Reactions:             reactions,
		LinkPreview:           lp,
	}, descriptors
}

// MapSettings extracts SIM metadata and optional IsDefaultSMSApp from a Settings event.
func MapSettings(s *gmproto.Settings) ([]SIMInfo, *bool) {
	if s == nil {
		return []SIMInfo{}, nil
	}
	sims := make([]SIMInfo, 0, len(s.GetSIMCards()))
	for _, card := range s.GetSIMCards() {
		if card == nil {
			continue
		}
		sd := card.GetSIMData()
		phone := strings.TrimSpace(sd.GetInternationalPhoneNumber())
		formatted := strings.TrimSpace(sd.GetFormattedPhoneNumber())
		if phone == "" {
			phone = formatted
		}
		sims = append(sims, SIMInfo{
			ParticipantID:   card.GetSIMParticipant().GetID(),
			PhoneNumber:     phone,
			FormattedNumber: formatted,
			RCSEnabled:      card.GetRCSChats().GetEnabled(),
			IsDefault:       sd.GetBool1(),
			SIMNumber:       sd.GetSIMPayload().GetSIMNumber(),
		})
	}
	sort.Slice(sims, func(i, j int) bool {
		return sims[i].ParticipantID < sims[j].ParticipantID
	})
	var isDefaultSMS *bool
	if rcs := s.GetRCSSettings(); rcs != nil && rcs.IsDefaultSMSApp != nil {
		v := *rcs.IsDefaultSMSApp
		isDefaultSMS = &v
	}
	return sims, isDefaultSMS
}
