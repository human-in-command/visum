// HTTP API client for Lark (Feishu): envelope decoding, single read token retry, and error mapping.
package lark

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	codeNotFound = "not_found"

	larkCodeRateLimit = 99991400
)

type apiEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type apiClient struct {
	http     *connectors.Client
	tokens   *connectors.TokenKeeper
	settings settings
	tr       *core.Translator
}

func (a *apiClient) getJSON(ctx context.Context, apiPath string, params url.Values, out any) error {
	req, err := a.buildRequest(http.MethodGet, apiPath, params, nil, 0, true)
	if err != nil {
		return err
	}
	req.Header = http.Header{"Accept": {"application/json"}}
	resp, err := a.sendRead(ctx, req)
	if err != nil {
		return err
	}
	var env apiEnvelope
	if len(bytes.TrimSpace(resp.Body)) == 0 || json.Unmarshal(resp.Body, &env) != nil {
		return a.http.UnreadableReply(req, resp.Status)
	}
	if env.Code != 0 {
		return a.mapEnvelopeError(env.Code, resp.Status)
	}
	if out != nil && len(bytes.TrimSpace(env.Data)) > 0 {
		if json.Unmarshal(env.Data, out) != nil {
			return a.http.UnreadableReply(req, resp.Status)
		}
	}
	return nil
}

func (a *apiClient) getBinary(
	ctx context.Context, apiPath string, params url.Values, maxBytes int64,
) (*connectors.Response, error) {
	req, err := a.buildRequest(http.MethodGet, apiPath, params, nil, maxBytes, true)
	if err != nil {
		return nil, err
	}
	resp, err := a.sendRead(ctx, req)
	if err != nil {
		return nil, err
	}
	if isJSONContentType(resp.Header.Get("Content-Type")) {
		var env apiEnvelope
		if json.Unmarshal(resp.Body, &env) == nil && env.Code != 0 {
			return nil, a.mapEnvelopeError(env.Code, resp.Status)
		}
	}
	return resp, nil
}

func (a *apiClient) postWriteJSON(
	ctx context.Context, apiPath string, params url.Values, body any, out any,
) (int, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return 0, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "the write could not be encoded: nothing was sent",
		}
	}
	req, err := a.buildRequest(http.MethodPost, apiPath, params, encoded, 0, false)
	if err != nil {
		return 0, err
	}
	req.ContentType = "application/json; charset=utf-8"
	req.Header = http.Header{"Accept": {"application/json"}}
	if req.Credential, err = a.tokens.Credential(ctx); err != nil {
		return 0, certain(err)
	}
	resp, err := a.http.Do(ctx, req)
	if err != nil {
		return 0, a.mapHTTPFailure(err, resp, true)
	}
	var env apiEnvelope
	if len(bytes.TrimSpace(resp.Body)) == 0 || json.Unmarshal(resp.Body, &env) != nil {
		return 0, a.http.UnreadableReply(req, resp.Status)
	}
	if env.Code != 0 {
		return 0, a.mapEnvelopeError(env.Code, resp.Status)
	}
	if out != nil && len(bytes.TrimSpace(env.Data)) > 0 {
		if json.Unmarshal(env.Data, out) != nil {
			return 0, a.http.UnreadableReply(req, resp.Status)
		}
	}
	return resp.Status, nil
}

func (a *apiClient) buildRequest(
	method, apiPath string, params url.Values, body []byte, maxBytes int64, readOnly bool,
) (connectors.Request, error) {
	address := a.settings.apiBase + "/" + strings.TrimLeft(apiPath, "/")
	if len(params) > 0 {
		address += "?" + params.Encode()
	}
	parsed, err := connectors.CheckURL(address, a.tr)
	if err != nil {
		return connectors.Request{}, err
	}
	if parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, a.settings.apiHost) {
		return connectors.Request{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "Lark request points outside configured host: it was not sent",
		}
	}
	return connectors.Request{
		Method:   method,
		URL:      address,
		Body:     body,
		ReadOnly: readOnly,
		MaxBytes: maxBytes,
	}, nil
}

