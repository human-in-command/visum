// The live SMS Gateway connection check of `visum connection` (`connexion` of
// `assistant/connecteurs/sms_gateway/auth.py`): read-only `GET /health`, `GET /inbox?limit=1` when the gateway has no
// health route.

package smsgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorConnectionProbe = (*Connector)(nil)

// ConnectionCheck asks the gateway whether it answers, and refuses one that says it is failing.
func (c *Connector) ConnectionCheck(ctx context.Context, stateOnly bool, rights core.OrderedObject) (core.OrderedObject, error) {
	out := core.NewOrderedObject(
		core.Field{Key: "connecte", Value: core.BoolValue(true)},
		core.Field{Key: "droits", Value: core.ObjectValue(rights)},
	)
	if stateOnly {
		return out, nil
	}
	health, err := c.health(ctx)
	if err != nil {
		return core.OrderedObject{}, err
	}
	send := ""
	if value, ok := rights.Get("envoi"); ok {
		send = value.Text
	}
	out.Set("envoi", core.StringValue(send))
	out.Set("sante", core.ObjectValue(health))
	return out, nil
}

// health reads the health object, empty when the answer is not an object.
func (c *Connector) health(ctx context.Context) (core.OrderedObject, error) {
	body, err := c.healthBody(ctx, "/health", nil)
	var failure *core.ConnectorError
	if errors.As(err, &failure) && failure.Status == http.StatusNotFound {
		body, err = c.healthBody(ctx, "/inbox", url.Values{"limit": {"1"}})
	}
	if err != nil {
		return core.OrderedObject{}, c.healthFailure(err)
	}
	health := core.NewOrderedObject()
	if json.Unmarshal(body, &health) != nil {
		return core.NewOrderedObject(), nil //nolint:nilerr // an answer that is no object tells nothing about health
	}
	if status, ok := health.Get("status"); ok && strings.EqualFold(status.Text, "fail") {
		return core.OrderedObject{}, &core.ConnectorError{Code: core.CodeExternal,
			Reason: c.tr.T("msg.sms_gateway.health_failed", core.StringParam("detail", "fail"))}
	}
	return health, nil
}

func (c *Connector) healthBody(ctx context.Context, path string, params url.Values) ([]byte, error) {
	req, resp, err := c.get(ctx, path, params, 0, "application/json")
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(resp.Body))) == 0 {
		return []byte("{}"), nil
	}
	if !json.Valid(resp.Body) {
		return nil, c.client.UnreadableReply(req, resp.Status)
	}
	return resp.Body, nil
}

// healthFailure tells a failed health read, keeping the code, status and wait of the failure.
func (c *Connector) healthFailure(err error) error {
	var cause *core.ConnectorError
	if !errors.As(err, &cause) {
		return err
	}
	detail := "ErreurConnecteur" //nolint:misspell // exception name the reference shows as the detail
	if cause.Status != 0 {
		detail = "HTTP " + strconv.Itoa(cause.Status)
	}
	return &core.ConnectorError{Code: cause.Code, Status: cause.Status, RetryAfter: cause.RetryAfter,
		Reason: c.tr.T("msg.sms_gateway.health_failed", core.StringParam("detail", detail))}
}
