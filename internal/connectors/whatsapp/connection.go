package whatsapp

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorConnectionProbe = (*Connector)(nil)

const pairingInstruction = "On the phone: WhatsApp > Linked devices > Link a device > " +
	"Link with phone number instead, then enter the pairing code."

type deviceState struct {
	connected bool
	id        string
	jid       string
	slots     []core.Value
}

func (c *Connector) ConnectionCheck(ctx context.Context, stateOnly bool, rights core.OrderedObject) (core.OrderedObject, error) {
	device, err := c.deviceState(ctx)
	if err != nil {
		return core.OrderedObject{}, err
	}
	if stateOnly {
		out := core.NewOrderedObject(
			core.Field{Key: "connecte", Value: core.BoolValue(device.connected)},
			core.Field{Key: "appareil", Value: optionalString(device.id)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "jid", Value: optionalString(device.jid)},
			core.Field{Key: "droits", Value: core.ObjectValue(rights)},
		)
		if len(device.slots) > 0 {
			out.Set("appareils", core.ListValue(device.slots))
		}
		return out, nil
	}
	if device.connected {
		return core.NewOrderedObject(
			core.Field{Key: "connecte", Value: core.BoolValue(true)},
			core.Field{Key: "appairage", Value: core.BoolValue(false)},
			core.Field{Key: "appareil", Value: optionalString(device.id)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "droits", Value: core.ObjectValue(rights)},
		), nil
	}
	return c.pair(ctx, device.id, rights)
}

func optionalString(text string) core.Value {
	if text == "" {
		return core.NullValue()
	}
	return core.StringValue(text)
}

func (c *Connector) deviceState(ctx context.Context) (deviceState, error) {
	if c.settings.deviceID == "" {
		return c.slotStates(ctx)
	}
	req, resp, err := c.doGetDeviceJSON(ctx, "/devices/"+wire.QuotePath(c.settings.deviceID)+"/status")
	if err != nil {
		return deviceState{}, err
	}
	if err := c.readable(req, resp); err != nil {
		return deviceState{}, err
	}
	status, _ := resultsObject(resp.Body)
	// `is_connected` only means the socket is up: pairing is done only when logged in.
	id := wire.RawString(status["device_id"])
	if id == "" {
		id = c.settings.deviceID
	}
	return deviceState{connected: wire.Bool(status["is_logged_in"]), id: id,
		jid: normalizeJID(wire.RawString(status["jid"]))}, nil
}

func (c *Connector) slotStates(ctx context.Context) (deviceState, error) {
	req, resp, err := c.doGetJSON(ctx, "/devices", url.Values{"limit": {"100"}, "offset": {"0"}}, 0)
	if err != nil {
		return deviceState{}, err
	}
	items, _, ok := extractResults(resp.Body)
	if !ok {
		return deviceState{}, c.client.UnreadableReply(req, resp.Status)
	}
	var out deviceState
	for _, item := range items {
		state := wire.RawString(item["state"])
		id := wire.RawString(item["id"])
		if id == "" {
			id = wire.RawString(item["device_id"])
		}
		jid := normalizeJID(wire.RawString(item["jid"]))
		out.connected = out.connected || state == "logged_in"
		if out.id == "" && id != "" {
			out.id, out.jid = id, jid
		}
		out.slots = append(out.slots, core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.StringValue(id)},
			core.Field{Key: "connecte", Value: core.BoolValue(state == "logged_in")},
			core.Field{Key: "etat", Value: optionalString(state)},
			core.Field{Key: "jid", Value: optionalString(jid)},
		)))
	}
	return out, nil
}

func (c *Connector) readable(req connectors.Request, resp *connectors.Response) error {
	if _, ok := wire.DecodeJSON(resp.Body); !ok && len(strings.TrimSpace(string(resp.Body))) > 0 {
		return c.client.UnreadableReply(req, resp.Status)
	}
	return nil
}

// The pairing code is shown once: it is never stored nor logged.
func (c *Connector) pair(ctx context.Context, deviceID string, rights core.OrderedObject) (core.OrderedObject, error) {
	if c.settings.phone == "" {
		return core.OrderedObject{}, &core.ConnectorError{Code: core.CodeAuthRequired,
			Reason: c.tr.M("msg.whatsapp.pairing_needed")}
	}
	if deviceID == "" {
		created, err := c.pairingPost(ctx, "/devices", map[string]any{})
		if err != nil {
			return core.OrderedObject{}, err
		}
		deviceID = wire.RawString(wire.FirstField(created, "device_id", "id"))
		if deviceID == "" {
			return core.OrderedObject{}, c.pairingFailed("no_device")
		}
	}
	reply, err := c.pairingPost(ctx, "/devices/"+wire.QuotePath(deviceID)+"/login/code",
		map[string]any{"phone": strings.TrimLeft(c.settings.phone, "+")})
	if err != nil {
		return core.OrderedObject{}, err
	}
	code := wire.String(wire.FirstField(reply, "pair_code", "pairing_code", "code_appairage"))
	if code == "" {
		return core.OrderedObject{}, c.pairingFailed("no_code")
	}
	return core.NewOrderedObject(
		core.Field{Key: "connecte", Value: core.BoolValue(false)},
		core.Field{Key: "appairage", Value: core.BoolValue(true)},
		core.Field{Key: "code_appairage", Value: core.StringValue(code)},
		core.Field{Key: "consigne", Value: core.StringValue(pairingInstruction)},
		core.Field{Key: "appareil", Value: core.StringValue(deviceID)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "droits", Value: core.ObjectValue(rights)},
	), nil
}

func (c *Connector) pairingPost(ctx context.Context, path string, payload map[string]any) (map[string]any, error) {
	req, resp, err := c.doPostWrite(ctx, path, payload, nil)
	if err == nil {
		err = c.readable(req, resp)
	}
	if err != nil {
		var cause *core.ConnectorError
		if !errors.As(err, &cause) {
			return nil, err
		}
		detail := "externe" //nolint:misspell // internal error code the reference shows when no answer came
		if cause.Status != 0 {
			detail = "HTTP " + strconv.Itoa(cause.Status)
		}
		return nil, c.pairingFailed(detail)
	}
	reply, _ := resultsObject(resp.Body)
	return reply, nil
}

func (c *Connector) pairingFailed(detail string) error {
	return &core.ConnectorError{Code: core.CodeAuthRequired,
		Reason: c.tr.M("msg.whatsapp.pairing_failed", core.StringParam("detail", detail))}
}
