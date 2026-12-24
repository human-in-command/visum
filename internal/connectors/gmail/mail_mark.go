// Marking needs gmail.modify, asked at sign-in only when marking is on: an earlier connection is refused until it reconnects (visum#843).

package gmail

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	scopeModify = "https://www.googleapis.com/auth/gmail.modify"
	starLabel   = "STARRED"
)

var _ core.ConnectorMarks = (*Connector)(nil)

func (c *Connector) AskMarkRight() { c.markRight = true }

func (c *Connector) scopes() []string {
	if c.markRight {
		return append(slices.Clone(defaultScopes), scopeModify)
	}
	return defaultScopes
}

func (c *Connector) SetMark(ctx context.Context, authorization core.WriteAuthorization,
	mark core.MarkWrite) (core.MarkReceipt, error) {
	tr := c.environment.Translator
	if err := authorization.Permit(core.PreflightActionMark, mark.MessageRef, tr); err != nil {
		return core.MarkReceipt{}, err
	}
	if mark.Kind != core.MarkStar {
		return core.MarkReceipt{}, core.CapabilityMissingError(Name, "marks", tr)
	}
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return core.MarkReceipt{}, certain(err)
	}
	if !slices.Contains(strings.Fields(token.Scope), scopeModify) {
		return core.MarkReceipt{}, authFailure(tr.M("msg.gmail_auth.modify_scope_missing"))
	}
	message, err := c.readRawMail(ctx, mark.MessageRef, "minimal")
	if err != nil {
		return core.MarkReceipt{}, certain(err)
	}
	if slices.Contains(message.LabelIDs, starLabel) != mark.Clear {
		return core.MarkReceipt{Already: true}, nil
	}
	change := "addLabelIds"
	if mark.Clear {
		change = "removeLabelIds"
	}
	path := "/messages/" + wire.QuotePath(mark.MessageRef) + "/modify"
	if _, err := c.api.writeGmail(ctx, http.MethodPost, path, map[string][]string{change: {starLabel}}); err != nil {
		return core.MarkReceipt{}, c.mailFailure(err)
	}
	return core.MarkReceipt{WriteReceipt: core.WriteReceipt{MessageRef: mark.MessageRef}}, nil
}
