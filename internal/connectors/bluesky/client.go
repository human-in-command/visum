// AT Protocol XRPC session lifecycle, PDS resolution, and error mapping.
package bluesky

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

const (
	createSessionNSID  = "com.atproto.server.createSession"
	refreshSessionNSID = "com.atproto.server.refreshSession"
	maxXRPCErrorBytes  = 8192
)

type didDocument struct {
	Service []struct {
		ID              string `json:"id"`
		Type            string `json:"type"`
		ServiceEndpoint string `json:"serviceEndpoint"`
	} `json:"service"`
}

type sessionReply struct {
	AccessJwt  string       `json:"accessJwt"`
	RefreshJwt string       `json:"refreshJwt"`
	Handle     string       `json:"handle"`
	DID        string       `json:"did"`
	Email      string       `json:"email"`
	DIDDoc     *didDocument `json:"didDoc"`
}

type xrpcErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

type expiredTokenError struct {
	err *core.ConnectorError
}

func (e expiredTokenError) Error() string { return e.err.Error() }

func (e expiredTokenError) Unwrap() error { return e.err }

func (c *Connector) ensureSession(ctx context.Context) (sessionState, error) {
	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	if c.session != nil {
		return *c.session, nil
	}
	sess, err := c.createSession(ctx)
	if err != nil {
		return sessionState{}, err
	}
	c.session = &sess
	return sess, nil
}

func (c *Connector) createSession(ctx context.Context) (sessionState, error) {
	payload := struct {
		Identifier string `json:"identifier"`
		Password   string `json:"password"`
	}{
		Identifier: c.settings.handle,
		Password:   c.settings.appPassword,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return sessionState{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "the session request could not be encoded",
		}
	}
	endpoint := c.settings.pdsURL + "/xrpc/" + createSessionNSID
	req := connectors.Request{
		Method:      http.MethodPost,
		URL:         endpoint,
		Body:        body,
		ContentType: "application/json",
		ReadOnly:    false,
	}
	var reply sessionReply
	resp, err := c.http.DoJSON(ctx, req, &reply)
	if err != nil {
		return sessionState{}, certain(c.mapXRPCError(err, resp, false))
	}
	return c.sessionFromReply(reply, c.settings.pdsURL)
}

func (c *Connector) refreshSession(ctx context.Context, failedAccessJwt string) (sessionState, error) {
	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	if c.session != nil && c.session.accessJwt != failedAccessJwt {
		return *c.session, nil
	}
	if c.session == nil || strings.TrimSpace(c.session.refreshJwt) == "" {
		return sessionState{}, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: "bluesky: session refresh unavailable",
		}
	}
	prev := *c.session
	req := connectors.Request{
		Method:     http.MethodPost,
		URL:        prev.pdsURL + "/xrpc/" + refreshSessionNSID,
		Credential: connectors.BearerCredential(prev.refreshJwt),
		ReadOnly:   false,
	}
	var reply sessionReply
	resp, err := c.http.DoJSON(ctx, req, &reply)
	if err != nil {
		mapped := certain(c.mapXRPCError(err, resp, true))
		if mapped.Code == core.CodeAuthRequired {
			c.session = nil
		}
		return sessionState{}, mapped
	}
	next, err := c.sessionFromReply(reply, prev.pdsURL)
	if err != nil {
		c.session = nil
		return sessionState{}, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: err.Error(),
		}
	}
	if next.email == "" {
		next.email = prev.email
	}
	c.session = &next
	return next, nil
}

func (c *Connector) sessionFromReply(reply sessionReply, fallbackPDS string) (sessionState, error) {
	access := strings.TrimSpace(reply.AccessJwt)
	did := strings.TrimSpace(reply.DID)
	if access == "" || !isValidDID(did) {
		return sessionState{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "bluesky: invalid session response",
		}
	}
	pdsURL := fallbackPDS
	if resolved := c.resolvePDSFromDIDDoc(reply.DIDDoc); resolved != "" {
		pdsURL = resolved
	}
	return sessionState{
		did:        did,
		handle:     strings.TrimSpace(reply.Handle),
		email:      strings.TrimSpace(reply.Email),
		pdsURL:     pdsURL,
		accessJwt:  access,
		refreshJwt: strings.TrimSpace(reply.RefreshJwt),
	}, nil
}

func (c *Connector) resolvePDSFromDIDDoc(doc *didDocument) string {
	if doc == nil {
		return ""
	}
	for _, svc := range doc.Service {
		id := strings.TrimSpace(svc.ID)
		if id != "#atproto_pds" && !strings.HasSuffix(id, "#atproto_pds") {
			continue
		}
		svcType := strings.TrimSpace(svc.Type)
		if svcType != "" && svcType != "AtprotoPersonalDataServer" {
			continue
		}
		parsed, err := checkPDSURL(svc.ServiceEndpoint, c.tr)
		if err == nil {
			return strings.TrimRight(parsed.String(), "/")
		}
	}
	return ""
}

