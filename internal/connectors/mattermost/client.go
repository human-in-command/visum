// Mattermost REST API v4 HTTP client and error mapping.
package mattermost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const apiBasePath = "/api/v4"

func (c *Connector) endpoint(path string, params url.Values) string {
	full := c.settings.baseURL + apiBasePath + path
	if len(params) > 0 {
		full += "?" + params.Encode()
	}
	return full
}

func (c *Connector) getJSON(ctx context.Context, path string, params url.Values, out any) error {
	req := connectors.Request{
		Method:     http.MethodGet,
		URL:        c.endpoint(path, params),
		Credential: c.settings.credential,
		ReadOnly:   true,
	}
	resp, err := c.http.DoJSON(ctx, req, out)
	if err != nil {
		return mapHTTPStatus(err, resp)
	}
	return nil
}

func (c *Connector) postJSON(ctx context.Context, path string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "the read could not be encoded: nothing was sent",
		}
	}
	req := connectors.Request{
		Method:      http.MethodPost,
		URL:         c.endpoint(path, nil),
		Credential:  c.settings.credential,
		Body:        body,
		ContentType: "application/json",
		ReadOnly:    true,
	}
	resp, err := c.http.DoJSON(ctx, req, out)
	if err != nil {
		return mapHTTPStatus(err, resp)
	}
	return nil
}

func (c *Connector) postWriteJSON(ctx context.Context, path string, payload any, out any) (int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "the write could not be encoded: nothing was sent",
		}
	}
	req := connectors.Request{
		Method:      http.MethodPost,
		URL:         c.endpoint(path, nil),
		Credential:  c.settings.credential,
		Body:        body,
		ContentType: "application/json",
		ReadOnly:    false,
	}
	resp, err := c.http.DoJSON(ctx, req, out)
	if err != nil {
		return statusOf(resp), mapHTTPStatus(err, resp)
	}
	return statusOf(resp), nil
}

func (c *Connector) unreadableReply(method, path string, status int, isWrite bool) error {
	req := connectors.Request{
		Method:   method,
		URL:      c.endpoint(path, nil),
		ReadOnly: !isWrite,
	}
	return c.http.UnreadableReply(req, status)
}

func mapHTTPStatus(err error, resp *connectors.Response) error {
	var ce *core.ConnectorError
	if errors.As(err, &ce) {
		if ce.Status == http.StatusUnauthorized {
			copyErr := *ce
			copyErr.Code = core.CodeAuthRequired
			return &copyErr
		}
		return ce
	}
	if resp != nil && resp.Status == http.StatusUnauthorized {
		return &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Status: resp.Status,
			Reason: err.Error(),
		}
	}
	if resp != nil && strings.TrimSpace(string(resp.Body)) != "" {
		return err
	}
	return err
}

func statusOf(resp *connectors.Response) int {
	if resp == nil {
		return 0
	}
	return resp.Status
}
