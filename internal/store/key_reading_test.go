// What a key reads of the sends and the mandates of another (#797). Pure: the rows are given, no database is opened.

package store

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func deliveryRows() []map[string]any {
	return []map[string]any{
		{"id": int64(1), "client_key_id": int64(3), "mandat_id": int64(10), "mandat_client_key_id": int64(3),
			"mandat": "Alpha", "supervision": "daily"},
		{"id": int64(2), "client_key_id": int64(4), "mandat_id": int64(11), "mandat_client_key_id": int64(4),
			"mandat": "Beta", "supervision": "daily"},
		{"id": int64(3), "client_key_id": nil, "mandat_id": int64(12), "mandat_client_key_id": nil,
			"mandat": "Gamma", "supervision": "daily"},
	}
}

func TestAKeyReadsAndMarksItsOwnSendsOnly(t *testing.T) {
	for _, role := range []string{core.RoleDrafter, core.RoleSender} {
		d := &DB{keyCaller: core.KeyCaller{ID: 3, Role: role}}
		rows := d.ownDeliveries(deliveryRows())
		if len(rows) != 1 || mustInt(rows[0], "id") != 1 || rows[0]["mandat"] != "Alpha" {
			t.Errorf("%s: got %v", role, rows)
		}
	}
}

func TestWhoGovernsKeepsEverySend(t *testing.T) {
	for _, by := range []core.KeyCaller{{}, {ID: 9, Role: core.RoleOwner}, {ID: 9, Role: core.RoleAdmin}} {
		rows := (&DB{keyCaller: by}).ownDeliveries(deliveryRows())
		if len(rows) != 3 || rows[1]["mandat"] != "Beta" || rows[2]["mandat"] != "Gamma" {
			t.Errorf("%+v: got %v", by, rows)
		}
	}
}

// A send of the key under a mandate it does not see keeps its line, without the mandate.
func TestAnOwnSendHidesAnUnseenMandate(t *testing.T) {
	d := &DB{keyCaller: core.KeyCaller{ID: 3, Role: core.RoleSender}}
	given := []map[string]any{{"id": int64(1), "client_key_id": int64(3), "mandat_id": int64(12),
		"mandat_client_key_id": nil, "mandat": "Gamma", "supervision": "daily"}}
	rows := d.ownDeliveries(given)
	if len(rows) != 1 || rows[0]["mandat"] != nil || rows[0]["mandat_id"] != nil || rows[0]["supervision"] != nil {
		t.Errorf("got %v", rows)
	}
	if given[0]["mandat"] != "Gamma" {
		t.Error("the rows given were changed")
	}
}

func TestGroupUsagesOfAKey(t *testing.T) {
	rows := []map[string]any{
		{"mandat_id": nil, "mandat_client_key_id": nil},
		{"mandat_id": int64(10), "mandat_client_key_id": int64(3)},
		{"mandat_id": int64(11), "mandat_client_key_id": int64(4)},
		{"mandat_id": int64(12), "mandat_client_key_id": nil},
	}
	if got := (&DB{keyCaller: core.KeyCaller{ID: 3, Role: core.RoleDrafter}}).seenGroupUsages(rows); len(got) != 2 ||
		got[0]["mandat_id"] != nil || mustInt(got[1], "mandat_id") != 10 {
		t.Errorf("a key: got %v", got)
	}
	if got := (&DB{}).seenGroupUsages(rows); len(got) != 4 {
		t.Errorf("no key: got %v", got)
	}
}
