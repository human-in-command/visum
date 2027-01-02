//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestMailFieldsMissingSQLPreservesGuards(t *testing.T) {
	unsealed := unsealedMessageCondition("m")
	if got := strings.Count(mailFieldsMissingSQL, "?"); got != 1 {
		t.Fatalf("%d placeholders, want 1 in %q", got, mailFieldsMissingSQL)
	}
	if !strings.Contains(mailFieldsMissingSQL, unsealed) {
		t.Fatalf("missing unsealedMessageCondition in %q", mailFieldsMissingSQL)
	}
	withoutUnsealed := strings.ReplaceAll(mailFieldsMissingSQL, unsealed, "")
	if strings.Contains(withoutUnsealed, "main.") {
		t.Fatalf("limited-key reach view bypassed by main. prefix in %q", withoutUnsealed)
	}
	for _, want := range []string{
		"SELECT COUNT(*) FILTER (WHERE ",
		"FROM message m LEFT JOIN message_mail mm ON mm.message_id=m.id",
		"c.type='conversation_mail' AND m.ref_message IS NOT NULL",
		"mm.message_id IS NULL OR (mm.parser_version<? AND mm.reread_state IS NULL)",
	} {
		if !strings.Contains(mailFieldsMissingSQL, want) {
			t.Fatalf("missing %q in %q", want, mailFieldsMissingSQL)
		}
	}
}
