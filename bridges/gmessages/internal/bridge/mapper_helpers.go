package bridge

import (
	"fmt"
	"net/url"
	"strings"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

type messageDirection struct {
	name        string
	isFromMe    bool
	isTombstone bool
	isDeleted   bool
}

type messageSender struct {
	participantID   string
	number          string
	formattedNumber string
	identifierType  string
	name            string
	isMe            bool
}

type messageContent struct {
	conversationID string
	messageID      string
	textParts      []string
	attachments    []Attachment
	descriptors    []MediaDescriptor
}

func messageIDs(msg *gmproto.Message, fallbackConvID string) (msgID, convID string) {
	msgID = msg.GetMessageID()
	if msgID == "" {
		msgID = msg.GetAnotherMessageID().GetMessageID()
	}
	convID = msg.GetConversationID()
	if convID == "" {
		convID = msg.GetSomeKindOfGroupID().GetConversationID()
	}
	if convID == "" {
		convID = fallbackConvID
	}
	return msgID, convID
}

func classifyDirection(statusEnum gmproto.MessageStatusType) messageDirection {
	dir := messageDirection{name: "unknown"}
	switch {
	case statusEnum >= 1 && statusEnum < 100:
		dir.name = "outgoing"
		dir.isFromMe = true
	case statusEnum >= 100 && statusEnum < 200:
		dir.name = "incoming"
	case statusEnum >= 200 && statusEnum < 300:
		dir.name = "system"
		dir.isTombstone = true
	case statusEnum == gmproto.MessageStatusType_MESSAGE_DELETED:
		dir.name = "deleted"
		dir.isDeleted = true
	}
	return dir
}

func mapSender(msg *gmproto.Message, conv *gmproto.Conversation) messageSender {
	sender := resolveSenderParticipant(msg, conv)
	out := messageSender{participantID: msg.GetParticipantID()}
	if sender == nil {
		return out
	}
	if out.participantID == "" {
		out.participantID = sender.GetID().GetParticipantID()
	}
	out.number = sender.GetID().GetNumber()
	out.formattedNumber = sender.GetFormattedNumber()
	if sender.GetID() != nil {
		out.identifierType = strings.ToLower(sender.GetID().GetType().String())
	}
	out.name = strings.TrimSpace(sender.GetFullName())
	if out.name == "" {
		out.name = strings.TrimSpace(sender.GetFirstName())
	}
	out.isMe = sender.GetIsMe()
	return out
}

func collectMessageContent(msg *gmproto.Message, convID, msgID string) *messageContent {
	content := &messageContent{conversationID: convID, messageID: msgID, attachments: make([]Attachment, 0)}
	for idx, info := range msg.GetMessageInfo() {
		if info != nil {
			content.addInfo(info, idx)
		}
	}
	return content
}

func (c *messageContent) addInfo(info *gmproto.MessageInfo, idx int) {
	switch data := info.GetData().(type) {
	case *gmproto.MessageInfo_MessageContent:
		c.addText(data.MessageContent.GetContent())
	case *gmproto.MessageInfo_MediaContent:
		c.addMedia(data.MediaContent, info.GetActionMessageID(), idx)
	case *gmproto.MessageInfo_LocationContent:
		c.addText(data.LocationContent.GetMessageContent().GetContent())
		if mc := data.LocationContent.GetMediaContent(); mc != nil {
			c.addMedia(mc, info.GetActionMessageID(), idx)
		}
	}
}

func (c *messageContent) addText(t string) {
	if t != "" {
		c.textParts = append(c.textParts, t)
	}
}

func (c *messageContent) addMedia(mc *gmproto.MediaContent, actionID string, idx int) {
	if mc == nil {
		return
	}
	partID := safePartID(actionID, c.messageID, idx)
	mimeType := resolveMediaMIME(mc)
	filename := resolveMediaFilename(mc, idx)
	available := mc.GetMediaID() != "" || mc.GetThumbnailMediaID() != "" || len(mc.GetMediaData()) > 0
	thumbOnly := mc.GetMediaID() == "" && mc.GetThumbnailMediaID() != ""
	downloadPath := fmt.Sprintf("/chats/%s/messages/%s/attachments/%s",
		url.PathEscape(c.conversationID), url.PathEscape(c.messageID), url.PathEscape(partID))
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
	c.attachments = append(c.attachments, att)
	c.descriptors = append(c.descriptors, MediaDescriptor{
		ConversationID:         c.conversationID,
		MessageID:              c.messageID,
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

func mapReactions(msg *gmproto.Message) []Reaction {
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
	return reactions
}

func mapLinkPreview(msg *gmproto.Message) *LinkPreview {
	rawLP := msg.GetLinkPreview()
	if rawLP == nil || rawLP.GetURL() == "" {
		return nil
	}
	return &LinkPreview{
		URL:         rawLP.GetURL(),
		Title:       rawLP.GetTitle(),
		Description: rawLP.GetDescription(),
		Domain:      rawLP.GetDomain(),
	}
}
