// The guarded writes of the WhatsApp (GOWA) adapter: one `POST /send/message` per message, authorized first, never
// replayed, with an idempotency key derived from the confirmed pre-flight.

package whatsapp

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

var idempotencyUnsafeRe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// SendChat posts one plain-text WhatsApp message in an existing chat after checking pre-flight authorization.
func (c *Connector) SendChat(
	ctx context.Context, authorization core.WriteAuthorization, message core.ChatMessageWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	if message.HTML || len(message.Images) > 0 {
		return core.WriteReceipt{}, c.unsupported()
	}
	jid, ok := parseJIDFromRef(message.ChatRef, c.settings.defaultCountryCode)
	if !ok || isIgnoredJID(jid) {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}
	return c.postMessage(ctx, jid, message.Body, authorization, message.ChatRef)
}

// OpenChat sends the first plain-text message to a single WhatsApp recipient (group creation is unsupported).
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
	jid, ok := targetJIDFromChatTarget(target, c.settings.defaultCountryCode)
	if !ok || isIgnoredJID(jid) {
		return core.NewChatReceipt{}, c.invalidTarget(cmp.Or(target.Ref, target.User, target.Phone))
	}
	receipt, err := c.postMessage(ctx, jid, chat.Body, authorization, chat.TargetRef)
	if err != nil {
		return core.NewChatReceipt{}, err
	}
	owner, hasOwner := c.settings.ownerMember()
	var ownerGroup []core.SourcePerson
	if hasOwner {
		ownerGroup = []core.SourcePerson{owner}
	}
	members := mergeMembers(ownerGroup, []core.SourcePerson{memberFromJID(jid, target.Name, "")})
	return core.NewChatReceipt{
		WriteReceipt: receipt,
		ChatRef:      RefPrefix + ":" + jid,
		Members:      members,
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

func (c *Connector) postMessage(
	ctx context.Context, jid, body string, authorization core.WriteAuthorization, authTargetRef string,
) (core.WriteReceipt, error) {
	if !c.settings.directSend {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.whatsapp.send_disabled"),
		}
	}
	if strings.TrimSpace(body) == "" || utf8.RuneCountInString(body) > MaxTextRunes {
		return core.WriteReceipt{}, c.invalidTarget(authTargetRef)
	}
	payload := map[string]string{
		"phone":   jid,
		"message": body,
	}
	headers := http.Header{}
	headers.Set("Idempotency-Key", idempotencyKey(authorization.PreflightID(), authTargetRef))
	req, resp, err := c.doPostWrite(ctx, "/send/message", payload, headers)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	res, _ := resultsObject(resp.Body)
	mid := ""
	if res != nil {
		mid = stringField(firstField(res, "message_id", "id"))
	}
	if mid == "" {
		return core.WriteReceipt{}, c.client.UnreadableReply(req, resp.Status)
	}
	return core.WriteReceipt{
		Status:     resp.Status,
		MessageRef: RefPrefix + ":" + mid,
	}, nil
}

func idempotencyKey(preflightID, targetRef string) string {
	sum := sha256.Sum256([]byte(preflightID + "|" + targetRef))
	digest := hex.EncodeToString(sum[:])[:20]
	raw := "visum-" + preflightID + "-" + digest
	cleaned := idempotencyUnsafeRe.ReplaceAllString(raw, "-")
	if len(cleaned) > 255 {
		return cleaned[:255]
	}
	return cleaned
}
