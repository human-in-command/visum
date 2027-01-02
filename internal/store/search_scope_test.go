//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestSearchScopeConstructorsAndSQL(t *testing.T) {
	if got := newHiddenChannelsScope(nil, map[int64]bool{1: true}); got != nil {
		t.Fatalf("empty hidden channels must return nil scope, got %+v", got)
	}
	hid := map[int64]bool{3: true, 1: true}
	vis := map[int64]bool{2: true}
	sc := newHiddenChannelsScope(hid, vis)
	if sc == nil || sc.kind != searchScopeHiddenChannels || len(sc.channels) != 2 || len(sc.visible) != 1 {
		t.Fatalf("unexpected hidden scope: %+v", sc)
	}
	bs := newBriefSpaceScope(7)
	if bs == nil || bs.kind != searchScopeBriefSpace || bs.spaceID != 7 {
		t.Fatalf("unexpected brief space scope: %+v", bs)
	}
	if got := sortedMapIDs(map[int64]bool{9: true, 2: true, 5: true}); !slices.Equal(got, []int64{2, 5, 9}) {
		t.Fatalf("sortedMapIDs = %v, want [2 5 9]", got)
	}
	sqlClause := briefSpaceEmbeddingExclusionSQL()
	for _, want := range []string{"objet_table='message'", "JOIN canal scc ON scc.id=scm.canal_id", "scc.espace_id IS NOT ?"} {
		if !strings.Contains(sqlClause, want) {
			t.Errorf("briefSpaceEmbeddingExclusionSQL missing %q: %s", want, sqlClause)
		}
	}
}

func assertJSONEqual(t *testing.T, label string, want, got any) {
	t.Helper()
	wb, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("%s marshal want: %v", label, err)
	}
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s marshal got: %v", label, err)
	}
	if string(wb) != string(gb) {
		t.Fatalf("%s parity mismatch:\nwant=%s\ngot =%s", label, wb, gb)
	}
}