// sendRead executes a read request and performs at most one token refresh when the token is expired.
func (a *apiClient) sendRead(ctx context.Context, req connectors.Request) (*connectors.Response, error) {
	var err error
	if req.Credential, err = a.tokens.Credential(ctx); err != nil {
		return nil, err
	}
	resp, err := a.http.Do(ctx, req)
	if shouldRefreshOnRead(resp) {
		if req.Credential, err = a.tokens.Replace(ctx, req.Credential); err != nil {
			return nil, err
		}
		resp, err = a.http.Do(ctx, req)
	}
	if err != nil {
		return nil, a.mapHTTPFailure(err, resp, false)
	}
	return resp, nil
}

func shouldRefreshOnRead(resp *connectors.Response) bool {
	if resp == nil {
		return false
	}
	if resp.Status == http.StatusUnauthorized {
		return true
	}
	if (resp.Status == http.StatusOK || resp.Status == http.StatusBadRequest) &&
		(isJSONContentType(resp.Header.Get("Content-Type")) || bytes.HasPrefix(bytes.TrimSpace(resp.Body), []byte("{"))) {
		var env apiEnvelope
		if json.Unmarshal(resp.Body, &env) == nil && isExpiredTokenCode(env.Code) {
			return true
		}
	}
	return false
}

func (a *apiClient) mapHTTPFailure(err error, resp *connectors.Response, isWrite bool) error {
	var failure *core.ConnectorError
	if !errors.As(err, &failure) {
		return err
	}
	if isWrite && (failure.Code == core.CodeWriteUncertain || failure.Status >= http.StatusInternalServerError) {
		return failure
	}
	if resp != nil && len(bytes.TrimSpace(resp.Body)) > 0 {
		var env apiEnvelope
		if json.Unmarshal(resp.Body, &env) == nil && env.Code != 0 {
			mapped := a.mapEnvelopeError(env.Code, failure.Status)
			if failure.RetryAfter != nil {
				mapped.RetryAfter = failure.RetryAfter
			}
			return mapped
		}
	}
	if failure.Status == http.StatusNotFound {
		copied := *failure
		copied.Code = codeNotFound
		return &copied
	}
	return failure
}

func (a *apiClient) mapEnvelopeError(code, status int) *core.ConnectorError {
	errCode := core.CodeExternal
	errStatus := status
	switch {
	case isAuthErrorCode(code):
		errCode = core.CodeAuthRequired
	case code == larkCodeRateLimit:
		errCode = core.CodeRateLimited
	case isNotFoundErrorCode(code):
		errCode = codeNotFound
		if errStatus < 400 {
			errStatus = http.StatusNotFound
		}
	}
	return &core.ConnectorError{
		Code:       errCode,
		Status:     errStatus,
		RemoteCode: strconv.Itoa(code),
		Reason:     a.tr.T("msg.lark.api_error", core.IntParam("code", int64(code))),
	}
}

func (a *apiClient) unreadableReply(method, apiPath string, status int, isWrite bool) error {
	return a.http.UnreadableReply(connectors.Request{
		Method:   method,
		URL:      a.settings.apiBase + "/" + strings.TrimLeft(apiPath, "/"),
		ReadOnly: !isWrite,
	}, status)
}

func isExpiredTokenCode(code int) bool {
	switch code {
	case 99991663, 99991664, 99991668, 99991677:
		return true
	default:
		return false
	}
}

func isAuthErrorCode(code int) bool {
	if isExpiredTokenCode(code) {
		return true
	}
	switch code {
	case 99991661, 99991665, 99991672:
		return true
	default:
		return false
	}
}

func isNotFoundErrorCode(code int) bool {
	switch code {
	case 230011, 232001, 234001:
		return true
	default:
		return false
	}
}

func isJSONContentType(header string) bool {
	return strings.Contains(strings.ToLower(header), "application/json")
}

func certain(err error) *core.ConnectorError {
	told := &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		copied := *failure
		told = &copied
	}
	if told.Code == core.CodeWriteUncertain {
		told.Code = core.CodeExternal
	}
	if told.Status >= http.StatusInternalServerError {
		told.Status = 0
	}
	return told
}
