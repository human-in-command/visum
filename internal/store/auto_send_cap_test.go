// Pure string-level unit tests for the automatic-send cap window SQL query (#674). No database.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestAutoSendTimestampsSinceSQL(t *testing.T) {
	sql := autoSendTimestampsSinceSQL()
	for _, want := range []string{
		"SELECT e.le, COALESCE(e.client_key_id,0)",
		"FROM envoi e",
		"LEFT JOIN canal c ON c.id=e.canal_id",
		"e.mode='auto'",
		"e.simule=0",
		"COALESCE(c.type,'')<>'notes'",
		"e.le>?",
		"ORDER BY e.le ASC",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL %q missing expected clause %q", sql, want)
		}
	}
	if !hasBalancedParens(sql) {
		t.Errorf("unbalanced parens in SQL: %q", sql)
	}
}