func seedScopeParityDB(t *testing.T) (*DB, int64, int64, int64) {
	t.Helper()
	db := openTestDB(t)
	execState(t, db, "INSERT INTO espace (slug, nom, categorie, actif) VALUES ('pro','Pro','pro',1)")
	proID := scalar(t, db, "SELECT id FROM espace WHERE slug='pro'")
	execState(t, db, "INSERT INTO espace (slug, nom, categorie, actif) VALUES ('narrow','Narrow','pro',1)")
	narrowID := scalar(t, db, "SELECT id FROM espace WHERE slug='narrow'")
	execState(t, db, "INSERT INTO espace (slug, nom, categorie, actif) VALUES ('perso','Perso','perso',1)")
	persoID := scalar(t, db, "SELECT id FROM espace WHERE slug='perso'")

	execState(t, db, "INSERT INTO personne (slug, nom, nature) VALUES ('alice-roadmap','Alice Roadmap','humain')")
	aliceID := scalar(t, db, "SELECT id FROM personne WHERE slug='alice-roadmap'")
	execState(t, db, "INSERT INTO personne (slug, nom, nature) VALUES ('sealed-person','Sealed Person','humain')")
	sealedID := scalar(t, db, "SELECT id FROM personne WHERE slug='sealed-person'")

	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('m365','chat_1a1','c-pro-1','Pro 1',?,'teams')", proID)
	cPro1 := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-pro-1'")
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('m365','chat_1a1','c-pro-2','Pro 2',?,'teams')", proID)
	cPro2 := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-pro-2'")
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('m365','chat_1a1','c-pro-3','Pro 3',?,'teams')", proID)
	cPro3 := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-pro-3'")
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('imap','conversation_mail','c-narrow','Narrow 1',?,'mail')", narrowID)
	cNarrow := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-narrow'")
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('gmail','conversation_mail','c-perso','Perso 1',?,'gmail')", persoID)
	cPerso := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-perso'")
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('m365','agenda','c-agenda','Agenda Pro',?,'teams')", proID)
	cAgenda := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-agenda'")
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('m365','chat_1a1','c-nullsp','Null Space',NULL,'teams')")
	cNullSp := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-nullsp'")
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('m365','chat_1a1','c-sealed','Sealed Chat',?,'teams')", proID)
	cSealed := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-sealed'")
	execState(t, db, "INSERT INTO canal_membre (canal_id, personne_id) VALUES (?,?)", cSealed, sealedID)

	msgs := []struct {
		cid  any
		who  int64
		when string
		text string
	}{
		{cPro1, aliceID, "2026-10-01T10:00:00Z", "Roadmap pro alpha milestone"},
		{cPro2, aliceID, "2026-10-02T10:00:00Z", "Roadmap pro beta milestone"},
		{cPro3, aliceID, "2026-10-03T10:00:00Z", "Roadmap pro gamma milestone"},
		{cNarrow, aliceID, "2026-10-04T10:00:00Z", "Roadmap narrow delta milestone"},
		{cPerso, aliceID, "2026-10-05T10:00:00Z", "Roadmap perso epsilon milestone"},
		{cAgenda, aliceID, "2026-10-06T10:00:00Z", "Roadmap agenda meeting"},
		{cNullSp, aliceID, "2026-10-07T10:00:00Z", "Roadmap null space channel"},
		{cSealed, sealedID, "2026-10-08T10:00:00Z", "Roadmap sealed secret"},
	}
	var mPro1, mPerso int64
	for i, m := range msgs {
		execState(t, db,
			"INSERT INTO message (canal_id, auteur_personne_id, auteur_nom, emetteur, recu_le, objet, corps_texte, a_pieces, statut) VALUES (?,?,?,'autrui',?,'Roadmap',?,0,'nouveau')",
			m.cid, m.who, "Alice", m.when, m.text)
		id := scalar(t, db, "SELECT MAX(id) FROM message")
		if i == 0 {
			mPro1 = id
		}
		if i == 4 {
			mPerso = id
		}
	}
	if _, err := db.db.ExecContext(context.Background(), "PRAGMA foreign_keys=OFF"); err != nil {
		t.Fatalf("disable fk: %v", err)
	}
	execState(t, db,
		"INSERT INTO message (canal_id, auteur_personne_id, auteur_nom, emetteur, recu_le, objet, corps_texte, a_pieces, statut) VALUES (999999,?,'Alice','autrui','2026-10-10T10:00:00Z','Roadmap','Roadmap dangling canal',0,'nouveau')",
		aliceID)
	if _, err := db.db.ExecContext(context.Background(), "PRAGMA foreign_keys=ON"); err != nil {
		t.Fatalf("enable fk: %v", err)
	}

	execState(t, db, "INSERT INTO piece (message_id, ref_piece, nom, type) VALUES (?,'p1','roadmap.pdf','application/pdf')", mPro1)
	pPro := scalar(t, db, "SELECT MAX(id) FROM piece")
	execState(t, db, "INSERT INTO piece (message_id, ref_piece, nom, type) VALUES (?,'p2','perso.pdf','application/pdf')", mPerso)
	pPerso := scalar(t, db, "SELECT MAX(id) FROM piece")

	execState(t, db, "INSERT INTO evenement (ref_evenement, sujet, debut, fin, espace_id, canal_id, annule) VALUES ('e1','Roadmap Pro Event','2026-10-10T10:00:00Z','2026-10-10T11:00:00Z',?,?,0)", proID, cPro1)
	execState(t, db, "INSERT INTO evenement (ref_evenement, sujet, debut, fin, espace_id, canal_id, annule) VALUES ('e2','Roadmap Null Space Event','2026-10-11T10:00:00Z','2026-10-11T11:00:00Z',NULL,?,0)", cPro1)
	execState(t, db, "INSERT INTO evenement (ref_evenement, sujet, debut, fin, espace_id, canal_id, annule) VALUES ('e3','Roadmap Null Canal Event','2026-10-12T10:00:00Z','2026-10-12T11:00:00Z',?,NULL,0)", proID)
	execState(t, db, "INSERT INTO proposition (canal_id, texte, cree_le) VALUES (?,'Roadmap Prop Pro','2026-10-10T10:00:00Z')", cPro1)
	execState(t, db, "INSERT INTO proposition (canal_id, texte, cree_le) VALUES (NULL,'Roadmap Prop Null','2026-10-10T10:00:00Z')")
	execState(t, db, "INSERT INTO journal (le, type, titre, texte, message_id) VALUES ('2026-10-10T10:00:00Z','interaction','Roadmap Log Pro','body',?)", mPro1)
	execState(t, db, "INSERT INTO journal (le, type, titre, texte, message_id) VALUES ('2026-10-10T10:00:00Z','interaction','Roadmap Log Null','body',NULL)")
	execState(t, db, "INSERT INTO note (objet_table, objet_id, texte, valide_du) VALUES ('message',?,'Roadmap Note Msg Pro','2026-10-10T10:00:00Z')", mPro1)
	execState(t, db, "INSERT INTO note (objet_table, objet_id, texte, valide_du) VALUES ('message',?,'Roadmap Note Msg Perso','2026-10-10T10:00:00Z')", mPerso)
	execState(t, db, "INSERT INTO note (objet_table, objet_id, texte, valide_du) VALUES ('piece',?,'Roadmap Note Piece Pro','2026-10-10T10:00:00Z')", pPro)
	execState(t, db, "INSERT INTO note (objet_table, objet_id, texte, valide_du) VALUES ('piece',?,'Roadmap Note Piece Perso','2026-10-10T10:00:00Z')", pPerso)
	execState(t, db, "INSERT INTO note (objet_table, objet_id, texte, valide_du) VALUES ('personne',?,'Roadmap Note Person','2026-10-10T10:00:00Z')", aliceID)
	execState(t, db, "INSERT INTO sujet (slug, libelle) VALUES ('roadmap','Roadmap Topic')")

	vec := core.EncodeVector(core.NormalizeVector([]float32{0.8, 0.4, 0.3, 0.1}))
	for _, tbl := range []string{"message", "evenement", "proposition", "journal", "note"} {
		execState(t, db,
			"INSERT INTO embedding (objet_table, objet_id, modele, dim, hash_texte, vecteur, maj_le) VALUES (?,999999,?,4,'orphan',?,'2026-10-10T10:00:00Z')",
			tbl, core.DefaultSearchModel, vec)
	}
	execState(t, db,
		"INSERT INTO embedding_passage (objet_table, objet_id, modele, rang, hash_texte, vecteur) VALUES ('message',999999,?,0,'orphan',?)",
		core.DefaultSearchModel, vec)
	execState(t, db,
		"INSERT INTO embedding (objet_table, objet_id, modele, dim, hash_texte, vecteur, maj_le) SELECT 'message', id, ?, 4, 'h', ?, '2026-10-10T10:00:00Z' FROM message",
		core.DefaultSearchModel, vec)
	execState(t, db, "UPDATE personne SET scelle_le='2026-01-01T00:00:00Z' WHERE id=?", sealedID)

	return db, proID, narrowID, aliceID
}

