// Guarded outbound chat writes for Lark (Feishu): Permit first, never replayed, deterministic UUID <= 50 chars.
package lark

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const maxLarkUUIDLen = 50

var mentionTag = regexp.MustCompile(`(?i)<at\b`)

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
			Reason: c.tr.M("msg.lark.send_disabled"),
		}
	}
	chatID, ok := parseChatRef(message.ChatRef)
	if !ok {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}
	if err := c.checkBody(message); err != nil {
		return core.WriteReceipt{}, err
	}

	contentBytes, err := json.Marshal(struct {
		Text string `json:"text"`
	}{Text: message.Body})
	if err != nil {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "the write could not be encoded: nothing was sent",
		}
	}
	payload := struct {
		ReceiveID string `json:"receive_id"`
		MsgType   string `json:"msg_type"`
		Content   string `json:"content"`
		UUID      string `json:"uuid"`
	}{
		ReceiveID: chatID,
		MsgType:   "text",
		Content:   string(contentBytes),
		UUID:      idempotencyUUID(authorization.PreflightID(), message.ChatRef),
	}

	var data struct {
		MessageID string `json:"message_id"`
	}
	params := url.Values{"receive_id_type": {"chat_id"}}
	status, err := c.api.postWriteJSON(ctx, messagesPath, params, payload, &data)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	msgID := strings.TrimSpace(data.MessageID)
	if !isValidID(msgID) {
		return core.WriteReceipt{}, c.api.unreadableReply(http.MethodPost, messagesPath, status, true)
	}
	return core.WriteReceipt{
		Status:     status,
		MessageRef: messageRef(chatID, msgID),
	}, nil
}

func (c *Connector) checkBody(message core.ChatMessageWrite) error {
	if strings.TrimSpace(message.Body) == "" || utf8.RuneCountInString(message.Body) > MaxTextRunes {
		return c.invalidTarget(message.ChatRef)
	}
	if mentionTag.MatchString(message.Body) {
		return &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "the text contains a Lark <at> mention tag: nothing was sent",
		}
	}
	return nil
}

func (c *Connector) SendOwnerMail(
	_ context.Context, authorization core.WriteAuthorization, _ core.OwnerMailWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}

func idempotencyUUID(preflightID, targetRef string) string {
	key := wire.IdempotencyKey(preflightID, targetRef, false)
	if len(key) <= maxLarkUUIDLen {
		return key
	}
	sum := sha256.Sum256([]byte(preflightID + "|" + targetRef))
	return "visum-" + hex.EncodeToString(sum[:])[:32]
}
