//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestLearningActivitySQLPreservesPlaceholdersAndGuards(t *testing.T) {
	unsealed := unsealedMessageCondition("m")
	for _, tc := range []struct {
		name  string
		sql   string
		marks int
		wants []string
	}{
		{
			name:  "learningReceivedSQL",
			sql:   learningReceivedSQL(),
			marks: 2,
			wants: []string{"COALESCE(m.emetteur,'autrui') = 'autrui'", "m.auteur_personne_id IS NOT NULL AND m.auteur_personne_id <> ?"},
		},
		{
			name:  "learningSentMailsSQL",
			sql:   learningSentMailsSQL(),
			marks: 3,
			wants: []string{
				"m.de_titulaire=1 AND m.recu_le >= ? AND (m.emetteur IS NULL OR +m.emetteur='titulaire')",
				"m.emetteur='titulaire' AND COALESCE(m.de_titulaire,0)<>1 AND m.recu_le >= ?",
				"c.type='conversation_mail'",
				"md." + addressedRoles,
			},
		},
		{
			name:  "learningSentChatsSQL",
			sql:   learningSentChatsSQL(),
			marks: 2,
			wants: []string{"c.type='chat_1a1'", "cm.parti_le IS NULL", "cm.personne_id IS NOT NULL AND cm.personne_id <> ?"},
		},
	} {
		if got := strings.Count(tc.sql, "?"); got != tc.marks {
			t.Fatalf("%s: %d placeholders, want %d in %q", tc.name, got, tc.marks, tc.sql)
		}
		if !strings.Contains(tc.sql, unsealed) {
			t.Fatalf("%s: missing unsealedMessageCondition in %q", tc.name, tc.sql)
		}
		withoutUnsealed := strings.ReplaceAll(tc.sql, unsealed, "")
		if strings.Contains(withoutUnsealed, "main.") {
			t.Fatalf("%s: limited-key reach view bypassed by main. prefix in %q", tc.name, withoutUnsealed)
		}
		for _, want := range tc.wants {
			if !strings.Contains(tc.sql, want) {
				t.Fatalf("%s: missing %q in %q", tc.name, want, tc.sql)
			}
		}
	}
}
