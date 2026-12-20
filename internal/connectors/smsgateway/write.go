// Guarded writes of the SMS Gateway adapter: pre-flight authorization first, one single `POST /messages` with a
// deterministic id derived from the pre-flight, then read-back verification (`GET /messages/{id}`). Never retried.

package smsgateway

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// SendChat sends one plain-text SMS on an existing channel (`sms:+...`) after verifying pre-flight authorization.
func (c *Connector) SendChat(
	ctx context.Context, authorization core.WriteAuthorization, message core.ChatMessageWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	if message.HTML || len(message.Images) > 0 {
		return core.WriteReceipt{}, c.unsupported()
	}
	tel, ok := c.phoneTarget(message.ChatRef)
	if !ok {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}
	return c.postSMS(ctx, tel, message.Body, authorization)
}

// OpenChat sends the first plain-text SMS to one phone target after verifying pre-flight authorization.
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
	tel, ok := c.targetPhone(target)
	if !ok {
		return core.NewChatReceipt{}, c.invalidTarget(cmp.Or(target.Phone, target.User, target.Ref))
	}
	receipt, err := c.postSMS(ctx, tel, chat.Body, authorization)
	if err != nil {
		return core.NewChatReceipt{}, err
	}
	return core.NewChatReceipt{
		WriteReceipt: receipt,
		ChatRef:      RefPrefix + ":" + tel,
		Members:      []core.SourcePerson{memberFromPhone(tel)},
	}, nil
}

// SendOwnerMail refuses owner mail writes after verifying pre-flight authorization.
func (c *Connector) SendOwnerMail(
	_ context.Context, authorization core.WriteAuthorization, _ core.OwnerMailWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}

func (c *Connector) targetPhone(target core.ChatTarget) (string, bool) {
	for _, candidate := range []string{target.Phone, target.User, target.Ref} {
		if phone, ok := c.phoneTarget(candidate); ok {
			return phone, true
		}
	}
	return "", false
}

func deterministicID(preflightID, phone, body string) string {
	sum := sha256.Sum256([]byte(preflightID + "|" + phone + "|" + body))
	return "visum-" + hex.EncodeToString(sum[:])[:24]
}

func (c *Connector) postSMS(
	ctx context.Context, phone, body string, authorization core.WriteAuthorization,
) (core.WriteReceipt, error) {
	if !c.settings.directSend {
		return core.WriteReceipt{}, &core.ConnectorError{Code: core.CodeExternal, Reason: c.tr.M("msg.sms_gateway.send_disabled")}
	}
	if strings.TrimSpace(body) == "" || utf8.RuneCountInString(body) > MaxTextRunes {
		return core.WriteReceipt{}, c.invalidTarget(phone)
	}
	detID := deterministicID(authorization.PreflightID(), phone, body)
	encoded, err := json.Marshal(map[string]any{
		"id":                 detID,
		"textMessage":        map[string]string{"text": body},
		"phoneNumbers":       []string{phone},
		"withDeliveryReport": true,
	})
	if err != nil {
		return core.WriteReceipt{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode sms_gateway write payload"}
	}
	headers := http.Header{}
	headers.Set("Accept", "application/json")
	req := connectors.Request{
		Method:      http.MethodPost,
		URL:         c.settings.baseURLText + "/messages",
		Header:      headers,
		Credential:  c.settings.credential,
		Body:        encoded,
		ContentType: "application/json",
	}
	c.stats.countRequest()
	resp, err := c.client.Do(ctx, req)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	decoded, ok := wire.DecodeJSON(resp.Body)
	data, isObj := decoded.(map[string]any)
	if !ok || !isObj {
		return core.WriteReceipt{}, c.client.UnreadableReply(req, resp.Status)
	}
	if err := checkSendState(data); err != nil {
		return core.WriteReceipt{}, err
	}
	msgID := wire.String(data["id"])
	if msgID != "" {
		if err := c.verifySend(ctx, msgID); err != nil {
			return core.WriteReceipt{}, err
		}
	}
	c.stats.countSend()
	return core.WriteReceipt{
		Status:     resp.Status,
		MessageRef: RefPrefix + ":" + cmp.Or(msgID, detID),
	}, nil
}

func (c *Connector) verifySend(ctx context.Context, msgID string) error {
	if wire.HasUnsafeRefChars(msgID) {
		return &core.ConnectorError{
			Code:   core.CodeWriteUncertain,
			Reason: "SMS Gateway send verification unreadable (unsafe id)",
		}
	}
	_, resp, err := c.get(ctx, "/messages/"+wire.QuotePath(msgID), nil, 0, "application/json")
	if err != nil {
		return &core.ConnectorError{
			Code:   core.CodeWriteUncertain,
			Reason: "SMS Gateway send verification unreadable",
		}
	}
	decoded, ok := wire.DecodeJSON(resp.Body)
	data, isObj := decoded.(map[string]any)
	if !ok || !isObj {
		return &core.ConnectorError{
			Code:   core.CodeWriteUncertain,
			Reason: "SMS Gateway send verification unreadable (reply)",
		}
	}
	return checkSendState(data)
}

func checkSendState(data map[string]any) error {
	if isCertainFailure(data) {
		return &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "SMS Gateway message failed (state Failed): not retried",
		}
	}
	if wire.RawString(data["state"]) == "Failed" {
		return &core.ConnectorError{
			Code:   core.CodeWriteUncertain,
			Reason: "SMS Gateway message state unreadable (state Failed): not retried",
		}
	}
	return nil
}

// isCertainFailure is true only when recipients is a non-empty list of objects all in state "Failed", and neither
// state nor states history reports "Sent" or "Delivered".
func isCertainFailure(data map[string]any) bool {
	if data == nil {
		return false
	}
	list, ok := data["recipients"].([]any)
	if !ok || len(list) == 0 {
		return false
	}
	for _, item := range list {
		rec, isObj := item.(map[string]any)
		if !isObj || wire.RawString(rec["state"]) != "Failed" {
			return false
		}
	}
	return !hasSentHistory(data)
}

func hasSentHistory(data map[string]any) bool {
	if isSentState(wire.RawString(data["state"])) {
		return true
	}
	switch states := data["states"].(type) {
	case string:
		return isSentState(states)
	case []any:
		return slicesHaveSent(states)
	case map[string]any:
		for k, v := range states {
			if isSentState(k) || valueHasSent(v) {
				return true
			}
		}
	}
	return false
}

func slicesHaveSent(items []any) bool {
	for _, item := range items {
		if valueHasSent(item) {
			return true
		}
	}
	return false
}

func valueHasSent(v any) bool {
	if obj, ok := v.(map[string]any); ok {
		return isSentState(wire.RawString(obj["state"]))
	}
	return isSentState(wire.RawString(v))
}

func isSentState(state string) bool {
	return state == "Sent" || state == "Delivered"
}
