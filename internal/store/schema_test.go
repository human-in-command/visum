//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// SHA-256 of the schema Visum 0.3.2 shipped: BaseSQL must stay that text, byte for byte.
const baseFingerprint = "963068f56fc339d095c39dfcf25ebe2676e2e89a7aafaa170ac0ca8506a13d20"

var (
	wantIndexes = []string{
		"agenda_lien_inv", "agenda_lien_u", "alias_norm", "canal_compte", "canal_espace", "canal_membre_c",
		"compte_espace", "confiance_pers", "depot_agent_depot", "depot_poste_depot", "embedding_modele",
		"element_origine_u", "embedding_passage_u", "embedding_u", "envoi_agenda_en_cours", "envoi_agenda_evt", "envoi_internet_id", "envoi_mail_cle",
		"envoi_mail_en_cours", "envoi_reel_unique", "envoi_ref", "evenement_canal", "evenement_espace", "fait_pers",
		"follow_rule_actives", "fusion_personne_absorbe", "historique_l", "identite_val", "lien_objet", "lien_valeur",
		"message_auteur", "message_canal", "message_conv", "message_destinataire_m", "message_destinataire_p", "message_destinataire_u",
		"message_dossier", "message_emetteur_i", "message_internet_id", "message_owner_time", "message_reaction_m", "message_reporte", "message_statut_i", "message_statut_m",
		"message_sujet",
		"note_objet", "piece_fichier_piece", "preflight_envoi", "preflight_etat", "qualification_differee_active",
		"qualification_differee_pers", "reunion_decision_cle", "reunion_decision_evt", "rule_origine",
		"rule_shown_proposition", "rule_shown_rule", "rule_target_rule", "signal_apprentissage_etat",
		"style_titulaire_en_cours", "style_titulaire_perimetre", "style_titulaire_personne", "sujet_depot_depot",
		"sujet_depot_sujet",
	}
	wantViews    = []string{"v_a_reevaluer", "v_candidats", "v_derniere_interaction", "v_index", "v_matrice", "v_registre"}
	wantTriggers = []string{
		"decision_lecture_seule_delete", "decision_lecture_seule_insert", "decision_lecture_seule_update",
		"element_origine_confiance_ad", "element_origine_fait_personne_ad", "element_origine_identite_ad",
		"element_origine_note_ad", "element_origine_personne_ad", "element_origine_personne_alias_ad",
		"element_origine_personne_sujet_ad", "element_origine_relation_ad", "lecon_lecture_seule_delete",
		"lecon_lecture_seule_insert", "lecon_lecture_seule_update", "message_ai", "message_au",
		"message_cjk_ad", "message_cjk_ai", "message_cjk_au",
		"regle_urgence_lecture_seule_delete", "regle_urgence_lecture_seule_insert",
		"regle_urgence_lecture_seule_update"}
	tablesAddedAfter032 = []string{"secret", "depot_poste", "depot_agent", "sujet_depot", "follow_rule",
		"personne_distincte", "rule", "rule_shown", "embedding_objet", "embedding_passage", "rule_target", "wake_pace",
		"qualification_differee", "client_key", "piece_fichier", "parole_usage",
		"client_key_reach", "mail_mark", "message_claim", "wake_subscription", "client_key_wake",
		"client_key_checkpoint", "sujet_espace",
		"element_origine", "message_key_follow", "message_cjk_fts", "message_cjk_dirty"}
)

func fixedNow() time.Time { return time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC) }

func migrateForTest(t *testing.T, db *sql.DB) {
	t.Helper()
	if err := MigrateWith(context.Background(), db, MigrateOptions{Now: fixedNow}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
}

func names(t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.Query(query, args...)
	if err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Errorf("close %q: %v", query, err)
		}
	}()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan %q: %v", query, err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read %q: %v", query, err)
	}
	return out
}

// The FTS5 shadow tables' text is left out: it belongs to the SQLite version, not to the migrations.
func masterDump(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query("SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name")
	if err != nil {
		t.Fatalf("read sqlite_master: %v", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Errorf("close sqlite_master: %v", err)
		}
	}()
	var b strings.Builder
	for rows.Next() {
		var kind, name, table string
		var text sql.NullString
		if err := rows.Scan(&kind, &name, &table, &text); err != nil {
			t.Fatalf("scan sqlite_master: %v", err)
		}
		body := "NULL"
		if text.Valid {
			body = text.String
		}
		if strings.HasPrefix(name, "message_fts_") || strings.HasPrefix(name, "message_cjk_fts_") {
			body = "<fts5 shadow>"
		}
		fmt.Fprintf(&b, "%s|%s|%s\n%s\n", kind, name, table, body)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read sqlite_master: %v", err)
	}
	return b.String()
}

