// A logged-out device answers with nothing new, like a quiet day (visum#761).

package whatsapp

import (
	"context"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func (c *Connector) checkSession(ctx context.Context) error {
	device, err := c.deviceState(ctx)
	if err != nil {
		return err
	}
	if !device.connected {
		return &core.ConnectorError{Code: core.CodeAuthRequired, Reason: c.tr.M("msg.whatsapp.pairing_needed")}
	}
	return nil
}

// Both are kept to the second (core.ToUTCISO): a message in the cursor's second counts as unchanged.
func chatUnchanged(raw map[string]any, prev chatCursor) bool {
	if prev.TS == "" {
		return false
	}
	last := parseInstantISO(wire.FirstField(raw, "last_message_time"))
	if last == "" {
		return false
	}
	lastAt, err := core.ParseUTC(last)
	if err != nil {
		return false
	}
	cursorAt, err := core.ParseUTC(prev.TS)
	if err != nil {
		return false
	}
	return !lastAt.After(cursorAt)
}
