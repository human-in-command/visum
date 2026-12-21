// The live Google Messages connection check of `visum connection` (`connexion` of
// `assistant/connecteurs/gmessages/auth.py`): read-only `GET /status`. Pairing is done on the bridge host, never here.

package gmessages

import (
	"context"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorConnectionProbe = (*Connector)(nil)

const (
	stateConnected = "connected"
	stateRevoked   = "revoked"
	stateUnpaired  = "unpaired"
)

// ConnectionCheck reads the bridge and session state. Without stateOnly, a session that is not ready is a failure:
// authentication when it is unpaired or revoked, the connector otherwise.
func (c *Connector) ConnectionCheck(ctx context.Context, stateOnly bool, rights core.OrderedObject) (core.OrderedObject, error) {
	status, err := c.status(ctx)
	if err != nil {
		return core.OrderedObject{}, err
	}
	state := strings.ToLower(strings.TrimSpace(wire.RawString(status["state"])))
	if state == "" {
		state = "unknown"
	}
	paired := wire.Bool(status["paired"])
	responding := wire.Bool(status["phone_responding"])
	revoked := wire.Bool(status["session_revoked"]) || state == stateRevoked
	connected := paired && wire.Bool(status["logged_in"]) && wire.Bool(status["connected"]) && responding &&
		state == stateConnected && !revoked

	out := core.NewOrderedObject(
		core.Field{Key: "connecte", Value: core.BoolValue(connected)},
		core.Field{Key: "bridge_state", Value: core.StringValue(state)},
		core.Field{Key: "paired", Value: core.BoolValue(paired)},
		core.Field{Key: "phone_responding", Value: core.BoolValue(responding)},
		core.Field{Key: "bridge_read_only", Value: core.BoolValue(wire.Bool(status["read_only_mode"]))},
		core.Field{Key: "sims", Value: core.ListValue(c.simPhones(status["sims"]))},
		core.Field{Key: "droits", Value: core.ObjectValue(rights)},
	)
	if smsApp := status["is_default_sms_app"]; smsApp != nil {
		out.Set("default_sms_app", core.BoolValue(wire.Bool(smsApp)))
	}
	switch {
	case stateOnly || connected:
		return out, nil
	case revoked || !paired || state == stateUnpaired:
		return core.OrderedObject{}, &core.ConnectorError{Code: core.CodeAuthRequired,
			Reason: c.tr.M("msg.gmessages.pairing_needed")}
	default:
		return core.OrderedObject{}, &core.ConnectorError{Code: core.CodeExternal,
			Reason: c.tr.T("msg.gmessages.bridge_unavailable", core.StringParam("state", state))}
	}
}

// status is the `results` object of `GET /status`, empty when the answer has none.
func (c *Connector) status(ctx context.Context) (map[string]any, error) {
	req, resp, err := c.get(ctx, "/status", nil, 0, "application/json")
	if err != nil {
		return nil, err
	}
	if _, ok := wire.DecodeJSON(resp.Body); !ok && len(strings.TrimSpace(string(resp.Body))) > 0 {
		return nil, c.client.UnreadableReply(req, resp.Status)
	}
	status, _ := parseObject(resp.Body)
	return status, nil
}

// simPhones are the numbers of the SIM cards the bridge lists, each once.
func (c *Connector) simPhones(raw any) []core.Value {
	list, _ := raw.([]any)
	var phones []string
	for _, sim := range wire.ToObjects(list) {
		phone := c.phones().participantPhone(sim["phone_number"], sim["formatted_number"], "phone")
		if phone != "" && !slices.Contains(phones, phone) {
			phones = append(phones, phone)
		}
	}
	out := make([]core.Value, len(phones))
	for i, phone := range phones {
		out[i] = core.StringValue(phone)
	}
	return out
}
