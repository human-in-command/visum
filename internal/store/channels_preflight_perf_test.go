//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestChannelListSQLMaterializesRankedAndPreservesGuards(t *testing.T) {
	unsealedMsg := unsealedMessageCondition("m")
	unsealedCh := unsealedChannelCondition("c")
	sqlText := channelListSQL(unsealedCh + " AND c.type=?")
	if got := strings.Count(sqlText, "?"); got != 2 {
		t.Fatalf("channelListSQL: %d placeholders, want 2", got)
	}
	if !strings.Contains(sqlText, unsealedMsg) || !strings.Contains(sqlText, unsealedCh) {
		t.Fatalf("channelListSQL misses sealed conditions: %q", sqlText)
	}
	stripped := strings.ReplaceAll(strings.ReplaceAll(sqlText, unsealedMsg, ""), unsealedCh, "")
	if strings.Contains(stripped, "main.") {
		t.Fatalf("channelListSQL bypasses reach views with main. prefix: %q", stripped)
	}
	for _, want := range []string{
		"WITH ranked AS MATERIALIZED (",
		"ORDER BY m.recu_le DESC LIMIT 1) AS dernier",
		"ORDER BY dernier DESC, c.id ASC LIMIT ?",
		"FROM ranked c ORDER BY c.dernier DESC, c.id ASC",
	} {
		if !strings.Contains(sqlText, want) {
			t.Fatalf("channelListSQL missing %q in %q", want, sqlText)
		}
	}
}

func TestPreflightChatSQLMaterializesChannelsWithoutMainPrefix(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sql   string
		marks int
		wants []string
	}{
		{
			name:  "KnownPairChats(no account)",
			sql:   knownPairChatsSQL(false),
			marks: 3,
			wants: []string{"WITH ch(id) AS MATERIALIZED (", "UNION SELECT canal_id FROM message WHERE auteur_personne_id=?", "FROM ch CROSS JOIN canal c ON c.id=ch.id", "ORDER BY c.id"},
		},
		{
			name:  "KnownPairChats(account)",
			sql:   knownPairChatsSQL(true),
			marks: 4,
			wants: []string{"AND (c.compte_id=? OR c.compte_id IS NULL)", "FROM ch CROSS JOIN canal c ON c.id=ch.id", "ORDER BY c.id"},
		},
		{
			name:  "KnownGroupChats(2 people)",
			sql:   knownGroupChatsSQL(2),
			marks: 3,
			wants: []string{"WITH ch(id) AS MATERIALIZED (SELECT DISTINCT canal_id FROM canal_membre WHERE parti_le IS NULL AND personne_id IN (?,?))", "FROM ch CROSS JOIN canal c ON c.id=ch.id", "WHERE c.systeme=? AND c.type='chat_groupe' ORDER BY c.id"},
		},
	} {
		if got := strings.Count(tc.sql, "?"); got != tc.marks {
			t.Fatalf("%s: %d placeholders, want %d", tc.name, got, tc.marks)
		}
		if strings.Contains(tc.sql, "main.") {
			t.Fatalf("%s bypasses reach views with main. prefix: %q", tc.name, tc.sql)
		}
		for _, want := range tc.wants {
			if !strings.Contains(tc.sql, want) {
				t.Fatalf("%s missing %q in %q", tc.name, want, tc.sql)
			}
		}
	}
}

func TestMailFieldLinesReactionsAndAttachSQL(t *testing.T) {
	sealed := sealedMessageCondition("m")
	for _, tc := range []struct {
		withAcct bool
		marks    int
	}{
		{false, 2},
		{true, 3},
	} {
		sqlText := mailFieldLinesSQL(tc.withAcct)
		if got := strings.Count(sqlText, "?"); got != tc.marks {
			t.Fatalf("mailFieldLinesSQL(%v): %d placeholders, want %d", tc.withAcct, got, tc.marks)
		}
		if !strings.Contains(sqlText, sealed) {
			t.Fatalf("mailFieldLinesSQL(%v) misses sealedMessageCondition", tc.withAcct)
		}
		stripped := strings.ReplaceAll(sqlText, sealed, "")
		if strings.Contains(stripped, "main.") {
			t.Fatalf("mailFieldLinesSQL(%v) uses main. outside sealed condition: %q", tc.withAcct, stripped)
		}
		for _, want := range []string{
			"WITH missing(id, ref_message, recu_le) AS MATERIALIZED (",
			"LEFT JOIN message_mail mm ON mm.message_id=m.id",
			"CROSS JOIN canal c ON c.id=m.canal_id",
			"FROM missing CROSS JOIN message m ON m.id=missing.id",
		} {
			if !strings.Contains(sqlText, want) {
				t.Fatalf("mailFieldLinesSQL(%v) missing %q", tc.withAcct, want)
			}
		}
	}

	reactSQL := reactionChatCandidatesSQL()
	if got := strings.Count(reactSQL, "?"); got != 5 {
		t.Fatalf("reactionChatCandidatesSQL: %d placeholders, want 5", got)
	}
	if strings.Contains(reactSQL, "main.") {
		t.Fatalf("reactionChatCandidatesSQL uses main. prefix: %q", reactSQL)
	}
	for _, want := range []string{
		"WITH open_msg(canal_id, recu_le) AS MATERIALIZED (",
		"m.statut='nouveau'",
		"m.statut='a_lire'",
		"m.statut='a_repondre'",
		"m.statut='propose'",
		"FROM open_msg om CROSS JOIN canal c ON c.id=om.canal_id",
	} {
		if !strings.Contains(reactSQL, want) {
			t.Fatalf("reactionChatCandidatesSQL missing %q", want)
		}
	}

	attachSQL := ownerChatMessageCountsSQL("1")
	if strings.Contains(attachSQL, "main.") {
		t.Fatalf("ownerChatMessageCountsSQL uses main. prefix: %q", attachSQL)
	}
	for _, want := range []string{
		"SELECT COUNT(*) AS total, COALESCE(SUM(CASE WHEN EXISTS (",
		"cm.personne_id NOT IN (1)",
		"FROM message m JOIN canal c ON c.id=m.canal_id WHERE c.type='chat_1a1' AND m.emetteur='titulaire'",
	} {
		if !strings.Contains(attachSQL, want) {
			t.Fatalf("ownerChatMessageCountsSQL missing %q", want)
		}
	}
}
