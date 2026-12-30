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
	if err := c.checkMark(sess, emailID, results, status); err != nil {
		return core.MarkReceipt{}, err
	}
	return core.MarkReceipt{
		WriteReceipt: core.WriteReceipt{Status: status, MessageRef: mark.MessageRef},
	}, nil
}

func (c *Connector) checkMark(sess sessionInfo, emailID string, results []methodResult, status int) error {
	var outcome struct {
		Updated    map[string]json.RawMessage  `json:"updated"`
		NotUpdated map[string]jmapErrorPayload `json:"notUpdated"`
	}
	data, answered := resultData(results, "Email/set")
	if !answered || json.Unmarshal(data, &outcome) != nil {
		return c.unreadableWrite(sess, status)
	}
	if errObj, refused := outcome.NotUpdated[emailID]; refused {
		failure := &core.ConnectorError{
			Code:   core.CodeExternal,
			Status: status,
			Reason: formatJMAPError(errObj.Type, errObj.Description),
		}
		if errObj.Type == "notFound" {
			failure.Status = 404
			failure.StaleReference = true
		}
		return failure
	}
	if _, updated := outcome.Updated[emailID]; !updated {
		return c.unreadableWrite(sess, status)
	}
	return nil
}
