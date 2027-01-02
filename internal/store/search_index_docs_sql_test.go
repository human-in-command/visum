//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"reflect"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestSearchIndexMessagesSQLDropsOrderBy(t *testing.T) {
	q := searchIndexMessagesSQL()
	for _, want := range []string{
		"SELECT id, recu_le, objet, corps_texte FROM message WHERE ",
		unsealedMessageCondition("message"),
	} {
		if !strings.Contains(q, want) {
			t.Errorf("searchIndexMessagesSQL missing %q: %s", want, q)
		}
	}
	if strings.Contains(strings.ToUpper(q), "ORDER BY") {
		t.Errorf("searchIndexMessagesSQL must not ORDER BY in SQLite: %s", q)
	}
}

func TestReusablePassageVectorsSQLAndGrouping(t *testing.T) {
	q := reusablePassageVectorsSQL(3)
	want := "SELECT hash_texte, vecteur FROM embedding_passage WHERE objet_table=? AND objet_id IN (?,?,?) AND modele=?"
	if q != want {
		t.Errorf("reusablePassageVectorsSQL(3):\ngot:  %s\nwant: %s", q, want)
	}
	if strings.Contains(q, "main.") {
		t.Errorf("reusablePassageVectorsSQL must not prefix main.: %s", q)
	}
	tables, byTable := passageGroupIDsByTable([]passageGroupItem{
		{doc: core.IndexedDocument{Table: "message", ID: 10}},
		{doc: core.IndexedDocument{Table: "dossier", ID: 4}},
		{doc: core.IndexedDocument{Table: "message", ID: 10}},
		{doc: core.IndexedDocument{Table: "message", ID: 20}},
	})
	if !reflect.DeepEqual(tables, []string{"dossier", "message"}) {
		t.Fatalf("tables: got %v want [dossier message]", tables)
	}
	if !reflect.DeepEqual(byTable["dossier"], []int64{4}) || !reflect.DeepEqual(byTable["message"], []int64{10, 20}) {
		t.Fatalf("byTable mismatch: %v", byTable)
	}
}

func TestSearchProposalVersionsSQLMaterializesCollectedWithoutMainPrefix(t *testing.T) {
	q := searchProposalVersionsSQL()
	for _, want := range []string{
		"WITH collected(proposition_id) AS MATERIALIZED",
		"FROM envoi e CROSS JOIN message m ON m.ref_message=e.ref_message AND m.canal_id=e.canal_id",
		"e.proposition_id IS NOT NULL AND e.simule=0",
		"LEFT JOIN collected col ON col.proposition_id=p.id",
		unsealedProposalCondition("p"),
	} {
		if !strings.Contains(q, want) {
			t.Errorf("searchProposalVersionsSQL missing %q: %s", want, q)
		}
	}
	stripped := strings.ReplaceAll(q, unsealedProposalCondition("p"), "")
	if strings.Contains(stripped, "main.") {
		t.Errorf("searchProposalVersionsSQL must not prefix reach tables with main.: %s", stripped)
	}
}
