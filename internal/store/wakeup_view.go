// Whose wake-ups a call reads (visum#433): a client key with a wake-up subscription reads its own, every other caller
// those of the main path. The owner's terminal lists and opens them all, each with the label of its key, while the
// open wake-ups of `welcome` and `state` stay those of the main path there too. With no subscription the main path
// holds every wake-up, so each read answers as it did before.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

// WakeupView is the caller of a wake-up read. The zero value is the main path.
type WakeupView struct {
	KeyID   int64 // a subscribed client key, core.MainWakeupKey for any other caller
	Console bool  // the owner's terminal
}

// SetWakeupView says who the wake-up reads of this depot are for.
func (d *DB) SetWakeupView(view WakeupView) { d.wakeupView = view }

// WakeupView answers who the wake-up reads of this depot are for.
func (d *DB) WakeupView() WakeupView { return d.wakeupView }

// waiting keeps the wake-ups that wait for the caller, alias naming `reveil` in the query.
func (v WakeupView) waiting(alias string) string {
	if v.KeyID != core.MainWakeupKey {
		return alias + ".client_key_id=" + strconv.FormatInt(v.KeyID, 10)
	}
	return "COALESCE(" + alias + ".client_key_id,0) NOT IN (SELECT client_key_id FROM main.wake_subscription)"
}

// readable keeps the wake-ups the caller may list and open.
func (v WakeupView) readable(alias string) string {
	if v.Console {
		return "1=1"
	}
	return v.waiting(alias)
}

// columns are what a wake-up read adds to the row: the label of the key it belongs to, NULL on the main path, and
// whether it waits for the caller, who alone acknowledges it: the owner's terminal looking at the wake-up of a key
// leaves it to the key.
func (v WakeupView) columns() string {
	return "(SELECT k.label FROM main.client_key k WHERE k.id=reveil.client_key_id) AS client_key_label, " +
		"(" + v.waiting("reveil") + ") AS for_caller"
}

// samePathAs keeps the wake-ups of the path the wake-up given as parameter belongs to: what one agent was shown says
// nothing of what another has seen.
func samePathAs(alias string) string {
	return "COALESCE(" + alias + ".client_key_id,0)=COALESCE((SELECT client_key_id FROM main.reveil WHERE id=?),0)"
}
