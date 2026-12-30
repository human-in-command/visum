//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func seedTwoSpaces(t *testing.T, db *DB) {
	t.Helper()
	for _, statement := range []string{
		"INSERT INTO espace (id, slug, nom) VALUES (1,'work','Work'), (2,'home','Home')",
		"INSERT INTO compte (id, slug, espace_id, provider) VALUES (1,'work-mail',1,'demo'), (2,'home-mail',2,'demo')",
		"INSERT INTO personne (id, slug, nom, est_titulaire, scelle_le) VALUES (1,'open-person','Open Person',0,NULL), " +
			"(2,'elsewhere-person','Elsewhere Person',0,NULL), (3,'closed-person','Closed Person',0,'2026-10-01T08:00:00Z'), " +
			"(4,'owner-person','Owner Person',1,NULL)",
		"INSERT INTO identite (personne_id, systeme, type, valeur, valide_du) VALUES " +
			"(2,'demo','mail','elsewhere@example.com','2026-01-01T08:00:00Z'), " +
			"(3,'demo','mail','closed@example.com','2026-01-01T08:00:00Z')",
		"INSERT INTO canal (id, systeme, type, ref_externe, compte_id, espace_id) VALUES " +
			"(10,'demo','chat_groupe','chat:10',1,1), (20,'demo','chat_groupe','chat:20',2,2)",
		"INSERT INTO canal_membre (canal_id, personne_id) VALUES (10,1), (10,4), (20,2), (20,4)",
	} {
		execState(t, db, statement)
	}
}

func workReach() *core.Reach {
	return &core.Reach{Accounts: map[int64]bool{1: true}, Spaces: map[int64]bool{1: true},
		Channels: map[int64]bool{10: true}, Events: map[int64]bool{}}
}

func seedDeferredDebts(t *testing.T, db *DB) {
	t.Helper()
	seedTwoSpaces(t, db)
	for _, statement := range []string{
		"INSERT INTO envoi (id, canal_id, mode, le) VALUES (1,10,'valide','2026-12-10T08:00:00Z'), " +
			"(2,20,'valide','2026-12-10T08:00:00Z')",
		"INSERT INTO preflight (id, expire_le, action, canal_id, destinataires, sujet_texte, engagement) VALUES " +
			"(1,'2026-12-10T08:20:00Z','message',10,'[]','work','non'), " +
			"(2,'2026-12-10T08:20:00Z','message',20,'[]','home','non')",
		"INSERT INTO qualification_differee (preflight_id, envoi_id, type, personne_id, identifiant, libelle) VALUES " +
			"(1,1,'personne',1,'open-person','Open Person'), (1,1,'personne',NULL,'new@example.com','New Contact'), " +
			"(1,1,'sujet',NULL,'work-topic','Work Topic'), (1,1,'personne',2,'elsewhere-person','Elsewhere Person'), " +
			"(1,1,'personne',NULL,'Elsewhere@example.com','Elsewhere Typed'), " +
			"(1,1,'personne',3,'closed-person','Closed Person'), (1,1,'personne',NULL,'Closed@example.com','Closed Typed'), " +
			"(1,1,'personne',NULL,'closed-person','Closed Slug'), " +
			"(2,2,'personne',NULL,'far@example.com','Far Contact'), (2,2,'sujet',NULL,'home-topic','Home Topic')",
	} {
		execState(t, db, statement)
	}
}

