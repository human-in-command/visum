// Pure tests of what the store keeps for the client key of a call (#797). No database is opened.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func rowIDs(rows []map[string]any) []int64 {
	ids := []int64{}
	for _, row := range rows {
		ids = append(ids, mustInt(row, "id"))
	}
	return ids
}

func sameIDs(got, want []int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestStoredModeLinesAndMandatesAreKeptForTheCaller(t *testing.T) {
	lines := func() []map[string]any {
		return []map[string]any{
			{"id": int64(1), "envoi": "auto", "mandat_id": nil, mandateKeyColumn: nil},
			{"id": int64(2), "envoi": "auto", "mandat_id": int64(10), mandateKeyColumn: nil},
			{"id": int64(3), "envoi": "jamais", "mandat_id": int64(10), mandateKeyColumn: nil},
			{"id": int64(4), "envoi": "auto", "mandat_id": int64(11), mandateKeyColumn: int64(4)},
			{"id": int64(5), "envoi": "jamais", "mandat_id": int64(12), mandateKeyColumn: int64(5)},
		}
	}
	mandates := func() []map[string]any {
		return []map[string]any{{"id": int64(10), "client_key_id": nil}, {"id": int64(11), "client_key_id": int64(4)},
			{"id": int64(12), "client_key_id": int64(5)}}
	}
	for _, c := range []struct {
		name              string
		db                *DB
		lines, held, seen []int64
	}{
		{"no key", &DB{}, []int64{1, 2, 3}, []int64{10}, []int64{10, 11, 12}},
		{"owner key", &DB{keyCaller: core.KeyCaller{ID: 6, Role: core.RoleOwner}}, []int64{1, 2, 3}, []int64{10}, []int64{10, 11, 12}},
		{"sender key 4", &DB{keyCaller: core.KeyCaller{ID: 4, Role: core.RoleSender}}, []int64{1, 3, 4}, []int64{11}, []int64{11}},
		{"a key whose role was not given", &DB{keyCaller: core.KeyCaller{ID: 6}}, []int64{1, 3}, []int64{}, []int64{}},
	} {
		if got := rowIDs(c.db.heldModeLines(lines())); !sameIDs(got, c.lines) {
			t.Errorf("%s: mode lines %v, want %v", c.name, got, c.lines)
		}
		if got := rowIDs(c.db.heldMandates(mandates())); !sameIDs(got, c.held) {
			t.Errorf("%s: mandates held %v, want %v", c.name, got, c.held)
		}
		if got := rowIDs(c.db.seenMandates(mandates())); !sameIDs(got, c.seen) {
			t.Errorf("%s: mandates seen %v, want %v", c.name, got, c.seen)
		}
	}
}

func TestAReachShowsTheMandatesThatNameTheKeyOnly(t *testing.T) {
	own, other := int64(4), int64(5)
	db := &DB{keyCaller: core.KeyCaller{ID: own, Role: core.RoleOwner}, reach: &core.Reach{}}
	welcome := db.reachWelcome(WelcomeResult{Mandates: []WelcomeMandate{{ID: 1}, {ID: 2, KeyID: &own}, {ID: 3, KeyID: &other}}})
	if len(welcome.Mandates) != 1 || welcome.Mandates[0].ID != 2 {
		t.Errorf("welcome: %+v", welcome.Mandates)
	}
	state := db.reachStateSnapshot(StateSnapshot{ActiveMandates: []StateMandate{{ID: 1}, {ID: 2, KeyID: &own}}})
	if len(state.ActiveMandates) != 1 || state.ActiveMandates[0].ID != 2 {
		t.Errorf("state: %+v", state.ActiveMandates)
	}
}

func TestAutoStateUnderAReachCountsWhatNamesTheKeyOnly(t *testing.T) {
	own, other, mandate := int64(4), int64(5), int64(10)
	mandates := []map[string]any{{"id": int64(10), "client_key_id": nil}, {"id": int64(11), "client_key_id": own},
		{"id": int64(12), "client_key_id": other}}
	rules := []core.SendRule{{Send: core.SendAuto}, {Send: core.SendAuto, MandateID: &mandate},
		{Send: core.SendAuto, MandateID: &mandate, MandateKeyID: &own}, {Send: core.SendNever, MandateID: &mandate, MandateKeyID: &own}}
	cut := &DB{keyCaller: core.KeyCaller{ID: own, Role: core.RoleOwner}, reach: &core.Reach{}}
	if active, auto := cut.autoCounts(mandates, rules); active != 1 || auto != 1 {
		t.Errorf("with a reach: %d mandates and %d automatic lines, want 1 and 1", active, auto)
	}
	whole := &DB{keyCaller: core.KeyCaller{ID: own, Role: core.RoleOwner}}
	if active, auto := whole.autoCounts(mandates, rules); active != 2 || auto != 3 {
		t.Errorf("without a reach: %d mandates and %d automatic lines, want 2 and 3", active, auto)
	}
}

func TestAModeLineOutOfReachNeverReadsWider(t *testing.T) {
	row := map[string]any{"canal_id": int64(12), "canal": nil, "personne_id": int64(3), "personne": "Example One"}
	nameOutOfReach(row)
	if row["canal"] != "#12" || row["personne"] != "Example One" {
		t.Errorf("%v", row)
	}
}

func TestTheMandateColumnsOfTheRowsReachTheRule(t *testing.T) {
	rule := sendRuleFromRow(map[string]any{"id": int64(1), "envoi": "auto", "mandat_id": int64(2), mandateKeyColumn: int64(4)})
	if rule.MandateKeyID == nil || *rule.MandateKeyID != 4 {
		t.Errorf("mandate key: %v", rule.MandateKeyID)
	}
}
