// Guarded outbound chat writes for Bluesky: Permit first, never replayed.
package bluesky

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

const sendMessageNSID = "chat.bsky.convo.sendMessage"

type sendMessageReplyTo struct {
	MessageID string `json:"messageId"`
}

type sendMessageBody struct {
	Text    string              `json:"text"`
	ReplyTo *sendMessageReplyTo `json:"replyTo,omitempty"`
}

type sendMessagePayload struct {
	ConvoID string          `json:"convoId"`
	Message sendMessageBody `json:"message"`
}

func (c *Connector) SendChat(
	ctx context.Context, authorization core.WriteAuthorization, message core.ChatMessageWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	if message.HTML || len(message.Images) > 0 {
		return core.WriteReceipt{}, c.unsupported()
	}
	if !c.settings.directSend {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.bluesky.send_disabled"),
		}
	}
	convoID, replyID, ok := parseSendTarget(message.ChatRef)
	if !ok {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}
	if strings.TrimSpace(message.Body) == "" ||
		utf8.RuneCountInString(message.Body) > MaxTextRunes ||
		len(message.Body) > MaxTextBytes {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}

	sess, err := c.ensureSession(ctx)
	if err != nil {
		return core.WriteReceipt{}, certain(err)
	}

	payload := sendMessagePayload{
		ConvoID: convoID,
		Message: sendMessageBody{Text: message.Body},
	}
	if replyID != "" {
		payload.Message.ReplyTo = &sendMessageReplyTo{MessageID: replyID}
	}

	var reply struct {
		ID string `json:"id"`
	}
	status, err := c.postChatWriteWithSession(ctx, sess, sendMessageNSID, payload, &reply)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	msgID := strings.TrimSpace(reply.ID)
	if !isValidID(msgID) {
		return core.WriteReceipt{}, c.unreadableReply(http.MethodPost, xrpcEndpoint(sess.pdsURL, sendMessageNSID, nil), status, true)
	}
	return core.WriteReceipt{
		Status:     status,
		MessageRef: messageRef(convoID, msgID),
	}, nil
}

func (c *Connector) SendOwnerMail(
	_ context.Context, authorization core.WriteAuthorization, _ core.OwnerMailWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}
