//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"slices"
	"strings"
	"testing"
)

func TestSearchCJKSQLBuilders(t *testing.T) {
	openFTS, openCJK := "message_fts", "message_cjk_fts"
	cutFTS := "message_fts JOIN message reach_m ON reach_m.id=message_fts.rowid"
	cutCJK := "message_cjk_fts JOIN message reach_m ON reach_m.id=message_cjk_fts.rowid"

	for _, tc := range []struct{ name, fts, cjk string }{
		{"open", openFTS, openCJK},
		{"reach", cutFTS, cutCJK},
	} {
		cntDirect := searchWordCountSQL(tc.fts, tc.cjk, false)
		if strings.Contains(cntDirect, "UNION") || strings.Contains(cntDirect, "message_cjk_fts") || !strings.Contains(cntDirect, tc.fts) {
			t.Errorf("%s count direct unexpected SQL: %s", tc.name, cntDirect)
		}
		cntUnion := searchWordCountSQL(tc.fts, tc.cjk, true)
		if !strings.Contains(cntUnion, "UNION") || !strings.Contains(cntUnion, tc.cjk) || !strings.Contains(cntUnion, tc.fts) {
			t.Errorf("%s count union unexpected SQL: %s", tc.name, cntUnion)
		}

		idsDirect := searchWordIDsSQL(tc.fts, tc.cjk, false)
		if strings.Contains(idsDirect, "UNION") || strings.Contains(idsDirect, "message_cjk_fts") || !strings.Contains(idsDirect, tc.fts) {
			t.Errorf("%s ids direct unexpected SQL: %s", tc.name, idsDirect)
		}
		idsUnion := searchWordIDsSQL(tc.fts, tc.cjk, true)
		if !strings.Contains(idsUnion, "UNION") || !strings.Contains(idsUnion, tc.cjk) {
			t.Errorf("%s ids union unexpected SQL: %s", tc.name, idsUnion)
		}

		lexDirect := searchLexicalSQL(tc.fts, tc.cjk, false)
		if strings.Contains(lexDirect, "UNION") || strings.Contains(lexDirect, "GROUP BY") || strings.Contains(lexDirect, "message_cjk_fts") {
			t.Errorf("%s lexical direct must avoid UNION/GROUP BY/cjk: %s", tc.name, lexDirect)
		}
		if !strings.Contains(lexDirect, "ORDER BY bm25(message_fts), message_fts.rowid LIMIT ?") {
			t.Errorf("%s lexical direct misses tie-break order: %s", tc.name, lexDirect)
		}

		lexUnion := searchLexicalSQL(tc.fts, tc.cjk, true)
		for _, want := range []string{"UNION ALL", tc.fts, tc.cjk, "GROUP BY id ORDER BY MIN(score), id LIMIT ?"} {
			if !strings.Contains(lexUnion, want) {
				t.Errorf("%s lexical union missing %q: %s", tc.name, want, lexUnion)
			}
		}
	}
}

func TestFollowPreloadSQLAndIDCollection(t *testing.T) {
	sql := followOwnerWritesBatchSQL(3)
	for _, want := range []string{"canal_id IN (?,?,?)", "+r.emetteur", "ORDER BY canal_id, recu_le"} {
		if !strings.Contains(sql, want) {
			t.Errorf("followOwnerWritesBatchSQL missing %q: %s", want, sql)
		}
	}
	if strings.Contains(sql, "r.emetteur") && strings.ReplaceAll(sql, "+r.emetteur", "") != sql {
		if strings.Contains(strings.ReplaceAll(sql, "+r.emetteur", ""), "r.emetteur") {
			t.Errorf("followOwnerWritesBatchSQL left an unguarded r.emetteur: %s", sql)
		}
	}

	memo := newFollowMemo()
	if memo.spaces == nil || memo.ownerWrites == nil || memo.authors == nil || memo.replyOwners == nil {
		t.Fatalf("newFollowMemo must initialize all maps: %+v", memo)
	}

	rows := []map[string]any{
		{"canal_id": int64(20), "canal_type": "chat_groupe", "auteur_personne_id": int64(7), "repond_a_id": int64(100)},
		{"canal_id": int64(10), "canal_type": "conversation_mail", "auteur_personne_id": int64(3), "repond_a_id": nil},
		{"canal_id": int64(20), "canal_type": "chat_groupe", "auteur_personne_id": int64(7), "repond_a_id": int64(50)},
		{"canal_id": int64(15), "canal_type": "canal_equipe", "auteur_personne_id": nil, "repond_a_id": int64(100)},
		{"canal_id": nil, "canal_type": "chat_1a1", "auteur_personne_id": int64(9)},
	}
	chans, groups, authors, replies := collectFollowPreloadIDs(rows)
	if !slices.Equal(chans, []int64{10, 15, 20}) {
		t.Errorf("channels = %v, want [10 15 20]", chans)
	}
	if !slices.Equal(groups, []int64{15, 20}) {
		t.Errorf("groupChannels = %v, want [15 20]", groups)
	}
	if !slices.Equal(authors, []int64{3, 7, 9}) {
		t.Errorf("authors = %v, want [3 7 9]", authors)
	}
	if !slices.Equal(replies, []int64{50, 100}) {
		t.Errorf("replies = %v, want [50 100]", replies)
	}
}
