// Pure tests of the writes over the owner's memory under a reach (#799): what a new row hangs from, and the rules that
// only run under a reach. No database is opened: a rule that would read one fails on the nil connection.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestReachInsertsHangFromAShadowedParent(t *testing.T) {
	var shadowed []string
	for _, v := range installedReachViews(true) {
		shadowed = append(shadowed, v.table)
	}
	for table, links := range reachInsertParents {
		for _, link := range links {
			if !slices.Contains(shadowed, link.parent) {
				t.Errorf("%s hangs from %s, which no reach cuts: any parent would pass", table, link.parent)
			}
		}
		// requireCaseSource stands for the parent of a case, NoteTarget for the object of a note
		if len(links) == 0 && table != "dossier" && table != "note" {
			t.Errorf("%s hangs from nothing", table)
		}
		if !slices.Contains(shadowed, table) {
			t.Errorf("%s is not cut: an insert needs no parent", table)
		}
	}
	for _, table := range []string{"personne_alias", "identite"} {
		if parents, err := reachParentsOf(table, []Field{{"personne_id", int64(3)}}); err != nil ||
			!slices.Equal(parents, []reachParent{{"personne", 3}}) {
			t.Errorf("%s must hang from its person: %v %v", table, parents, err)
		}
		if _, err := reachParentsOf(table, []Field{{"valeur", "x"}}); err == nil {
			t.Errorf("%s with no person must be refused", table)
		}
	}
	for _, table := range []string{"personne", "style_titulaire"} {
		if _, ok := reachInsertParents[table]; ok {
			t.Errorf("no command under a reach adds a row to %s", table)
		}
	}
}

func TestCaseUnderAReachStartsFromAMessage(t *testing.T) {
	cut := &DB{reach: &core.Reach{}}
	var refusal *core.AppError
	if err := cut.requireCaseSource(0); !errors.As(err, &refusal) || refusal.Code != core.CodeOutsideReach {
		t.Errorf("a case from no message: %v", err)
	}
	if err := cut.requireCaseSource(12); err != nil {
		t.Errorf("a case from a message: %v", err)
	}
	if err := (&DB{}).requireCaseSource(0); err != nil {
		t.Errorf("without a reach nothing changes: %v", err)
	}
}

func TestReachWriteRulesDoNothingWithoutAReach(t *testing.T) {
	open, ctx := &DB{}, context.Background()
	for name, err := range map[string]error{
		"new case":    open.admitCaseOnConn(ctx, nil, 1),
		"whole case":  open.requireWholeCaseOnConn(ctx, nil, 1),
		"free phone":  open.requireFreePhoneOnConn(ctx, nil, "+33600000000"),
		"note object": open.requireNoteObjectOnConn(ctx, nil, 1, "personne", 2),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
