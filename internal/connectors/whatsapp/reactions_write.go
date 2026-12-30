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

func (c *Connector) NormalizeReaction(text string) (string, error) {
	return wire.NormalizeReaction(c.tr, text)
}

// Its status is dropped when it would tell the contrary.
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

func (c *Connector) React(ctx context.Context, authorization core.WriteAuthorization, reaction core.ReactionWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionReaction, reaction.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	if !c.settings.directSend {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.whatsapp.send_disabled"),
		}
	}
	chatJID, ok := parseJIDFromRef(reaction.ChatRef, c.settings.defaultCountryCode)
	if !ok || isIgnoredJID(chatJID) {
		return core.WriteReceipt{}, c.invalidTarget(reaction.ChatRef)
	}
	msgID := strings.TrimPrefix(reaction.MessageRef, RefPrefix+":")
	if !isValidMessageID(msgID) {
		return core.WriteReceipt{}, c.invalidTarget(reaction.MessageRef)
	}
	emoji, err := c.NormalizeReaction(reaction.Reaction)
	if err != nil {
		return core.WriteReceipt{}, certain(err)
	}
	if reaction.Remove {
		emoji = ""
	}
	payload := map[string]string{
		"phone": chatJID,
		"emoji": emoji,
	}
	headers := http.Header{}
	headers.Set("Idempotency-Key", wire.IdempotencyKey(authorization.PreflightID(), reaction.ChatRef, false))
	req, resp, err := c.doPostWrite(ctx, "/message/"+wire.QuotePath(msgID)+"/reaction", payload, headers)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	if err := c.readable(req, resp); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{Status: resp.Status, MessageRef: RefPrefix + ":" + msgID}, nil
}
