// A client key with a wake-up subscription reads its own wake-ups, every other caller the main path's
// (visum#433). The owner's terminal lists and opens them all; `welcome` and `state` stay on the main path.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

// The zero value is the main path.
type WakeupView struct {
	KeyID   int64 // a subscribed client key, core.MainWakeupKey for any other caller
	Console bool  // the owner's terminal
}

func (d *DB) SetWakeupView(view WakeupView) { d.wakeupView = view }

func (d *DB) WakeupView() WakeupView { return d.wakeupView }

func (v WakeupView) waiting(alias string) string {
	if v.KeyID != core.MainWakeupKey {
		return alias + ".client_key_id=" + strconv.FormatInt(v.KeyID, 10)
	}
	return "COALESCE(" + alias + ".client_key_id,0) NOT IN (SELECT client_key_id FROM main.wake_subscription)"
}

func (v WakeupView) readable(alias string) string {
	if v.Console {
		return "1=1"
	}
	return v.waiting(alias)
}

// Only the caller a wake-up waits for acknowledges it: the owner's terminal looking at the wake-up
// of a key leaves it to the key.
func (v WakeupView) columns() string {
	return "(SELECT k.label FROM main.client_key k WHERE k.id=reveil.client_key_id) AS client_key_label, " +
		"(" + v.waiting("reveil") + ") AS for_caller"
}

// What one agent was shown says nothing of what another has seen.
func samePathAs(alias string) string {
	return "COALESCE(" + alias + ".client_key_id,0)=COALESCE((SELECT client_key_id FROM main.reveil WHERE id=?),0)"
}
