// JMAP $flagged keyword marking via Email/get and Email/set.
package jmap

import (
	"context"
	"encoding/json"

	"github.com/human-in-command/visum/internal/core"
)

func (c *Connector) SetMark(
	ctx context.Context,
	authorization core.WriteAuthorization,
	mark core.MarkWrite,
) (core.MarkReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMark, mark.MessageRef, c.tr); err != nil {
		return core.MarkReceipt{}, err
	}
	if mark.Kind != core.MarkFlag {
		return core.MarkReceipt{}, core.CapabilityMissingError(Name, "marks", c.tr)
	}
	emailID, ok := parseMessageRef(mark.MessageRef)
	if !ok {
		return core.MarkReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.jmap.invalid_target", core.StringParam("cible", mark.MessageRef)),
		}
	}
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return core.MarkReceipt{}, certain(err)
	}
	emails, _, err := c.getEmailsByIDsWithMode(ctx, sess, []string{emailID}, []string{"id", "keywords"}, false)
	if err != nil {
		return core.MarkReceipt{}, certain(err)
	}
	if len(emails) == 0 {
		return core.MarkReceipt{}, &core.ConnectorError{
			Code:           core.CodeExternal,
			Status:         404,
			StaleReference: true,
			Reason:         "JMAP email not found",
		}
	}
	flagged := emails[0].Keywords["$flagged"]
	if flagged != mark.Clear {
		return core.MarkReceipt{Already: true}, nil
	}

	var value any = true
	if mark.Clear {
		value = nil
	}
	results, status, err := c.call(ctx, sess, false, []string{urnCore, urnMail}, []methodCall{
		{
			Name: "Email/set",
			Args: map[string]any{
				"accountId": sess.MailAccountID,
				"update": map[string]any{
					emailID: map[string]any{
						"keywords/$flagged": value,
					},
				},
			},
			CallID: "m0",
		},
	})
	if err != nil {
		return core.MarkReceipt{}, err
	}
	var setOut struct {
		NotUpdated map[string]jmapErrorPayload `json:"notUpdated"`
	}
	if len(results) > 0 && json.Unmarshal(results[0].Data, &setOut) == nil {
		if errObj, failed := setOut.NotUpdated[emailID]; failed {
			if errObj.Type == "notFound" {
				return core.MarkReceipt{}, &core.ConnectorError{
					Code:           core.CodeExternal,
					Status:         404,
					StaleReference: true,
					Reason:         formatJMAPError(errObj.Type, errObj.Description),
				}
			}
			return core.MarkReceipt{}, &core.ConnectorError{
				Code:   core.CodeExternal,
				Status: status,
				Reason: formatJMAPError(errObj.Type, errObj.Description),
			}
		}
	}
	return core.MarkReceipt{
		WriteReceipt: core.WriteReceipt{Status: status, MessageRef: mark.MessageRef},
	}, nil
}