func TestSearchScopeParityTraps(t *testing.T) {
	ctx := context.Background()
	db, proID, narrowID, aliceID := seedScopeParityDB(t)
	fake := &countingFakeEmbedder{dim: 4}
	proSlug, narrowSlug := "pro", "narrow"
	since := "2026-10-01"

	runChecks := func(mode string, types []string) {
		for _, flt := range []CoverageFilters{{Space: &proSlug}, {Space: &narrowSlug}} {
			ex, err := db.SearchScopeExclude(ctx, flt)
			if err != nil {
				t.Fatalf("%s exclude: %v", mode, err)
			}
			sc, err := db.ResolveSearchScope(ctx, flt)
			if err != nil {
				t.Fatalf("%s scope: %v", mode, err)
			}
			for _, emb := range []core.Embedder{nil, fake} {
				want, err := db.Search(ctx, SearchOptions{
					Query: "roadmap", Types: types, Limit: 20, Embedder: emb, Location: time.UTC, Exclude: ex,
				})
				if err != nil {
					t.Fatalf("%s old search: %v", mode, err)
				}
				got, err := db.Search(ctx, SearchOptions{
					Query: "roadmap", Types: types, Limit: 20, Embedder: emb, Location: time.UTC, Scope: sc,
				})
				if err != nil {
					t.Fatalf("%s new search: %v", mode, err)
				}
				assertJSONEqual(t, fmt.Sprintf("%s filter=%v emb=%v", mode, *flt.Space, emb != nil), want, got)
			}
			pWant, err := db.SearchPartialReading(ctx, aliceID, "humain", &since, ex, time.UTC)
			if err != nil {
				t.Fatalf("%s old partial: %v", mode, err)
			}
			pGot, err := db.SearchPartialReadingInScope(ctx, aliceID, "humain", &since, sc, time.UTC)
			if err != nil {
				t.Fatalf("%s new partial: %v", mode, err)
			}
			assertJSONEqual(t, mode+" partial "+*flt.Space, pWant, pGot)
		}

		for _, spID := range []int64{proID, narrowID} {
			for _, emb := range []core.Embedder{nil, fake} {
				oldBriefEx := map[core.SearchKey]bool{}
				if err := db.readConn(ctx, func(c *sql.Conn) error {
					if err := excludeRows(ctx, c, oldBriefEx, "message",
						"SELECT m.id FROM message m JOIN canal c ON c.id=m.canal_id WHERE c.espace_id IS NOT ?", spID); err != nil {
						return err
					}
					return excludeRows(ctx, c, oldBriefEx, "evenement",
						"SELECT id FROM evenement WHERE espace_id IS NOT ?", spID)
				}); err != nil {
					t.Fatal(err)
				}
				wantB, err := db.Search(ctx, SearchOptions{
					Query: "roadmap", Types: []string{"message", "evenement"}, Limit: 20, Mixed: true,
					WithAutomated: true, Embedder: emb, Location: time.UTC, Exclude: oldBriefEx,
				})
				if err != nil {
					t.Fatal(err)
				}
				gotB, err := db.Search(ctx, SearchOptions{
					Query: "roadmap", Types: []string{"message", "evenement"}, Limit: 20, Mixed: true,
					WithAutomated: true, Embedder: emb, Location: time.UTC, Scope: newBriefSpaceScope(spID),
				})
				if err != nil {
					t.Fatal(err)
				}
				assertJSONEqual(t, fmt.Sprintf("%s brief space=%d emb=%v", mode, spID, emb != nil), wantB, gotB)

				oldAboutEx := map[core.SearchKey]bool{}
				var aboutSc *SearchScope
				if err := db.readConn(ctx, func(c *sql.Conn) error {
					as := aboutScope{channels: map[int64]aboutChannel{}, visible: map[int64]bool{}}
					hidden, qerr := aboutScopeChannels(ctx, c, &spID, &as)
					if qerr != nil {
						return qerr
					}
					aboutSc = newHiddenChannelsScope(hidden, as.visible)
					ids, qerr := messagesInChannelsOnConn(ctx, c, sortedMapIDs(hidden))
					if qerr != nil {
						return qerr
					}
					for id := range ids {
						oldAboutEx[core.SearchKey{Table: "message", ID: id}] = true
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				wantA, err := db.Search(ctx, SearchOptions{
					Query: "roadmap", Types: []string{"message"}, Limit: 20, WithAutomated: true,
					Embedder: emb, Location: time.UTC, Exclude: oldAboutEx,
				})
				if err != nil {
					t.Fatal(err)
				}
				gotA, err := db.Search(ctx, SearchOptions{
					Query: "roadmap", Types: []string{"message"}, Limit: 20, WithAutomated: true,
					Embedder: emb, Location: time.UTC, Scope: aboutSc,
				})
				if err != nil {
					t.Fatal(err)
				}
				assertJSONEqual(t, fmt.Sprintf("%s about space=%d emb=%v", mode, spID, emb != nil), wantA, gotA)
			}
		}
	}

	runChecks("owner", core.SearchQueryTypes)

	reach := &core.Reach{Spaces: map[int64]bool{proID: true, narrowID: true}}
	if err := db.SetReach(ctx, reach, true); err != nil {
		t.Fatalf("set reach: %v", err)
	}
	runChecks("limited", core.ReachSearchTypesOf(nil))
}

func TestSearchScopeTempTableAboveSQLFilterLimit(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	execState(t, db, "INSERT INTO espace (slug, nom, categorie, actif) VALUES ('s1','S1','pro',1)")
	s1 := scalar(t, db, "SELECT id FROM espace WHERE slug='s1'")
	execState(t, db, "INSERT INTO espace (slug, nom, categorie, actif) VALUES ('s2','S2','pro',1)")
	s2 := scalar(t, db, "SELECT id FROM espace WHERE slug='s2'")

	for i := range 520 {
		execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('m365','chat_1a1',?,?,?,'teams')",
			fmt.Sprintf("c1-%d", i), fmt.Sprintf("C1 %d", i), s1)
	}
	for i := range 580 {
		execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('m365','chat_1a1',?,?,?,'teams')",
			fmt.Sprintf("c2-%d", i), fmt.Sprintf("C2 %d", i), s2)
	}
	c1 := scalar(t, db, "SELECT MIN(id) FROM canal WHERE espace_id=?", s1)
	c2 := scalar(t, db, "SELECT MIN(id) FROM canal WHERE espace_id=?", s2)
	execState(t, db, "INSERT INTO message (canal_id, auteur_nom, emetteur, recu_le, objet, corps_texte, a_pieces, statut) VALUES (?,'A','autrui','2026-10-01T10:00:00Z','Budget','Budget s1 message',0,'nouveau')", c1)
	execState(t, db, "INSERT INTO message (canal_id, auteur_nom, emetteur, recu_le, objet, corps_texte, a_pieces, statut) VALUES (?,'B','autrui','2026-10-02T10:00:00Z','Budget','Budget s2 message',0,'nouveau')", c2)
	vec := core.EncodeVector(core.NormalizeVector([]float32{1, 0, 0, 0}))
	execState(t, db,
		"INSERT INTO embedding (objet_table, objet_id, modele, dim, hash_texte, vecteur, maj_le) SELECT 'message', id, ?, 4, 'h', ?, '2026-10-10T10:00:00Z' FROM message",
		core.DefaultSearchModel, vec)

	slug := "s1"
	ex, err := db.SearchScopeExclude(ctx, CoverageFilters{Space: &slug})
	if err != nil {
		t.Fatal(err)
	}
	sc, err := db.ResolveSearchScope(ctx, CoverageFilters{Space: &slug})
	if err != nil {
		t.Fatal(err)
	}
	fake := &countingFakeEmbedder{dim: 4}
	want, err := db.Search(ctx, SearchOptions{
		Query: "budget", Types: []string{"message"}, Limit: 10, Embedder: fake, Location: time.UTC, Exclude: ex,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.Search(ctx, SearchOptions{
		Query: "budget", Types: []string{"message"}, Limit: 10, Embedder: fake, Location: time.UTC, Scope: sc,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, "temp table >500 channels", want, got)
	if len(got.Results) != 1 {
		t.Fatalf("expected 1 result in s1, got %+v", got.Results)
	}
}
