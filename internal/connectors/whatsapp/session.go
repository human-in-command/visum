// What a WhatsApp collection pass checks before it reads (visum#761): GOWA serves chats from its own store, so a device
// that was logged out would answer with nothing new, like a quiet day. One status read per pass tells it, as
// `auth_required`. And a chat whose last message is already behind its cursor is not read again.

package whatsapp

import (
	"context"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// checkSession refuses a pass whose device is not logged in; a status that cannot be read fails the pass the same way
// a chat list would.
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

// chatUnchanged says that GOWA's last message time of a chat is not after the cursor of that chat: nothing new can be
// read there. Both are kept to the second (core.ToUTCISO), so a message in the cursor's own second counts as unchanged
// until a newer one comes. An unknown or unreadable time, or a chat with no cursor time, is read as before.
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
