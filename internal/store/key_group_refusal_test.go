// What the refusal of `group member` names to a key (#797). Pure: the rows are given, no database is opened.

package store

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// The approval is weighed on every use of the group, the refusal names the ones the key sees.
func TestAGroupRefusalNamesTheSeenMandatesOnly(t *testing.T) {
	rows := []map[string]any{
		{"mandat_id": int64(10), "mandat_client_key_id": int64(3), "titre": "Alpha", "envoi": "auto"},
		{"mandat_id": int64(11), "mandat_client_key_id": int64(4), "titre": "Beta", "envoi": "auto"},
	}
	all, shown := (&DB{keyCaller: core.KeyCaller{ID: 3, Role: core.RoleSender}}).groupContextUsages(rows)
	if len(all) != 2 || len(shown) != 1 || *shown[0].Mandate != 10 {
		t.Errorf("a key: got %v and %v", all, shown)
	}
	if all, shown := (&DB{}).groupContextUsages(rows); len(all) != 2 || len(shown) != 2 {
		t.Errorf("no key: got %v and %v", all, shown)
	}
}
