// The guarded writes of the WhatsApp (GOWA) adapter: one `POST /message/{id}/reaction` per reaction,
// authorized first, never replayed, with an idempotency key derived from the confirmed pre-flight.

package whatsapp

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// reactionEmojis and the refusal wording come from the shared table; kept here for the reaction tests.
const (
	reactionNames = wire.ReactionNames
	codeUsage     = "usage"
)

var reactionEmojis = wire.ReactionEmojis

var (
	_ core.ConnectorReactions     = (*Connector)(nil)
	_ core.ConnectorReactionNames = (*Connector)(nil)
)

// NormalizeReaction gives the emoji of a known reaction name (the names Microsoft 365 uses), or an emoji as it is.
func (c *Connector) NormalizeReaction(text string) (string, error) {
	return wire.NormalizeReaction(c.tr, text)
}

// certain is a failure that came before anything could leave: a NormalizeReaction refusal or a certain error,
// mirroring the m365 handler. Its status is dropped when it would tell the contrary.
func certain(err error) *core.ConnectorError {
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		told := *failure
		if told.Code == core.CodeWriteUncertain {
			told.Code = core.CodeExternal
		}
		if told.Status >= http.StatusInternalServerError {
			told.Status = 0
		}
		return &told
	}
	var appErr *core.AppError
	if errors.As(err, &appErr) {
		return &core.ConnectorError{Code: appErr.Code, Reason: appErr.Reason}
	}
	return &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
}

// React sets a reaction on a message, or takes it away.
func (c *Connector) React(ctx context.Context, authorization core.WriteAuthorization, reaction core.ReactionWrite) (core.WriteReceipt, error) {
	// 1. Permit first — zero network calls on refusal.
	if err := authorization.Permit(core.PreflightActionReaction, reaction.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	// 2. Respect directSend (ENVOI=direct).
	if !c.settings.directSend {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.whatsapp.send_disabled"),
		}
	}
	// 3. Validate chatJID via parseJIDFromRef, reject ignored JIDs.
	chatJID, ok := parseJIDFromRef(reaction.ChatRef, c.settings.defaultCountryCode)
	if !ok || isIgnoredJID(chatJID) {
		return core.WriteReceipt{}, c.invalidTarget(reaction.ChatRef)
	}
	// Strip RefPrefix+":" from MessageRef and validate message ID.
	msgID := strings.TrimPrefix(reaction.MessageRef, RefPrefix+":")
	if !isValidMessageID(msgID) {
		return core.WriteReceipt{}, c.invalidTarget(reaction.MessageRef)
	}
	// 4. Validate emoji with NormalizeReaction. When Remove is true, send empty emoji to GOWA.
	emoji, err := c.NormalizeReaction(reaction.Reaction)
	if err != nil {
		return core.WriteReceipt{}, certain(err)
	}
	if reaction.Remove {
		emoji = ""
	}
	// 5. Send POST /message/{wire.QuotePath(msgID)}/reaction via c.doPostWrite
	//    with JSON {"phone": chatJID, "emoji": emoji} and Idempotency-Key header.
	payload := map[string]string{
		"phone": chatJID,
		"emoji": emoji,
	}
	headers := http.Header{}
	headers.Set("Idempotency-Key", wire.IdempotencyKey(authorization.PreflightID(), reaction.ChatRef, false))
	_, resp, err := c.doPostWrite(ctx, "/message/"+wire.QuotePath(msgID)+"/reaction", payload, headers)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	// 6. Reuse c.doPostWrite error semantics (4xx certain failure vs 5xx/timeout → write_uncertain).
	//    Return the receipt with status and message ref.
	return core.WriteReceipt{Status: resp.Status, MessageRef: RefPrefix + ":" + msgID}, nil
}
