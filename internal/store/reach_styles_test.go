//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestStylesOfAGroupOrTopicOutOfReachAreNotShown(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedTwoSpaces(t, db)
	for _, statement := range []string{
		"INSERT INTO groupe (id, slug, nom) VALUES (1,'work-group','Work group'), (2,'home-group','Home group'), " +
			"(3,'owner-group','Owner group'), (4,'former-group','Former group')",
		"INSERT INTO groupe_membre (groupe_id, personne_id, valide_du, valide_au) VALUES " +
			"(1,1,'2026-01-01T08:00:00Z',NULL), (2,2,'2026-01-01T08:00:00Z',NULL), (2,4,'2026-01-01T08:00:00Z',NULL), " +
			"(3,4,'2026-01-01T08:00:00Z',NULL), (4,1,'2026-01-01T08:00:00Z','2026-02-01T08:00:00Z')",
		"INSERT INTO sujet (id, slug, libelle) VALUES (1,'work-topic','Work topic'), (2,'home-topic','Home topic')",
		"INSERT INTO sujet_espace (sujet_id, espace_id) VALUES (1,1), (2,2)",
		"INSERT INTO style_titulaire (id, personne_id, groupe_id, sujet_id, canal_id, source, valide_du) VALUES " +
			"(1,NULL,NULL,NULL,NULL,'observe','2026-01-01T08:00:00Z'), (2,NULL,1,NULL,NULL,'observe','2026-01-01T08:00:00Z'), " +
			"(3,NULL,2,NULL,NULL,'observe','2026-01-01T08:00:00Z'), (4,NULL,3,NULL,NULL,'observe','2026-01-01T08:00:00Z'), " +
			"(5,NULL,4,NULL,NULL,'observe','2026-01-01T08:00:00Z'), (6,NULL,NULL,1,NULL,'observe','2026-01-01T08:00:00Z'), " +
			"(7,NULL,NULL,2,NULL,'observe','2026-01-01T08:00:00Z'), (8,1,NULL,NULL,NULL,'observe','2026-01-01T08:00:00Z'), " +
			"(9,NULL,1,2,NULL,'observe','2026-01-01T08:00:00Z'), (10,NULL,NULL,NULL,10,'observe','2026-01-01T08:00:00Z')",
	} {
		execState(t, db, statement)
	}
	if err := db.SetReach(ctx, workReach(), true); err != nil {
		t.Fatal(err)
	}
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	list, _, err := db.StyleList(ctx, StyleListOptions{All: true, Translator: tr})
	if err != nil {
		t.Fatal(err)
	}
	listed := []int64{}
	for _, line := range list.Lines {
		listed = append(listed, line.ID)
	}
	want := []int64{10, 8, 6, 2, 1}
	if !slices.Equal(listed, want) || list.Total != len(want) {
		t.Errorf("listed %v of %d, want %v", listed, list.Total, want)
	}
	for id := int64(1); id <= 10; id++ {
		_, err := db.StyleShow(ctx, id, tr)
		if slices.Contains(want, id) && err != nil {
			t.Errorf("style %d: %v", id, err)
		}
		if !slices.Contains(want, id) && !errors.Is(err, ErrStyleNotFound) {
			t.Errorf("style %d is out of reach: %v", id, err)
		}
	}
	for group, want := range map[int64]bool{1: true, 2: false, 3: false, 4: false} {
		if named, err := db.ReachNamesGroup(ctx, group); err != nil || named != want {
			t.Errorf("group %d named: %v, want %v (%v)", group, named, want, err)
		}
	}
}