func (c *Connector) chatGetJSON(ctx context.Context, nsid string, params url.Values, out any) error {
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return err
	}
	err = c.doChatGet(ctx, sess, nsid, params, out)
	var expired expiredTokenError
	if errors.As(err, &expired) {
		refreshed, refreshErr := c.refreshSession(ctx, sess.accessJwt)
		if refreshErr != nil {
			return refreshErr
		}
		return c.doChatGet(ctx, refreshed, nsid, params, out)
	}
	return err
}

func (c *Connector) doChatGet(ctx context.Context, sess sessionState, nsid string, params url.Values, out any) error {
	endpoint := xrpcEndpoint(sess.pdsURL, nsid, params)
	req := connectors.Request{
		Method:     http.MethodGet,
		URL:        endpoint,
		Header:     http.Header{ChatProxyHeader: {ChatProxyValue}},
		Credential: connectors.BearerCredential(sess.accessJwt),
		ReadOnly:   true,
	}
	resp, err := c.http.DoJSON(ctx, req, out)
	if err != nil {
		return c.mapXRPCError(err, resp, false)
	}
	return nil
}

func (c *Connector) postChatWriteWithSession(
	ctx context.Context, sess sessionState, nsid string, payload any, out any,
) (int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "the write could not be encoded: nothing was sent",
		}
	}
	req := connectors.Request{
		Method:      http.MethodPost,
		URL:         xrpcEndpoint(sess.pdsURL, nsid, nil),
		Header:      http.Header{ChatProxyHeader: {ChatProxyValue}},
		Credential:  connectors.BearerCredential(sess.accessJwt),
		Body:        body,
		ContentType: "application/json",
		ReadOnly:    false,
	}
	resp, err := c.http.DoJSON(ctx, req, out)
	if err != nil {
		return statusOf(resp), c.mapXRPCError(err, resp, true)
	}
	return statusOf(resp), nil
}

func (c *Connector) unreadableReply(method, endpoint string, status int, isWrite bool) error {
	req := connectors.Request{
		Method:   method,
		URL:      endpoint,
		ReadOnly: !isWrite,
	}
	return c.http.UnreadableReply(req, status)
}

func (c *Connector) mapXRPCError(err error, resp *connectors.Response, isWrite bool) error {
	status := statusOf(resp)
	xrpcErr := parseXRPCError(resp)
	if isBadTokenScope(xrpcErr) {
		return &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Status: status,
			Reason: c.tr.M("msg.bluesky.bad_token_scope"),
		}
	}
	if (status == http.StatusBadRequest || status == http.StatusUnauthorized) && xrpcErr.Error == "ExpiredToken" {
		ce := &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Status: status,
			Reason: "bluesky: expired token",
		}
		if isWrite {
			return ce
		}
		return expiredTokenError{err: ce}
	}
	if status == http.StatusUnauthorized || isAuthXRPCError(xrpcErr.Error) {
		return &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Status: status,
			Reason: safeAuthReason(xrpcErr.Error),
		}
	}
	if status == http.StatusForbidden {
		return &core.ConnectorError{
			Code:   core.CodeExternal,
			Status: status,
			Reason: "bluesky: forbidden",
		}
	}
	var ce *core.ConnectorError
	if errors.As(err, &ce) {
		return ce
	}
	return err
}

func parseXRPCError(resp *connectors.Response) xrpcErrorBody {
	if resp == nil || len(resp.Body) == 0 || len(resp.Body) > maxXRPCErrorBytes {
		return xrpcErrorBody{}
	}
	var parsed xrpcErrorBody
	if json.Unmarshal(resp.Body, &parsed) != nil {
		return xrpcErrorBody{}
	}
	parsed.Error = strings.TrimSpace(parsed.Error)
	parsed.Message = strings.TrimSpace(parsed.Message)
	return parsed
}

func isBadTokenScope(xrpcErr xrpcErrorBody) bool {
	return strings.Contains(strings.ToLower(xrpcErr.Message), "bad token scope") ||
		strings.Contains(strings.ToLower(xrpcErr.Error), "bad token scope")
}

func isAuthXRPCError(code string) bool {
	switch code {
	case "InvalidToken", "AuthenticationRequired", "AccountTakedown", "AuthFactorTokenRequired":
		return true
	default:
		return false
	}
}

func safeAuthReason(code string) string {
	if code != "" {
		return "bluesky: authentication required (" + code + ")"
	}
	return "bluesky: authentication required"
}

func xrpcEndpoint(pdsURL, nsid string, params url.Values) string {
	full := pdsURL + "/xrpc/" + nsid
	if len(params) > 0 {
		full += "?" + params.Encode()
	}
	return full
}

func certain(err error) *core.ConnectorError {
	if err == nil {
		return nil
	}
	var ce *core.ConnectorError
	if errors.As(err, &ce) {
		copyErr := *ce
		if copyErr.Code == core.CodeWriteUncertain {
			copyErr.Code = core.CodeExternal
		}
		if copyErr.Status >= http.StatusInternalServerError {
			copyErr.Status = 0
		}
		return &copyErr
	}
	return &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
}

func statusOf(resp *connectors.Response) int {
	if resp == nil {
		return 0
	}
	return resp.Status
}