func TestDeferredQualificationsStayInTheReachAndNeverNameTheSealed(t *testing.T) {
	inReach := []string{"Open Person", "New Contact", "Work Topic"}
	outOfReach := []string{"Elsewhere Person", "Far Contact", "Home Topic"}
	sealed := []string{"Closed Person", "Closed Typed", "Closed Slug", "closed-person", "losed@example.com"}
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		reach         *core.Reach
		shown, hidden []string
	}{
		"without a reach": {nil, append(append([]string{}, inReach...), outOfReach...), sealed},
		"with a reach": {workReach(), inReach, append(append([]string{"Elsewhere Typed", "lsewhere@example.com"},
			outOfReach...), sealed...)},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			db := openTestDB(t)
			seedDeferredDebts(t, db)
			if err := db.SetReach(ctx, c.reach, false); err != nil {
				t.Fatal(err)
			}
			toHandle, err := db.ToHandleConversations(ctx, ToHandleOptions{NowISO: agendaFixtureNow, Location: time.UTC,
				Translator: tr})
			if err != nil {
				t.Fatal(err)
			}
			brief, err := db.BriefDay(ctx, agendaFixtureNow, time.UTC, tr)
			if err != nil {
				t.Fatal(err)
			}
			for view, deferred := range map[string]*DeferredQualification{"to-handle": toHandle.Deferred,
				"brief": brief.DeferredQualification} {
				encoded, err := json.Marshal(deferred)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range c.shown {
					if !strings.Contains(string(encoded), want) {
						t.Errorf("%s misses %q: %s", view, want, encoded)
					}
				}
				for _, unwanted := range c.hidden {
					if strings.Contains(string(encoded), unwanted) {
						t.Errorf("%s shows %q: %s", view, unwanted, encoded)
					}
				}
			}
		})
	}
}

func TestPreviousDeferredUsesCountOnlyTheReach(t *testing.T) {
	for name, c := range map[string]struct {
		reach *core.Reach
		want  int64
	}{"without a reach": {nil, 1}, "with a reach": {workReach(), 0}} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			db := openTestDB(t)
			seedDeferredDebts(t, db)
			if err := db.SetReach(ctx, c.reach, false); err != nil {
				t.Fatal(err)
			}
			got, err := db.previousDeferredUses(ctx, nil, "far@example.com")
			if err != nil || got != c.want {
				t.Errorf("uses = %d, want %d (%v)", got, c.want, err)
			}
		})
	}
}

func TestEveryTableIsCutOrListedAsUncut(t *testing.T) {
	db := openTestDB(t)
	tables := map[string]bool{}
	if err := db.readConn(context.Background(), func(c *sql.Conn) error {
		return eachRow(context.Background(), c, "SELECT name FROM main.sqlite_master WHERE type='table' "+
			"AND name NOT LIKE 'sqlite~_%' ESCAPE '~' AND name NOT LIKE '%~_fts' ESCAPE '~' "+
			"AND name NOT LIKE '%~_fts~_%' ESCAPE '~'", func(scan scanFunc) error {
			var name string
			if err := scan(&name); err != nil {
				return err
			}
			tables[name] = true
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	cut, uncut := map[string]bool{}, map[string]bool{}
	for _, v := range installedReachViews(true) {
		cut[v.table] = true
	}
	for _, name := range reachUncutTables {
		uncut[name] = true
		if !tables[name] || cut[name] {
			t.Errorf("%s is listed as uncut: in the schema %v, cut %v", name, tables[name], cut[name])
		}
	}
	for name := range tables {
		if !cut[name] && !uncut[name] {
			t.Errorf("%s is new: cut it to the reach, or list it as uncut once every reader is checked", name)
		}
	}
}

var reachUncutTables = []string{
	"canal_garde", "client_key", "client_key_checkpoint", "client_key_reach", "client_key_wake", "curseur", "decision",
	"depot", "depot_agent", "depot_poste", "dossier_etat", "dossier_personne", "element_origine", "embedding",
	"embedding_etat", "embedding_objet", "embedding_passage", "follow_condition", "follow_rule", "fusion_personne",
	"groupe", "groupe_membre", "historique", "lecon", "lien", "mail_list", "mail_mark", "mandat", "mandat_etat",
	"message_cjk_dirty", "message_key_follow", "parole", "parole_usage", "personne_distincte", "qualification_differee",
	"regle_mode", "regle_urgence", "reglage", "rule_shown", "secret", "signal_apprentissage", "sujet", "sujet_depot",
	"sujet_espace", "wake_pace", "wake_subscription",
}
