//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestNoReplyAnyTicketSQLPreservesReachAndSources(t *testing.T) {
	if strings.Contains(noReplyAnyTicketSQL, "main.") {
		t.Fatalf("limited-key reach view bypassed by main. prefix in %q", noReplyAnyTicketSQL)
	}
	for _, want := range []string{
		"SELECT EXISTS (SELECT 1 FROM journal WHERE ticket IS NOT NULL)",
		"EXISTS (SELECT 1 FROM lien WHERE systeme IN ('tracker','forge'))",
	} {
		if !strings.Contains(noReplyAnyTicketSQL, want) {
			t.Fatalf("missing %q in %q", want, noReplyAnyTicketSQL)
		}
	}
}
