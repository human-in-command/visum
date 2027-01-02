//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestToneHistorySQLBindsEveryPlaceholderAndPreservesGuards(t *testing.T) {
	space := int64(7)
	unsealed := unsealedMessageCondition("m")
	for _, tc := range []struct {
		name    string
		spaceID *int64
		wantSp  bool
	}{
		{"without space", nil, false},
		{"with space", &space, true},
	} {
		sql, args := toneHistorySQL("conversation_mail", tc.spaceID)
		if marks := strings.Count(sql, "?"); marks != len(args) {
			t.Fatalf("%s: %d placeholders for %d args in %q", tc.name, marks, len(args), sql)
		}
		if count := strings.Count(sql, unsealed); count != 2 {
			t.Fatalf("%s: want unsealedMessageCondition twice (b1 and rem), got %d in %q", tc.name, count, sql)
		}
		withoutUnsealed := strings.ReplaceAll(sql, unsealed, "")
		if strings.Contains(withoutUnsealed, "main.") {
			t.Fatalf("%s: limited-key reach view bypassed by main. prefix in %q", tc.name, withoutUnsealed)
		}
		for _, want := range []string{
			"m.de_titulaire=1 AND (m.emetteur IS NULL OR +m.emetteur='titulaire')",
			"m.emetteur='titulaire' AND COALESCE(m.de_titulaire,0)<>1",
			"ORDER BY recu_le DESC, id DESC LIMIT ?",
		} {
			if !strings.Contains(sql, want) {
				t.Fatalf("%s: missing %q in %q", tc.name, want, sql)
			}
		}
		hasSpace := strings.Contains(sql, "c.espace_id=?")
		if hasSpace != tc.wantSp {
			t.Fatalf("%s: hasSpace=%v, want %v in %q", tc.name, hasSpace, tc.wantSp, sql)
		}
	}
}
