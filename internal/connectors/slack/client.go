// Slack Web API client: bearer calls, the logical ok envelope, and error mapping.
package slack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	jsonContentType = "application/json; charset=utf-8"
	maxCodeLength   = 64
)

var authErrorCodes = map[string]bool{
	"invalid_auth":           true,
	"not_authed":             true,
	"token_revoked":          true,
	"token_expired":          true,
	"account_inactive":       true,
	"ekm_access_denied":      true,
	"missing_scope":          true,
	"not_allowed_token_type": true,
}

type slackReply struct {
	OK               bool   `json:"ok"`
	Error            string `json:"error"`
	ResponseMetadata struct {
		NextCursor string `json:"next_cursor"`
	} `json:"response_metadata"`
}

func (r *slackReply) envelope() *slackReply { return r }

type slackAnswer interface {
	envelope() *slackReply
}

func (c *Connector) endpoint(method string, params url.Values) string {
	full := c.settings.baseURL + "/" + method
	if len(params) > 0 {
		full += "?" + params.Encode()
	}
	return full
}

func (c *Connector) getReply(ctx context.Context, method string, params url.Values, out slackAnswer) error {
	req := connectors.Request{
		Method:     http.MethodGet,
		URL:        c.endpoint(method, params),
		Credential: c.settings.credential,
		ReadOnly:   true,
	}
	if _, err := c.http.DoJSON(ctx, req, out); err != nil {
		return mapHTTPStatus(err)
	}
	return nil
}

func (c *Connector) getJSON(ctx context.Context, method string, params url.Values, out slackAnswer) error {
	if err := c.getReply(ctx, method, params, out); err != nil {
		return err
	}
	return c.checkReply(method, out.envelope(), false)
}

func (c *Connector) postWriteJSON(ctx context.Context, method string, payload any, out slackAnswer) (int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "the write could not be encoded: nothing was sent",
		}
	}
	req := connectors.Request{
		Method:      http.MethodPost,
		URL:         c.endpoint(method, nil),
		Credential:  c.settings.credential,
		Body:        body,
		ContentType: jsonContentType,
		ReadOnly:    false,
	}
	resp, err := c.http.DoJSON(ctx, req, out)
	status := statusOf(resp)
	if err != nil {
		return status, mapHTTPStatus(err)
	}
	return status, c.checkReply(method, out.envelope(), true)
}

func (c *Connector) unreadableReply(method string, status int, isWrite bool) error {
	req := connectors.Request{
		Method:   http.MethodGet,
		URL:      c.endpoint(method, nil),
		ReadOnly: !isWrite,
	}
	if isWrite {
		req.Method = http.MethodPost
	}
	return c.http.UnreadableReply(req, status)
}

func (c *Connector) checkReply(method string, reply *slackReply, isWrite bool) error {
	if reply.OK {
		return nil
	}
	code := cleanCode(reply.Error)
	if code == "" {
		return c.unreadableReply(method, http.StatusOK, isWrite)
	}
	return c.apiError(code)
}

func (c *Connector) apiError(code string) error {
	switch {
	case authErrorCodes[code]:
		return &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: c.tr.M("msg.slack.auth_error", core.StringParam("code", code)),
		}
	case code == "ratelimited":
		return &core.ConnectorError{
			Code:   core.CodeRateLimited,
			Reason: c.tr.M("msg.slack.rate_limited"),
		}
	default:
		return &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.slack.api_error", core.StringParam("code", code)),
		}
	}
}

func cleanCode(raw string) string {
	if len(raw) == 0 || len(raw) > maxCodeLength {
		return ""
	}
	for i := range len(raw) {
		c := raw[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return ""
		}
	}
	return raw
}

func mapHTTPStatus(err error) error {
	var ce *core.ConnectorError
	if errors.As(err, &ce) && (ce.Status == http.StatusUnauthorized || ce.Status == http.StatusForbidden) {
		copyErr := *ce
		copyErr.Code = core.CodeAuthRequired
		return &copyErr
	}
	return err
}

func statusOf(resp *connectors.Response) int {
	if resp == nil {
		return 0
	}
	return resp.Status
}

func isGlobalError(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	var ce *core.ConnectorError
	if !errors.As(err, &ce) {
		return false
	}
	return ce.Code == core.CodeAuthRequired || ce.Code == core.CodeRateLimited
}

func globalUserCode(code string) bool {
	return (authErrorCodes[code] && code != "missing_scope") || code == "ratelimited"
}
