// JMAP RFC 8620 JSON-RPC client and error mapping.
package jmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

var errCannotCalculateChanges = errors.New("jmap: cannot calculate changes")

type methodCall struct {
	Name   string
	Args   map[string]any
	CallID string
}

type methodResult struct {
	Name   string
	Data   json.RawMessage
	CallID string
}

type jmapErrorPayload struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

func (c *Connector) call(
	ctx context.Context,
	sess sessionInfo,
	readOnly bool,
	using []string,
	calls []methodCall,
) ([]methodResult, int, error) {
	wireCalls := make([][]any, len(calls))
	for i, mc := range calls {
		wireCalls[i] = []any{mc.Name, mc.Args, mc.CallID}
	}
	payload := map[string]any{
		"using":       using,
		"methodCalls": wireCalls,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode JMAP request"}
	}

	var raw struct {
		MethodResponses [][]json.RawMessage `json:"methodResponses"`
	}
	req := connectors.Request{
		Method:      http.MethodPost,
		URL:         sess.APIURL,
		Credential:  c.settings.credential,
		Body:        body,
		ContentType: "application/json",
		ReadOnly:    readOnly,
	}
	resp, err := c.http.DoJSON(ctx, req, &raw)
	if err != nil {
		return nil, statusOf(resp), mapHTTPStatus(err, resp)
	}
	results := make([]methodResult, 0, len(raw.MethodResponses))
	for _, entry := range raw.MethodResponses {
		if len(entry) < 3 {
			return nil, resp.Status, c.http.UnreadableReply(req, resp.Status)
		}
		var name, callID string
		if json.Unmarshal(entry[0], &name) != nil || json.Unmarshal(entry[2], &callID) != nil {
			return nil, resp.Status, c.http.UnreadableReply(req, resp.Status)
		}
		if name == "error" {
			var errObj jmapErrorPayload
			_ = json.Unmarshal(entry[1], &errObj)
			return nil, resp.Status, c.mapJMAPError(errObj, resp.Status)
		}
		results = append(results, methodResult{
			Name:   name,
			Data:   entry[1],
			CallID: callID,
		})
	}
	return results, resp.Status, nil
}

func (c *Connector) mapJMAPError(errObj jmapErrorPayload, status int) error {
	kind := strings.TrimSpace(errObj.Type)
	switch kind {
	case "cannotCalculateChanges":
		return errCannotCalculateChanges
	case "notFound", "unknownMethod":
		return &core.ConnectorError{
			Code:           core.CodeExternal,
			Status:         404,
			StaleReference: true,
			Reason:         formatJMAPError(kind, errObj.Description),
		}
	case "unauthorized", "forbidden", "accountNotFound", "accountNotSupportedByMethod":
		return &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Status: status,
			Reason: formatJMAPError(kind, errObj.Description),
		}
	case "overQuota", "rateLimit":
		return &core.ConnectorError{
			Code:   core.CodeRateLimited,
			Status: status,
			Reason: formatJMAPError(kind, errObj.Description),
		}
	default:
		return &core.ConnectorError{
			Code:   core.CodeExternal,
			Status: status,
			Reason: formatJMAPError(kind, errObj.Description),
		}
	}
}

func formatJMAPError(kind, desc string) string {
	if kind == "" {
		kind = "jmapError"
	}
	trimmed := strings.TrimSpace(desc)
	if trimmed == "" {
		return fmt.Sprintf("JMAP error: %s", kind)
	}
	return fmt.Sprintf("JMAP error %s: %s", kind, trimmed)
}

func mapHTTPStatus(err error, resp *connectors.Response) error {
	var ce *core.ConnectorError
	if errors.As(err, &ce) {
		if ce.Status == http.StatusForbidden || ce.Status == http.StatusUnauthorized {
			copyErr := *ce
			copyErr.Code = core.CodeAuthRequired
			return &copyErr
		}
		return ce
	}
	if resp != nil && (resp.Status == http.StatusForbidden || resp.Status == http.StatusUnauthorized) {
		return &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Status: resp.Status,
			Reason: err.Error(),
		}
	}
	return err
}

func statusOf(resp *connectors.Response) int {
	if resp == nil {
		return 0
	}
	return resp.Status
}

func (c *Connector) fetchIdentities(ctx context.Context, sess sessionInfo, readOnly bool) ([]string, string, error) {
	accountID := c.primarySubmissionAccount(sess)
	results, _, err := c.call(ctx, sess, readOnly, []string{urnCore, urnSubmission}, []methodCall{
		{
			Name:   "Identity/get",
			Args:   map[string]any{"accountId": accountID},
			CallID: "id0",
		},
	})
	if err != nil || len(results) == 0 {
		return nil, "", err
	}
	var out struct {
		List []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"list"`
	}
	if unmarshalErr := json.Unmarshal(results[0].Data, &out); unmarshalErr != nil {
		return nil, "", unmarshalErr
	}
	var addrs []string
	var name string
	for _, item := range out.List {
		if name == "" && strings.TrimSpace(item.Name) != "" {
			name = strings.TrimSpace(item.Name)
		}
		if addr, ok := core.NormalizeMailAddress(item.Email); ok {
			addrs = appendUniqueLower(addrs, addr)
		}
	}
	return addrs, name, nil
}
