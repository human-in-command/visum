// Pure tests of the wake-up rows each path of a pass holds (visum#433). No SQLite database is opened.

package store

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestPathOwnsItsWakeups(t *testing.T) {
	none := wakeupPathSet{}
	if got := none.owns("r", core.MainWakeupKey); got != "1=1" {
		t.Errorf("with no subscription the main path holds every wake-up: %s", got)
	}
	two := wakeupPathSet{keys: []core.WakeupKey{{ID: 3}, {ID: 5}}}
	for keyID, want := range map[int64]string{
		core.MainWakeupKey: "COALESCE(r.client_key_id,0) NOT IN (3,5)", 3: "r.client_key_id=3", 5: "r.client_key_id=5",
	} {
		if got := two.owns("r", keyID); got != want {
			t.Errorf("path %d: got %s, want %s", keyID, got, want)
		}
	}
	if ids := two.ids(); len(ids) != 3 || ids[0] != core.MainWakeupKey || ids[2] != 5 {
		t.Errorf("paths: %v", ids)
	}
}
