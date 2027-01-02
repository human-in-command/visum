//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestSealedCandidateParticipantsSQLShortCircuits(t *testing.T) {
	q := sealedCandidateParticipantsSQL()
	for _, want := range []string{
		"COALESCE(est_titulaire,0)=0",
		"FROM main.message WHERE auteur_personne_id IN (SELECT id FROM sp)",
		"cand_conv(canal_id, type) AS MATERIALIZED",
		"sealed_1a1(canal_id) AS MATERIALIZED",
		"rem(canal_id, type) AS MATERIALIZED",
		"cc.type='chat_1a1' AND EXISTS",
		"NOT (cc.type<>'chat_1a1' AND EXISTS",
		"COALESCE(pe.est_titulaire,0)=0 AND pe.scelle_le IS NULL",
		"SELECT canal_id FROM rem",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("sealedCandidateParticipantsSQL missing %q:\n%s", want, q)
		}
	}
}

func TestShownTitleSQLFlagsAndCrossJoin(t *testing.T) {
	sealedQ := sealedMailTitlesSQL()
	if !strings.Contains(sealedQ, sealedChannelsTable+" sc CROSS JOIN main.canal c ON c.id=sc.id") {
		t.Errorf("sealedMailTitlesSQL must drive from sealed channels via CROSS JOIN:\n%s", sealedQ)
	}
	noBoth := shownTitleCandidatesSQL(false, false)
	if strings.Contains(noBoth, closedEventMessagesTable) {
		t.Errorf("shownTitleCandidatesSQL(false, false) must omit %s", closedEventMessagesTable)
	}
	if strings.Contains(noBoth, sealedChannelsTable) {
		t.Errorf("shownTitleCandidatesSQL(false, false) must omit %s", sealedChannelsTable)
	}
	if !strings.Contains(noBoth, "NOT EXISTS (SELECT 1 FROM main.message x") {
		t.Errorf("shownTitleCandidatesSQL must keep NOT EXISTS carried check")
	}
	withBoth := shownTitleCandidatesSQL(true, true)
	if !strings.Contains(withBoth, closedEventMessagesTable) {
		t.Errorf("shownTitleCandidatesSQL(true, true) must include %s", closedEventMessagesTable)
	}
	if !strings.Contains(withBoth, "AND c.id NOT IN (SELECT id FROM "+sealedChannelsTable+")") {
		t.Errorf("shownTitleCandidatesSQL(true, true) must filter out sealed channels in WHERE")
	}
}

func TestLinkedEventMessagesSQLAndIntHelpers(t *testing.T) {
	q := linkedEventMessagesSQL()
	for _, want := range []string{
		"SELECT DISTINCT m.id, el.objet_id",
		"el.objet_table='evenement'",
		"ml.objet_table='message'",
		"ml.type='event_id'",
		"substr(m.ref_message,1,4)='evt:'",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("linkedEventMessagesSQL missing %q:\n%s", want, q)
		}
	}
	if got := uniqueInt64s([]int64{9, 2, 9, 5, 2}); !slices.Equal(got, []int64{9, 2, 5}) {
		t.Errorf("uniqueInt64s = %v, want [9 2 5]", got)
	}
	if got := joinInt64s([]int64{2, 5, 9}); got != "2,5,9" {
		t.Errorf("joinInt64s = %q, want %q", got, "2,5,9")
	}
}

func TestShownTitleInsertsEmpty(t *testing.T) {
	if got := shownTitleInserts(nil); len(got) != 0 {
		t.Fatalf("nil map produced %d inserts, want 0", len(got))
	}
	if got := shownTitleInserts(map[int64]string{}); len(got) != 0 {
		t.Fatalf("empty map produced %d inserts, want 0", len(got))
	}
}

func TestShownTitleInsertsBindsFreeTextAndSortsBatches(t *testing.T) {
	hidden := make(map[int64]string, 2*shownTitleBatch+5)
	tricky := "O'Brien); DROP TABLE canal; --"
	hidden[1] = tricky
	for i := 2; i <= 2*shownTitleBatch+5; i++ {
		hidden[int64(i)] = fmt.Sprintf("Title %d", i)
	}
	batches := shownTitleInserts(hidden)
	if len(batches) != 3 {
		t.Fatalf("got %d batches, want 3", len(batches))
	}
	wantSizes := []int{shownTitleBatch, shownTitleBatch, 5}
	var nextID int64 = 1
	for i, batch := range batches {
		wantN := wantSizes[i]
		if got := strings.Count(batch.query, "(?,?)"); got != wantN {
			t.Fatalf("batch %d: %d tuples, want %d", i, got, wantN)
		}
		if strings.Contains(batch.query, tricky) || strings.Contains(batch.query, "DROP TABLE") {
			t.Fatalf("batch %d: title text leaked into SQL %q", i, batch.query)
		}
		if len(batch.args) != 2*wantN {
			t.Fatalf("batch %d: %d args, want %d", i, len(batch.args), 2*wantN)
		}
		for j := 0; j < wantN; j++ {
			id, ok := batch.args[2*j].(int64)
			if !ok || id != nextID {
				t.Fatalf("batch %d item %d: got id %v, want %d", i, j, batch.args[2*j], nextID)
			}
			title, ok := batch.args[2*j+1].(string)
			if !ok || title != hidden[nextID] {
				t.Fatalf("batch %d item %d: got title %v, want %q", i, j, batch.args[2*j+1], hidden[nextID])
			}
			nextID++
		}
	}
}
