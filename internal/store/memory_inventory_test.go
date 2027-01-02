//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestInventorySQLPreservesReachAndGuards(t *testing.T) {
	recipientsSQL := inventoryMailRecipientsSQL()
	if got := strings.Count(recipientsSQL, "?"); got != 0 {
		t.Fatalf("inventoryMailRecipientsSQL: %d placeholders, want 0", got)
	}
	if strings.Contains(recipientsSQL, "main.") {
		t.Fatalf("inventoryMailRecipientsSQL bypasses reach views with main. prefix: %q", recipientsSQL)
	}
	for _, want := range []string{
		"WITH sent(id, canal_id) AS MATERIALIZED (",
		"m.de_titulaire=1 AND (m.emetteur IS NULL OR +m.emetteur='titulaire')",
		"m.emetteur='titulaire' AND COALESCE(m.de_titulaire,0)<>1",
		"CROSS JOIN canal c ON c.id=sent.canal_id",
		"CROSS JOIN message_destinataire md ON md.message_id=sent.id",
		"c.type='conversation_mail'",
		"md." + addressedRoles,
	} {
		if !strings.Contains(recipientsSQL, want) {
			t.Fatalf("inventoryMailRecipientsSQL missing %q in %q", want, recipientsSQL)
		}
	}

	messagesSQL := inventoryMessagesSQL()
	unsealed := unsealedMessageCondition("m")
	if got := strings.Count(messagesSQL, "?"); got != 0 {
		t.Fatalf("inventoryMessagesSQL: %d placeholders, want 0", got)
	}
	if !strings.Contains(messagesSQL, unsealed) {
		t.Fatalf("inventoryMessagesSQL missing unsealedMessageCondition in %q", messagesSQL)
	}
	withoutUnsealed := strings.ReplaceAll(messagesSQL, unsealed, "")
	if strings.Contains(withoutUnsealed, "main.") {
		t.Fatalf("inventoryMessagesSQL bypasses reach views with main. prefix: %q", withoutUnsealed)
	}
	for _, want := range []string{
		"FROM message m CROSS JOIN canal c ON c.id=m.canal_id",
		"COALESCE(m.emetteur,'') NOT IN ('assistant','assistant_presume')",
	} {
		if !strings.Contains(messagesSQL, want) {
			t.Fatalf("inventoryMessagesSQL missing %q in %q", want, messagesSQL)
		}
	}
}
