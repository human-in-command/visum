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
	var failure error
	for _, entry := range raw.MethodResponses {
		result, readable := decodeMethodResponse(entry)
		if !readable {
			return results, resp.Status, c.http.UnreadableReply(req, resp.Status)
		}
		if result.Name != "error" {
			results = append(results, result)
			continue
		}
		if failure == nil {
			failure = c.methodFailure(req, result, resp.Status)
		}
	}
	return results, resp.Status, failure
}

func decodeMethodResponse(entry []json.RawMessage) (methodResult, bool) {
	if len(entry) < 3 {
		return methodResult{}, false
	}
	result := methodResult{Data: entry[1]}
	if json.Unmarshal(entry[0], &result.Name) != nil || json.Unmarshal(entry[2], &result.CallID) != nil {
		return methodResult{}, false
	}
	return result, true
}

func (c *Connector) methodFailure(req connectors.Request, result methodResult, status int) error {
	var errObj jmapErrorPayload
	_ = json.Unmarshal(result.Data, &errObj)
	if !req.ReadOnly && strings.TrimSpace(errObj.Type) == "serverPartialFail" {
		return c.http.UnreadableReply(req, status)
	}
	return c.mapJMAPError(errObj, status)
}

func resultData(results []methodResult, name string) (json.RawMessage, bool) {
	for _, result := range results {
		if result.Name == name {
			return result.Data, true
		}
	}
	return nil, false
}

func (c *Connector) unreadableWrite(sess sessionInfo, status int) error {
	return c.http.UnreadableReply(connectors.Request{Method: http.MethodPost, URL: sess.APIURL}, status)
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

type jmapIdentity struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (c *Connector) fetchIdentities(ctx context.Context, sess sessionInfo, readOnly bool) ([]jmapIdentity, error) {
	results, _, err := c.call(ctx, sess, readOnly, []string{urnCore, urnSubmission}, []methodCall{
		{
			Name:   "Identity/get",
			Args:   map[string]any{"accountId": c.primarySubmissionAccount(sess)},
			CallID: "id0",
		},
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		List []jmapIdentity `json:"list"`
	}
	data, answered := resultData(results, "Identity/get")
	if !answered || json.Unmarshal(data, &out) != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable Identity/get response"}
	}
	return out.List, nil
}
