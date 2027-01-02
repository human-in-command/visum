//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestExchangeCandidateSQLBuilders(t *testing.T) {
	unsealed := unsealedMessageCondition("m")
	for _, hasSpace := range []bool{false, true} {
		for _, tc := range []struct {
			name string
			sql  string
			want []string
		}{
			{
				name: "author",
				sql:  exchangeAuthorSQL(hasSpace),
				want: []string{"FROM message m CROSS JOIN canal c ON c.id=m.canal_id", "m.auteur_personne_id=?", unsealed},
			},
			{
				name: "directOne",
				sql:  exchangeDirectOneSQL(hasSpace),
				want: []string{
					"WITH ch(id) AS MATERIALIZED",
					"SELECT canal_id FROM canal_membre WHERE personne_id=?",
					"UNION SELECT canal_id FROM message WHERE auteur_personne_id=?",
					"FROM ch CROSS JOIN canal c ON c.id=ch.id CROSS JOIN message m ON m.canal_id=c.id",
					"c.type='chat_1a1'",
					exchangeOwnerSide,
					unsealed,
				},
			},
			{
				name: "directMail",
				sql:  exchangeDirectMailSQL(hasSpace),
				want: []string{
					"WITH dm(id) AS MATERIALIZED",
					"SELECT DISTINCT message_id FROM message_destinataire WHERE " + addressedRoles + " AND personne_id=?",
					"FROM dm CROSS JOIN message m ON m.id=dm.id CROSS JOIN canal c ON c.id=m.canal_id",
					exchangeOwnerSide,
					unsealed,
				},
			},
			{
				name: "group",
				sql:  exchangeGroupSQL(hasSpace),
				want: []string{
					"WITH ch(id) AS MATERIALIZED",
					"SELECT DISTINCT canal_id FROM message WHERE auteur_personne_id=?",
					"FROM ch CROSS JOIN canal c ON c.id=ch.id CROSS JOIN message m ON m.canal_id=c.id",
					exchangeOwnerSide,
					unsealed,
				},
			},
		} {
			for _, w := range tc.want {
				if !strings.Contains(tc.sql, w) {
					t.Errorf("%s(space=%v) missing %q: %s", tc.name, hasSpace, w, tc.sql)
				}
			}
			if hasSpace != strings.Contains(tc.sql, " AND c.espace_id=?") {
				t.Errorf("%s(space=%v) space filter mismatch: %s", tc.name, hasSpace, tc.sql)
			}
			stripped := strings.ReplaceAll(tc.sql, unsealed, "")
			if strings.Contains(stripped, "main.") {
				t.Errorf("%s(space=%v) must not prefix reach tables with main.: %s", tc.name, hasSpace, stripped)
			}
		}
	}
}

func TestMailDedupeSQLPrefiltersDuplicateKeysWithoutMainPrefix(t *testing.T) {
	q := mailDedupeSQL()
	for _, want := range []string{
		"WITH dup_mid(internet_message_id) AS MATERIALIZED",
		"GROUP BY internet_message_id HAVING COUNT(*)>1",
		"dup_keys(systeme, compte, internet_message_id) AS MATERIALIZED",
		"m.statut<>'ignore' AND m.ref_message IS NOT NULL AND m.ref_message<>''",
		"GROUP BY 1, 2, 3 HAVING COUNT(*)>1",
		"FROM dup_keys dk CROSS JOIN message m ON m.internet_message_id=dk.internet_message_id CROSS JOIN canal c ON c.id=m.canal_id",
		"ORDER BY m.internet_message_id, m.recu_le, m.id",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("mailDedupeSQL missing %q: %s", want, q)
		}
	}
	if strings.Contains(q, "main.") {
		t.Errorf("mailDedupeSQL must not prefix reach tables with main.: %s", q)
	}
}

func TestScopedCasesSQLAndCaseRowIDs(t *testing.T) {
	if got := scopedCasesSQL(3); got != "SELECT DISTINCT dossier_id, canal_id FROM message WHERE dossier_id IS NOT NULL AND dossier_id IN (?,?,?)" {
		t.Errorf("unexpected scopedCasesSQL: %s", got)
	}
	ids := caseRowIDs([]core.CaseRow{{ID: 7}, {ID: 3}, {ID: 7}, {ID: 9}})
	if len(ids) != 3 || ids[0] != 7 || ids[1] != 3 || ids[2] != 9 {
		t.Errorf("caseRowIDs: got %v want [7 3 9]", ids)
	}
}

func TestAwaitingDeadlinesAndLearningDormantSQL(t *testing.T) {
	for _, want := range []string{
		"FROM dossier d CROSS JOIN message m ON m.dossier_id=d.id",
		"m.dossier_id IS NOT NULL",
		unsealedMessageCondition("m"),
		unsealedCaseCondition("d"),
	} {
		if !strings.Contains(awaitingDeadlinesSQL, want) {
			t.Errorf("awaitingDeadlinesSQL missing %q: %s", want, awaitingDeadlinesSQL)
		}
	}

	dormant := learningDormantSQL()
	dormantStripped := strings.ReplaceAll(dormant, unsealedPreflightCondition("p"), "")
	if !strings.Contains(dormantStripped, "NOT EXISTS (SELECT 1 FROM message m WHERE m.sujet_id=s.id AND m.sujet_id IS NOT NULL AND m.recu_le>=?)") {
		t.Errorf("learningDormantSQL missing correlated NOT EXISTS on message_sujet: %s", dormant)
	}
	if strings.Contains(dormantStripped, "NOT IN") {
		t.Errorf("learningDormantSQL must not use NOT IN: %s", dormant)
	}
	if !strings.Contains(dormant, unsealedPreflightCondition("p")) {
		t.Errorf("learningDormantSQL misses unsealed preflight condition: %s", dormant)
	}
}