var stampPattern = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`)

func cell(t *testing.T, v any) string {
	t.Helper()
	switch x := v.(type) {
	case nil:
		return "NULL"
	case int64:
		return fmt.Sprintf("%d", x)
	case []byte:
		return "x'" + hex.EncodeToString(x) + "'"
	case string:
		if stampPattern.MatchString(x) && !strings.HasPrefix(x, "2025-") {
			return "<now>"
		}
		return "'" + strings.ReplaceAll(strings.ReplaceAll(x, `\`, `\\`), "\n", `\n`) + "'"
	default:
		t.Fatalf("unexpected value %T %v", v, v)
		return ""
	}
}

func rowsDump(t *testing.T, db *sql.DB) string {
	t.Helper()
	tables := names(t, db, "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")
	var b strings.Builder
	for _, table := range tables {
		if strings.HasPrefix(table, "sqlite_") || strings.HasPrefix(table, "message_fts") ||
			strings.HasPrefix(table, "message_cjk_fts") {
			continue
		}
		fmt.Fprintf(&b, "== %s\n", table)
		func() {
			rows, err := db.Query(fmt.Sprintf(`SELECT * FROM "%s" ORDER BY rowid`, table))
			if err != nil {
				t.Fatalf("read %s: %v", table, err)
			}
			defer func() {
				if err := rows.Close(); err != nil {
					t.Errorf("close %s: %v", table, err)
				}
			}()
			cols, err := rows.Columns()
			if err != nil {
				t.Fatalf("columns of %s: %v", table, err)
			}
			for rows.Next() {
				values := make([]any, len(cols))
				ptrs := make([]any, len(cols))
				for i := range values {
					ptrs[i] = &values[i]
				}
				if err := rows.Scan(ptrs...); err != nil {
					t.Fatalf("scan %s: %v", table, err)
				}
				cells := make([]string, len(values))
				for i, v := range values {
					cells[i] = cell(t, v)
				}
				b.WriteString(strings.Join(cells, " | ") + "\n")
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("read %s: %v", table, err)
			}
		}()
	}
	return b.String()
}

func load032(t *testing.T, db *sql.DB) {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join("testdata", "v0_3_2_fixture.sql"))
	if err != nil {
		t.Fatalf("read the fixture: %v", err)
	}
	mustExec(t, db, BaseSQL)
	mustExec(t, db, fmt.Sprintf("PRAGMA user_version = %d", Version032))
	mustExec(t, db, string(fixture))
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func assertNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(sortedCopy(want), ",") {
		t.Errorf("%s:\n got %v\nwant %v", what, got, sortedCopy(want))
	}
}

func assertShape(t *testing.T, db *sql.DB) {
	t.Helper()
	if got := queryInt(t, db, "PRAGMA user_version"); got != LatestVersion {
		t.Errorf("user_version: got %d, want %d", got, LatestVersion)
	}
	shadows := names(t, db, "SELECT name FROM sqlite_master WHERE type='table' AND name LIKE 'message_fts_%' "+
		"ORDER BY name")
	assertNames(t, "FTS5 shadow tables", shadows,
		[]string{"message_fts_config", "message_fts_data", "message_fts_docsize", "message_fts_idx"})
	cjkShadows := names(t, db, "SELECT name FROM sqlite_master WHERE type='table' AND name LIKE 'message_cjk_fts_%' "+
		"ORDER BY name")
	assertNames(t, "CJK FTS5 shadow tables", cjkShadows,
		[]string{"message_cjk_fts_config", "message_cjk_fts_content", "message_cjk_fts_data", "message_cjk_fts_docsize", "message_cjk_fts_idx"})
	assertNames(t, "indexes", names(t, db, "SELECT name FROM sqlite_master WHERE type='index' "+
		"AND name NOT LIKE 'sqlite\\_%' ESCAPE '\\' ORDER BY name"), wantIndexes)
	assertNames(t, "views", names(t, db, "SELECT name FROM sqlite_master WHERE type='view' ORDER BY name"), wantViews)
	assertNames(t, "triggers", names(t, db, "SELECT name FROM sqlite_master WHERE type='trigger' ORDER BY name"),
		wantTriggers)
	if len(wantIndexes) != 63 || len(wantViews) != 6 || len(wantTriggers) != 22 {
		t.Errorf("expected shape: %d indexes, %d views, %d triggers; want 63, 6, 22", len(wantIndexes),
			len(wantViews), len(wantTriggers))
	}
	if got := queryInt(t, db, "PRAGMA foreign_keys"); got != 1 {
		t.Errorf("foreign_keys after the migration: got %d, want 1", got)
	}
	if got := len(names(t, db, "SELECT \"table\" FROM pragma_foreign_key_check")); got != 0 {
		t.Errorf("foreign key violations after the migration: %d", got)
	}
}

func TestBaseSQLIsTheSchemaOf032(t *testing.T) {
	sum := sha256.Sum256([]byte(BaseSQL))
	if got := hex.EncodeToString(sum[:]); got != baseFingerprint {
		t.Errorf("SHA-256 of BaseSQL: got %s, want %s", got, baseFingerprint)
	}
	if BaseVersion != 23 || Version032 != 1 {
		t.Errorf("versions: base %d, 0.3.2 %d; want 23, 1", BaseVersion, Version032)
	}
}

func TestChainIsNumberedWithoutGap(t *testing.T) {
	for i, step := range chain {
		if want := int64(BaseVersion + 1 + i); step.version != want {
			t.Errorf("step %d: version %d, want %d", i, step.version, want)
		}
		if step.apply == nil {
			t.Errorf("migration %d has nothing to apply", step.version)
		}
	}
	if last := chain[len(chain)-1].version; last != LatestVersion {
		t.Errorf("last migration %d, LatestVersion %d", last, LatestVersion)
	}
}

func TestTablesOf032(t *testing.T) {
	if len(tables032) != 55 {
		t.Errorf("tables of the 0.3.2 schema: got %d, want 55", len(tables032))
	}
	held := map[string]bool{}
	for _, name := range tables032 {
		held[name] = true
	}
	for _, name := range tablesAddedAfter032 {
		if held[name] {
			t.Errorf("%s was added after 0.3.2 but is counted in its schema", name)
		}
	}
	for _, name := range []string{"personne", "message_fts", "reponse_titulaire", "curseur", "espace"} {
		if !held[name] {
			t.Errorf("%s is missing from the 0.3.2 tables", name)
		}
	}
}

func TestTablesCreated(t *testing.T) {
	got := tablesCreated("CREATE TABLE a (x);\nCREATE TABLE IF NOT EXISTS \"b\" (y);\n" +
		"CREATE VIRTUAL TABLE c USING fts5(z);\nCREATE INDEX i ON a (x);")
	if strings.Join(got, ",") != "a,b,c" {
		t.Errorf("tablesCreated: got %v, want [a b c]", got)
	}
}

func TestRecognize(t *testing.T) {
	all := append(append([]string(nil), tables032...), tablesAddedAfter032...)
	without := func(drop string) []string {
		var out []string
		for _, n := range tables032 {
			if n != drop {
				out = append(out, n)
			}
		}
		return out
	}
	for _, c := range []struct {
		version int64
		tables  []string
		action  schemaAction
		start   int64
	}{
		{0, nil, actionChain, 0},
		{0, []string{"sqlite_sequence"}, actionChain, 0},
		{0, []string{"personne"}, actionUnknown, 0},
		{1, tables032, actionRenumber032, 23},
		{1, append(append([]string(nil), tables032...), "secret", "sqlite_sequence"), actionRenumber032, 23},
		{1, without("espace"), actionUnknown, 1},
		{21, all, actionUnknown, 21},
		{22, tables032, actionUnknown, 22},
		{-3, nil, actionUnknown, -3},
		{23, tables032, actionChain, 23},
		{32, all, actionChain, 32},
		{42, all, actionChain, 42},
		{46, all, actionChain, 46},
		{46, nil, actionChain, 46},
		{LatestVersion, all, actionChain, LatestVersion},
		{LatestVersion, nil, actionChain, LatestVersion},
		{LatestVersion + 1, all, actionNewer, LatestVersion + 1},
		{LatestVersion + 1, nil, actionNewer, LatestVersion + 1},
	} {
		action, start := recognize(c.version, c.tables)
		if action != c.action || start != c.start {
			t.Errorf("recognize(%d, %d tables): got (%d, %d), want (%d, %d)", c.version, len(c.tables), action,
				start, c.action, c.start)
		}
	}
}

func TestMigrateNewDatabase(t *testing.T) {
	db := openMemoryDB(t)
	migrateForTest(t, db)
	assertShape(t, db)
	if got := queryInt(t, db, "SELECT count(*) FROM reglage"); got != 4 {
		t.Errorf("seeded settings: got %d, want 4", got)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM reglage WHERE maj_le = '2026-12-14T09:00:00Z'"); got != 4 {
		t.Errorf("settings seeded at the clock of the migration: got %d, want 4", got)
	}
}

func TestEveryTableHasARuleForTheTrialCopy(t *testing.T) {
	db := openMemoryDB(t)
	migrateForTest(t, db)
	tables := names(t, db, "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")
	if unknown := core.UnclassifiedTrialTables(tables); len(unknown) > 0 {
		t.Errorf("tables without a rule for the trial copy, add it in core: %v", unknown)
	}
	for _, action := range []core.TrialTableAction{core.TrialTableKept, core.TrialTableEmptied, core.TrialTableScrubbed} {
		for _, table := range core.TrialTables(action) {
			if !slices.Contains(tables, table) {
				t.Errorf("%s has a rule for the trial copy and does not exist", table)
			}
		}
	}
	mustExec(t, db, "INSERT INTO reveil (id, le, agent, motif, detail, notify_detail) VALUES "+
		"(1, 'x', 'a', 'point', 'raw error', 'raw output'), (2, 'x', 'a', 'sante', 'ombre', NULL)")
	mustExec(t, db, "INSERT INTO historique (table_nom, ligne_id, champ, apres, le) VALUES "+
		"('reveil', 1, 'avertissement', 'raw error', 'x'), ('reveil', 1, 'point', '8h', 'x')")
	if _, err := scrubTrialCopy(context.Background(), db, "2026-12-14T09:00:00Z"); err != nil {
		t.Fatalf("scrub a migrated database: %v", err)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM reglage WHERE cle='demo' AND valeur='1'"); got != 1 {
		t.Errorf("the trial mark: got %d rows, want 1", got)
	}
	assertNames(t, "wake-up texts left", names(t, db, "SELECT COALESCE(detail,'')||'|'||COALESCE(notify_detail,'') "+
		"FROM reveil ORDER BY 1"), []string{"|", "ombre|"})
	assertNames(t, "wake-up history left", names(t, db, "SELECT champ FROM historique WHERE table_nom='reveil'"),
		[]string{"point"})
}

func TestMigratePopulated032Database(t *testing.T) {
	db := openMemoryDB(t)
	load032(t, db)
	migrateForTest(t, db)
	assertShape(t, db)

	if got := names(t, db, "SELECT CAST(rowid AS TEXT) FROM message_fts WHERE message_fts MATCH ? "+
		"ORDER BY rowid", "budget"); strings.Join(got, ",") != "1,3" {
		t.Errorf("full-text search for budget: got %v, want [1 3]", got)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM message_fts WHERE message_fts MATCH ? "+
		"AND bm25(message_fts) < 0", "budget"); got != 2 {
		t.Errorf("matches bm25 ranks: got %d, want 2", got)
	}
	mustExec(t, db, "UPDATE message SET objet = 'Quarterly forecast', corps_texte = 'Forecast only' WHERE id = 1")
	if got := names(t, db, "SELECT CAST(rowid AS TEXT) FROM message_fts WHERE message_fts MATCH ?",
		"forecast"); strings.Join(got, ",") != "1" {
		t.Errorf("full-text search after an update: got %v, want [1]", got)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM rule WHERE json_valid(moments)"); got != 9 {
		t.Errorf("rules with valid JSON moments: got %d, want 9", got)
	}
	if _, err := db.Exec("INSERT INTO decision (texte, valide_du) VALUES ('x', '2025-01-01T00:00:00Z')"); err == nil {
		t.Error("a write to decision after migration 37 was accepted")
	}
	if _, err := db.Exec("DELETE FROM regle_urgence"); err == nil {
		t.Error("a write to regle_urgence after migration 30 was accepted")
	}
}

func TestMigrateTwiceChangesNothing(t *testing.T) {
	for _, populated := range []bool{false, true} {
		db := openMemoryDB(t)
		if populated {
			load032(t, db)
		}
		migrateForTest(t, db)
		master, data := masterDump(t, db), rowsDump(t, db)
		migrateForTest(t, db)
		if got := queryInt(t, db, "PRAGMA user_version"); got != LatestVersion {
			t.Errorf("populated %v: user_version after a second run: %d", populated, got)
		}
		if masterDump(t, db) != master {
			t.Errorf("populated %v: a second run changed the schema", populated)
		}
		if rowsDump(t, db) != data {
			t.Errorf("populated %v: a second run changed the rows", populated)
		}
	}
}

func TestMigrationsReplayedFindTheirWorkDone(t *testing.T) {
	db := openMemoryDB(t)
	migrateForTest(t, db)
	want := masterDump(t, db)

	mustExec(t, db, "DROP TABLE qualification_differee")
	mustExec(t, db, "PRAGMA user_version = 41")
	migrateForTest(t, db)
	if got := masterDump(t, db); got != want {
		t.Error("migration 42 replayed did not make qualification_differee again as it was")
	}
	mustExec(t, db, "PRAGMA user_version = 32")
	migrateForTest(t, db)
	if got := masterDump(t, db); got != want {
		t.Error("migrations 33 to 46 replayed on an up-to-date database changed its schema")
	}

	mustExec(t, db, "INSERT INTO sujet (slug, libelle, projet_tracker) VALUES ('s', 'S', 'PRJ')")
	mustExec(t, db, "ALTER TABLE sujet RENAME COLUMN projet_tracker TO projet_ancien")
	mustExec(t, db, "PRAGMA user_version = 32")
	migrateForTest(t, db)
	if got := names(t, db, "SELECT projet_tracker FROM sujet WHERE slug = 's'"); strings.Join(got, ",") != "PRJ" {
		t.Errorf("projet_tracker after migration 33: got %v, want [PRJ]", got)
	}
}

func TestMigration25GivesOldRoutingColumnsTheirGenericNames(t *testing.T) {
	db := databaseAt(t, 24)
	old := strings.NewReplacer("coche_annuaire", "coche_ancien", "nom_annuaire", "nom_ancien",
		"adresse TEXT", "adresse_ancien TEXT", " fil INTEGER", " fil_ancien INTEGER").Replace(sqlRouting)
	mustExec(t, db, old)
	mustExec(t, db, "INSERT INTO depot (nom) VALUES ('visum')")
	mustExec(t, db, "INSERT INTO depot_agent (depot_id, adresse_ancien, fil_ancien, valide_du) "+
		"VALUES (1, 'agent@example.com', 12, '2025-01-01T00:00:00Z')")
	migrateForTest(t, db)
	for _, r := range routingRenames {
		if got := queryInt(t, db, "SELECT count(*) FROM pragma_table_info(?) WHERE name = ?", r[0], r[2]); got != 1 {
			t.Errorf("%s.%s after migration 25: %d columns", r[0], r[2], got)
		}
	}
	if got := names(t, db, "SELECT adresse || '/' || fil FROM depot_agent"); strings.Join(got, ",") != "agent@example.com/12" {
		t.Errorf("routing values after the rename: got %v", got)
	}
}

func assertRefusedIntact(t *testing.T, db *sql.DB, want error) {
	t.Helper()
	before, version := masterDump(t, db), queryInt(t, db, "PRAGMA user_version")
	err := MigrateWith(context.Background(), db, MigrateOptions{Now: fixedNow})
	if !errors.Is(err, want) {
		t.Fatalf("migrate: got %v, want %v", err, want)
	}
	if masterDump(t, db) != before {
		t.Error("a refused database had its schema changed")
	}
	if got := queryInt(t, db, "PRAGMA user_version"); got != version {
		t.Errorf("a refused database had its version changed: %d, was %d", got, version)
	}
	if got := queryInt(t, db, "PRAGMA foreign_keys"); got != 1 {
		t.Errorf("foreign_keys after a refusal: got %d, want 1", got)
	}
}

func TestMigrateRefusesANewerDatabase(t *testing.T) {
	db := openMemoryDB(t)
	mustExec(t, db, "CREATE TABLE personne (id INTEGER PRIMARY KEY)")
	mustExec(t, db, fmt.Sprintf("PRAGMA user_version = %d", LatestVersion+1))
	assertRefusedIntact(t, db, ErrNewerSchema)
}

func TestMigrateRefusesAnUnknownDatabase(t *testing.T) {
	for _, c := range []struct {
		name    string
		version int
		ddl     string
	}{
		{"no version but a table", 0, "CREATE TABLE autre (id INTEGER PRIMARY KEY)"},
		{"an older numbering", 21, "CREATE TABLE personne (id INTEGER PRIMARY KEY)"},
		{"version 1 without the 0.3.2 tables", 1, "CREATE TABLE personne (id INTEGER PRIMARY KEY)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := openMemoryDB(t)
			mustExec(t, db, c.ddl)
			mustExec(t, db, fmt.Sprintf("PRAGMA user_version = %d", c.version))
			assertRefusedIntact(t, db, ErrUnknownSchema)
		})
	}
}

func databaseAt(t *testing.T, version int64) *sql.DB {
	t.Helper()
	db := openMemoryDB(t)
	ctx := context.Background()
	c, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("take the connection: %v", err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Errorf("release the connection: %v", err)
		}
	}()
	env := newMigrationEnv(MigrateOptions{Now: fixedNow})
	steps := append([]migrationStep{{BaseVersion, execScript(BaseSQL)}}, chain...)
	for _, step := range steps {
		if step.version > version {
			break
		}
		if err := applyStep(ctx, c, step, env); err != nil {
			t.Fatalf("migration %d: %v", step.version, err)
		}
	}
	return db
}

func TestMigrationAddingForeignKeyViolationsIsRolledBack(t *testing.T) {
	db := databaseAt(t, 29)
	mustExec(t, db, "PRAGMA foreign_keys = OFF")
	mustExec(t, db, "INSERT INTO regle_urgence (type, personne_id, motif, valide_du) "+
		"VALUES ('personne', 999, 'ghost', '2025-01-01T00:00:00Z')")
	err := MigrateWith(context.Background(), db, MigrateOptions{Now: fixedNow})
	if !errors.Is(err, ErrForeignKeyViolations) {
		t.Fatalf("migrate: got %v, want %v", err, ErrForeignKeyViolations)
	}
	if !strings.Contains(err.Error(), "migration 30") {
		t.Errorf("the refusal does not name migration 30: %v", err)
	}
	if got := queryInt(t, db, "PRAGMA user_version"); got != 29 {
		t.Errorf("user_version after the rollback: got %d, want 29", got)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM sqlite_master WHERE name = 'follow_rule'"); got != 0 {
		t.Error("follow_rule survived the rollback of migration 30")
	}
	if got := queryInt(t, db, "PRAGMA foreign_keys"); got != 1 {
		t.Errorf("foreign_keys after the rollback: got %d, want 1", got)
	}
}

func TestMigrationToleratesForeignKeyViolationsAlreadyThere(t *testing.T) {
	db := databaseAt(t, 29)
	mustExec(t, db, "PRAGMA foreign_keys = OFF")
	mustExec(t, db, "INSERT INTO message_statut (message_id, statut, le) VALUES (999, 'nouveau', '2025-01-01T00:00:00Z')")
	migrateForTest(t, db)
	if got := queryInt(t, db, "PRAGMA user_version"); got != LatestVersion {
		t.Errorf("user_version: got %d, want %d", got, LatestVersion)
	}
}

func TestMigration43AddsEditedAtColumn(t *testing.T) {
	db := databaseAt(t, 42)
	migrateForTest(t, db)
	if got := queryInt(t, db, "PRAGMA user_version"); got != LatestVersion {
		t.Errorf("user_version after migration 43: got %d, want %d", got, LatestVersion)
	}
	found := false
	for _, c := range names(t, db, "SELECT name FROM pragma_table_info('message') ORDER BY cid") {
		if c == "edited_at" {
			found = true
		}
	}
	if !found {
		t.Error("edited_at column missing after migration 43")
	}
	mustExec(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre) VALUES ('demo','chat_1a1','ch-43','Canal 43')")
	cid := queryInt(t, db, "SELECT MAX(id) FROM canal")
	mustExec(t, db, "INSERT INTO message (canal_id, ref_message, recu_le, corps_texte, statut) VALUES (?, 'msg-43', '2026-10-20T10:00:00Z', 'body', 'nouveau')", cid)
	if got := queryInt(t, db, "SELECT count(*) FROM message WHERE ref_message='msg-43' AND edited_at IS NULL"); got != 1 {
		t.Errorf("edited_at nullable: got %d rows with NULL edited_at, want 1", got)
	}
}

func TestMigration44AddsScelleLeColumn(t *testing.T) {
	db := databaseAt(t, 43)
	migrateForTest(t, db)
	if got := queryInt(t, db, "PRAGMA user_version"); got != LatestVersion {
		t.Errorf("user_version after migration 44: got %d, want %d", got, LatestVersion)
	}
	found := false
	for _, c := range names(t, db, "SELECT name FROM pragma_table_info('personne') ORDER BY cid") {
		if c == "scelle_le" {
			found = true
		}
	}
	if !found {
		t.Error("scelle_le column missing after migration 44")
	}
}

func TestMigration47AddsHistoriqueAppelantColumn(t *testing.T) {
	db := databaseAt(t, 46)
	migrateForTest(t, db)
	if got := queryInt(t, db, "PRAGMA user_version"); got != LatestVersion {
		t.Errorf("user_version after migration 47: got %d, want %d", got, LatestVersion)
	}
	found := false
	for _, c := range names(t, db, "SELECT name FROM pragma_table_info('historique') ORDER BY cid") {
		if c == "appelant" {
			found = true
		}
	}
	if !found {
		t.Error("appelant column missing after migration 47")
	}
	// The caller is NULL when nothing authenticated the call.
	mustExec(t, db, "INSERT INTO historique (table_nom, ligne_id, champ, par, le, appelant) "+
		"VALUES ('personne', 1, 'nom', 'assistant', '2026-12-21T09:00:00Z', 'key:agent/abcd1234')")
	if got := queryInt(t, db, "SELECT count(*) FROM historique WHERE appelant = 'key:agent/abcd1234'"); got != 1 {
		t.Errorf("a journal line with its caller: got %d rows, want 1", got)
	}
	if _, err := db.Exec("INSERT INTO historique (table_nom, ligne_id, champ, par, le) " +
		"VALUES ('personne', 1, 'nom', 'other', '2026-12-21T09:00:00Z')"); err == nil {
		t.Error("par still refuses an actor outside the closed list")
	}
}

func TestMigration72AddsCheckpointReadAtColumn(t *testing.T) {
	db := databaseAt(t, 71)
	migrateForTest(t, db)
	if got := queryInt(t, db, "PRAGMA user_version"); got != LatestVersion {
		t.Errorf("user_version after migration 72: got %d, want %d", got, LatestVersion)
	}
	found := false
	for _, c := range names(t, db, "SELECT name FROM pragma_table_info('client_key_checkpoint') ORDER BY cid") {
		if c == "read_at" {
			found = true
		}
	}
	if !found {
		t.Error("read_at column missing on client_key_checkpoint after migration 72")
	}
	mustExec(t, db, "INSERT INTO client_key (label, key_hash, prefix, role, created_at) "+
		"VALUES ('agent-72', 'hash-72', '12345678', 'drafter', '2026-12-27T10:00:00Z')")
	kid := queryInt(t, db, "SELECT MAX(id) FROM client_key")
	mustExec(t, db, "INSERT INTO client_key_checkpoint (client_key_id, previous_at, closed) VALUES (?, NULL, NULL)", kid)
	if got := queryInt(t, db, "SELECT count(*) FROM client_key_checkpoint WHERE client_key_id=? AND read_at IS NULL", kid); got != 1 {
		t.Errorf("read_at nullable: got %d rows with NULL read_at, want 1", got)
	}
	mustExec(t, db, "UPDATE client_key_checkpoint SET read_at='2026-12-27T10:05:00Z' WHERE client_key_id=?", kid)
	if got := names(t, db, "SELECT read_at FROM client_key_checkpoint WHERE client_key_id=?", kid); strings.Join(got, ",") != "2026-12-27T10:05:00Z" {
		t.Errorf("read_at value: got %v", got)
	}
}

func TestMigration73AddsMessageCJKFTS(t *testing.T) {
	db := databaseAt(t, 72)
	mustExec(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre) VALUES ('lark','chat_1a1','ch-73','Canal 73')")
	cid := queryInt(t, db, "SELECT MAX(id) FROM canal")
	mustExec(t, db, "INSERT INTO message (canal_id, ref_message, recu_le, objet, corps_texte, statut) VALUES "+
		"(?, 'cjk-zh', '2026-12-28T08:00:00Z', '项目预算', '明天下午讨论项目预算审批', 'nouveau'),"+
		"(?, 'cjk-mix', '2026-12-28T09:00:00Z', '飞书通知', '请看飞书API文档和Q3预算', 'nouveau'),"+
		"(?, 'cjk-ja', '2026-12-28T10:00:00Z', '会議メモ', 'カタカナとひらがなの確認', 'nouveau'),"+
		"(?, 'latin-fr', '2026-12-28T11:00:00Z', 'Budget trimestriel', 'Bonjour, review the quarterly budget', 'nouveau')",
		cid, cid, cid, cid)
	zhID := queryInt(t, db, "SELECT id FROM message WHERE ref_message='cjk-zh'")
	mixID := queryInt(t, db, "SELECT id FROM message WHERE ref_message='cjk-mix'")
	jaID := queryInt(t, db, "SELECT id FROM message WHERE ref_message='cjk-ja'")

	migrateForTest(t, db)
	assertShape(t, db)

	if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_fts"); got != 3 {
		t.Errorf("backfilled CJK rows: got %d, want 3", got)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_dirty"); got != 0 {
		t.Errorf("dirty rows after backfill: got %d, want 0", got)
	}
	wantBudget := fmt.Sprintf("%d,%d", zhID, mixID)
	if got := names(t, db, "SELECT CAST(rowid AS TEXT) FROM message_cjk_fts WHERE message_cjk_fts MATCH ? ORDER BY rowid", `"预 算"`); strings.Join(got, ",") != wantBudget {
		t.Errorf("CJK MATCH budget: got %v, want [%s]", got, wantBudget)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_fts WHERE message_cjk_fts MATCH ? AND bm25(message_cjk_fts) < 0", `"预 算"`); got != 2 {
		t.Errorf("CJK bm25 ranked matches: got %d, want 2", got)
	}
	if got := names(t, db, "SELECT CAST(rowid AS TEXT) FROM message_cjk_fts WHERE message_cjk_fts MATCH ? ORDER BY rowid", `"项 目 预 算"`); strings.Join(got, ",") != fmt.Sprintf("%d", zhID) {
		t.Errorf("CJK MATCH phrase: got %v, want [%d]", got, zhID)
	}
	if got := names(t, db, "SELECT CAST(rowid AS TEXT) FROM message_cjk_fts WHERE message_cjk_fts MATCH ? ORDER BY rowid", `"api"`); strings.Join(got, ",") != fmt.Sprintf("%d", mixID) {
		t.Errorf("CJK MATCH mixed latin: got %v, want [%d]", got, mixID)
	}
	if got := names(t, db, "SELECT CAST(rowid AS TEXT) FROM message_cjk_fts WHERE message_cjk_fts MATCH ? ORDER BY rowid", `"カ タ カ ナ"`); strings.Join(got, ",") != fmt.Sprintf("%d", jaID) {
		t.Errorf("CJK MATCH japanese: got %v, want [%d]", got, jaID)
	}

	mustExec(t, db, "INSERT INTO message (canal_id, ref_message, recu_le, objet, corps_texte, statut) VALUES (?, 'raw-latin', '2026-12-28T12:00:00Z', 'Plain', 'English only text', 'nouveau')", cid)
	if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_dirty"); got != 0 {
		t.Errorf("non-CJK raw insert marked dirty: got %d", got)
	}
	mustExec(t, db, "INSERT INTO message (canal_id, ref_message, recu_le, objet, corps_texte, statut) VALUES (?, 'raw-cjk', '2026-12-28T12:05:00Z', '新合同', '请确认新合同条款', 'nouveau')", cid)
	rawID := queryInt(t, db, "SELECT id FROM message WHERE ref_message='raw-cjk'")
	if got := names(t, db, "SELECT CAST(message_id AS TEXT) FROM message_cjk_dirty ORDER BY message_id"); strings.Join(got, ",") != fmt.Sprintf("%d", rawID) {
		t.Errorf("CJK raw insert dirty ids: got %v, want [%d]", got, rawID)
	}
	mustExec(t, db, "UPDATE message SET corps_texte='更新后的项目进度' WHERE id=?", zhID)
	if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_fts WHERE rowid=?", zhID); got != 0 {
		t.Errorf("raw CJK update left stale FTS row: got %d", got)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_dirty WHERE message_id=?", zhID); got != 1 {
		t.Errorf("raw CJK update did not mark dirty: got %d", got)
	}
	mustExec(t, db, "UPDATE message SET objet='English now', corps_texte='No more CJK' WHERE id=?", zhID)
	if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_dirty WHERE message_id=?", zhID); got != 0 {
		t.Errorf("raw update removing CJK left dirty row: got %d", got)
	}
	mustExec(t, db, "DELETE FROM message WHERE id IN (?,?)", mixID, rawID)
	if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_fts WHERE rowid=?", mixID); got != 0 {
		t.Errorf("raw delete left FTS row: got %d", got)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_dirty WHERE message_id=?", rawID); got != 0 {
		t.Errorf("raw delete left dirty row: got %d", got)
	}
}

func TestMigration73TriggersQueueHalfWidthKatakanaAndIterationMark(t *testing.T) {
	db := databaseAt(t, 72)
	mustExec(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre) VALUES ('lark','chat_1a1','ch-73-ja','Canal 73 ja')")
	cid := queryInt(t, db, "SELECT MAX(id) FROM canal")
	migrateForTest(t, db)

	for _, text := range []string{"ｶﾀｶﾅ", "々"} {
		insert := "INSERT INTO message (canal_id, ref_message, recu_le, objet, corps_texte, statut) " +
			"VALUES (?, ?, '2026-12-28T12:00:00Z', 'Plain', ?, 'nouveau')"
		mustExec(t, db, insert, cid, "ai-"+text, text)
		inserted := queryInt(t, db, "SELECT id FROM message WHERE ref_message=?", "ai-"+text)
		if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_dirty WHERE message_id=?", inserted); got != 1 {
			t.Errorf("message_cjk_ai on %q: got %d dirty rows, want 1", text, got)
		}

		mustExec(t, db, insert, cid, "au-"+text, "English only")
		updated := queryInt(t, db, "SELECT id FROM message WHERE ref_message=?", "au-"+text)
		mustExec(t, db, "UPDATE message SET corps_texte=? WHERE id=?", text, updated)
		if got := queryInt(t, db, "SELECT count(*) FROM message_cjk_dirty WHERE message_id=?", updated); got != 1 {
			t.Errorf("message_cjk_au on %q: got %d dirty rows, want 1", text, got)
		}
	}
}
