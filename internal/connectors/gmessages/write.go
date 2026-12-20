// The guarded writes of the Google Messages adapter: one `POST /send` per message, authorized first, with a mandatory
// `Idempotency-Key` derived from the confirmed pre-flight, and never replayed. Whatever leaves the write uncertain (202,
// a pending status, no confirmed message id, an unreadable answer, a 5xx, a cut) is a write_uncertain failure.

package gmessages

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// A send budget of the bridge is 30 s of RPC, 5 s of echo wait and 3 s of read-back: stay above it.
const sendTimeoutSeconds = 45

// SendChat posts one plain-text message in an existing conversation after checking the pre-flight authorization.
func (c *Connector) SendChat(
	ctx context.Context, authorization core.WriteAuthorization, message core.ChatMessageWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	if message.HTML || len(message.Images) > 0 {
		return core.WriteReceipt{}, c.unsupported()
	}
	convID, ok := conversationID(message.ChatRef)
	if !ok {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}
	sent, err := c.postMessage(ctx, map[string]string{"conversation_id": convID, "text": message.Body},
		authorization, message.ChatRef)
	return sent.receipt, err
}

// OpenChat sends the first message to one person by phone number, in one single `POST /send`. A group is unsupported.
func (c *Connector) OpenChat(
	ctx context.Context, authorization core.WriteAuthorization, chat core.NewChatWrite,
) (core.NewChatReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, chat.TargetRef, c.tr); err != nil {
		return core.NewChatReceipt{}, err
	}
	if chat.HTML || len(chat.Images) > 0 || len(chat.Recipients) != 1 || strings.TrimSpace(chat.Topic) != "" {
		return core.NewChatReceipt{}, c.unsupported()
	}
	target := chat.Recipients[0]
	phone, ok := c.targetPhone(target)
	if !ok {
		return core.NewChatReceipt{}, c.invalidTarget(cmp.Or(target.Phone, target.User, target.Ref))
	}
	sent, err := c.postMessage(ctx, map[string]string{"phone": phone, "text": chat.Body}, authorization, chat.TargetRef)
	if err != nil {
		return core.NewChatReceipt{}, err
	}
	reader := c.phones()
	var ownerGroup []core.SourcePerson
	if owner, has := c.ownerMember(); has {
		ownerGroup = []core.SourcePerson{owner}
	}
	counterpart := core.SourcePerson{Name: cmp.Or(strings.TrimSpace(target.Name), phone), Phone: phone, MessagingID: messagingID(phone)}
	return core.NewChatReceipt{
		WriteReceipt: sent.receipt,
		ChatRef:      cmp.Or(sent.chatRef, RefPrefix+":"+phone),
		Members:      reader.mergeMembers(ownerGroup, []core.SourcePerson{counterpart}),
	}, nil
}

// SendOwnerMail refuses owner mail writes after verifying the pre-flight authorization.
func (c *Connector) SendOwnerMail(
	_ context.Context, authorization core.WriteAuthorization, _ core.OwnerMailWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}

// targetPhone is the E.164 number of a person to write to, from the number first, then the user and the reference.
func (c *Connector) targetPhone(target core.ChatTarget) (string, bool) {
	reader := c.phones()
	for _, candidate := range []string{target.Phone, target.User, target.Ref} {
		raw := strings.TrimSpace(candidate)
		if raw == "" {
			continue
		}
		if phone, ok := reader.normalize(withoutPrefix(raw)); ok {
			return phone, true
		}
	}
	return "", false
}

type sendResult struct {
	receipt core.WriteReceipt
	chatRef string
}

func (c *Connector) postMessage(
	ctx context.Context, payload map[string]string, authorization core.WriteAuthorization, authTargetRef string,
) (sendResult, error) {
	if !c.settings.directSend {
		return sendResult{}, &core.ConnectorError{Code: core.CodeExternal, Reason: c.tr.M("msg.gmessages.send_disabled")}
	}
	if strings.TrimSpace(payload["text"]) == "" || utf8.RuneCountInString(payload["text"]) > MaxTextRunes {
		return sendResult{}, c.invalidTarget(authTargetRef)
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return sendResult{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode write payload"}
	}
	headers := http.Header{}
	headers.Set("Accept", "application/json")
	headers.Set("Idempotency-Key", wire.IdempotencyKey(authorization.PreflightID(), authTargetRef, true))
	req := connectors.Request{
		Method:      http.MethodPost,
		URL:         c.settings.baseURLText + "/send",
		Header:      headers,
		Credential:  c.settings.credential,
		Body:        encoded,
		ContentType: "application/json",
		Timeout:     sendTimeoutSeconds * time.Second,
	}
	resp, err := c.client.Do(ctx, req)
	if err != nil {
		return sendResult{}, err
	}
	res, readable := parseObject(resp.Body)
	if !readable {
		return sendResult{}, c.client.UnreadableReply(req, resp.Status)
	}
	chatRef := channelRef(res["conversation_id"])
	messageID := withoutPrefix(res["message_id"])
	pending := resp.Status == http.StatusAccepted || wire.Bool(res["pending"]) ||
		strings.EqualFold(wire.String(res["status"]), "pending")
	if pending || messageID == "" {
		failure := &core.ConnectorError{Code: core.CodeWriteUncertain, Status: resp.Status}
		if pending {
			failure.Reason = c.tr.T("msg.gmessages.send_pending", core.IntParam("statut", int64(resp.Status)))
		} else {
			failure.Reason = c.client.UnreadableReply(req, resp.Status).Error()
		}
		failure.Leftover.ChatRef = chatRef
		return sendResult{}, failure
	}
	return sendResult{
		receipt: core.WriteReceipt{Status: resp.Status, MessageRef: RefPrefix + ":" + messageID},
		chatRef: chatRef,
	}, nil
}
