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
	"sort"
	"strings"
	"testing"
	"time"
)

// baseFingerprint is the SHA-256 of the schema Visum 0.3.2 shipped (tests/test_schema.py, EMPREINTE_0_3_2): BaseSQL
// must stay that text, byte for byte.
const baseFingerprint = "963068f56fc339d095c39dfcf25ebe2676e2e89a7aafaa170ac0ca8506a13d20"

// The shape after LatestVersion (tests/test_schema.py: INDEX, VIEW, TRIGGER; 70 tables).
var (
	wantIndexes = []string{
		"agenda_lien_inv", "agenda_lien_u", "alias_norm", "canal_compte", "canal_espace", "canal_membre_c",
		"compte_espace", "confiance_pers", "depot_agent_depot", "depot_poste_depot", "embedding_modele",
		"embedding_passage_u", "embedding_u", "envoi_agenda_en_cours", "envoi_agenda_evt", "envoi_mail_cle",
		"envoi_mail_en_cours", "envoi_reel_unique", "envoi_ref", "evenement_canal", "evenement_espace", "fait_pers",
		"follow_rule_actives", "fusion_personne_absorbe", "historique_l", "identite_val", "lien_objet", "lien_valeur",
		"message_canal", "message_conv", "message_destinataire_m", "message_destinataire_p", "message_destinataire_u",
		"message_emetteur_i", "message_reaction_m", "message_reporte", "message_statut_i", "message_statut_m",
		"note_objet", "piece_fichier_piece", "preflight_envoi", "preflight_etat", "qualification_differee_active",
		"qualification_differee_pers", "reunion_decision_cle", "reunion_decision_evt", "rule_origine",
		"rule_shown_proposition", "rule_shown_rule", "rule_target_rule", "signal_apprentissage_etat",
		"style_titulaire_en_cours", "style_titulaire_perimetre", "style_titulaire_personne", "sujet_depot_depot",
		"sujet_depot_sujet",
	}
	wantViews    = []string{"v_a_reevaluer", "v_candidats", "v_derniere_interaction", "v_index", "v_matrice", "v_registre"}
	wantTriggers = []string{
		"decision_lecture_seule_delete", "decision_lecture_seule_insert", "decision_lecture_seule_update",
		"lecon_lecture_seule_delete", "lecon_lecture_seule_insert", "lecon_lecture_seule_update",
		"message_ai", "message_au", "regle_urgence_lecture_seule_delete", "regle_urgence_lecture_seule_insert",
		"regle_urgence_lecture_seule_update",
	}
	// tablesAddedAfter032 are tests/test_schema.py's TABLES_AJOUTEES_APRES_0_3_2.
	tablesAddedAfter032 = []string{"secret", "depot_poste", "depot_agent", "sujet_depot", "follow_rule",
		"personne_distincte", "rule", "rule_shown", "embedding_objet", "embedding_passage", "rule_target", "wake_pace",
		"qualification_differee", "client_key", "piece_fichier"}
)

// fixedNow is the clock of the migrations under test.
func fixedNow() time.Time { return time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC) }

// migrateForTest migrates with the fixed clock and fails the test on an error.
func migrateForTest(t *testing.T, db *sql.DB) {
	t.Helper()
	if err := MigrateWith(context.Background(), db, MigrateOptions{Now: fixedNow}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
}

// names lists the first column of a query, in its order.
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

// masterDump is sqlite_master as the parity reference writes it: the text of the FTS5 shadow tables is left out, as it
// belongs to the SQLite version, not to the migrations.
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
		if strings.HasPrefix(name, "message_fts_") {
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

// cell writes one value the way the parity reference does; a time the migration wrote (not of the fixture) is <now>.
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

// rowsDump writes every row of every table but the full-text index, by table name then rowid.
func rowsDump(t *testing.T, db *sql.DB) string {
	t.Helper()
	tables := names(t, db, "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")
	var b strings.Builder
	for _, table := range tables {
		if strings.HasPrefix(table, "sqlite_") || strings.HasPrefix(table, "message_fts") {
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

// assertGolden compares got with a reference of testdata, naming the first line that differs.
func assertGolden(t *testing.T, name, got string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read the reference %s: %v", name, err)
	}
	want := strings.ReplaceAll(string(data), "\r\n", "\n")
	if got == want {
		return
	}
	gotLines, wantLines := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(gotLines) || i < len(wantLines); i++ {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			t.Fatalf("%s differs at line %d:\n got: %q\nwant: %q", name, i+1, g, w)
		}
	}
}

// load032 is a database as Visum 0.3.2 left it: its schema, user_version 1, and the rows of the fixture.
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

// sortedCopy returns a sorted copy of names.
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

// assertShape checks the counts and names of the schema after LatestVersion.
func assertShape(t *testing.T, db *sql.DB) {
	t.Helper()
	if got := queryInt(t, db, "PRAGMA user_version"); got != LatestVersion {
		t.Errorf("user_version: got %d, want %d", got, LatestVersion)
	}
	if got := queryInt(t, db, "SELECT count(*) FROM sqlite_master WHERE type='table'"); got != 74 {
		t.Errorf("rows of type table in sqlite_master: got %d, want 74", got)
	}
	shadows := names(t, db, "SELECT name FROM sqlite_master WHERE type='table' AND name LIKE 'message_fts_%' "+
		"ORDER BY name")
	assertNames(t, "FTS5 shadow tables", shadows,
		[]string{"message_fts_config", "message_fts_data", "message_fts_docsize", "message_fts_idx"})
	if got := queryInt(t, db, "SELECT count(*) FROM sqlite_master WHERE type='table' "+
		"AND name NOT LIKE 'sqlite\\_%' ESCAPE '\\' AND name NOT LIKE 'message\\_fts\\_%' ESCAPE '\\'"); got != 70 {
		t.Errorf("tables: got %d, want 70", got)
	}
	assertNames(t, "indexes", names(t, db, "SELECT name FROM sqlite_master WHERE type='index' "+
		"AND name NOT LIKE 'sqlite\\_%' ESCAPE '\\' ORDER BY name"), wantIndexes)
	assertNames(t, "views", names(t, db, "SELECT name FROM sqlite_master WHERE type='view' ORDER BY name"), wantViews)
	assertNames(t, "triggers", names(t, db, "SELECT name FROM sqlite_master WHERE type='trigger' ORDER BY name"),
		wantTriggers)
	if len(wantIndexes) != 56 || len(wantViews) != 6 || len(wantTriggers) != 11 {
		t.Errorf("expected shape: %d indexes, %d views, %d triggers; want 56, 6, 11", len(wantIndexes),
			len(wantViews), len(wantTriggers))
	}
	assertGolden(t, "sqlite_master_v47.golden", masterDump(t, db))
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
	if BaseVersion != 23 || Version032 != 1 || LatestVersion != 47 {
		t.Errorf("versions: base %d, 0.3.2 %d, latest %d; want 23, 1, 47", BaseVersion, Version032, LatestVersion)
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
		{47, all, actionChain, 47},
		{47, nil, actionChain, 47},
		{48, all, actionNewer, 48},
		{48, nil, actionNewer, 48},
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

func TestMigratePopulated032Database(t *testing.T) {
	db := openMemoryDB(t)
	load032(t, db)
	migrateForTest(t, db)
	assertShape(t, db)
	assertGolden(t, "v0_3_2_migrated.golden", rowsDump(t, db))

	// the full-text index came along: FTS5 and bm25 answer on the migrated database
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
	// the read-only triggers hold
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

	// 42 replayed on a database that lost its deferred qualifications makes them again, then does nothing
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

	// 33 renames an older tracker-project column, values kept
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
	// an older database already holds the routing tables, its columns named after the directory tool it used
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

func TestMigrateSetsWALOnAFile(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "visum.db"))
	if err != nil {
		t.Fatalf("open a file store: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close the file store: %v", err)
		}
	})
	migrateForTest(t, db)
	if got := names(t, db, "PRAGMA journal_mode"); strings.Join(got, ",") != "wal" {
		t.Errorf("journal mode: got %v, want [wal]", got)
	}
	if got := queryInt(t, db, "PRAGMA busy_timeout"); got != 30000 {
		t.Errorf("busy timeout: got %d, want 30000", got)
	}
	if got := db.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("open connections allowed: got %d, want 1", got)
	}
	assertShape(t, db)
}

// assertRefusedIntact migrates and expects the refusal, the schema and the version untouched.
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

// databaseAt is a new database brought to version only, through the steps of the chain.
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
	// an urgency rule on a person who does not exist: migration 30 would copy the violation into follow_rule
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
	// a status of a message that does not exist: no migration touches it, it is not theirs to refuse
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

func TestMigration45CreatesClientKeyTable(t *testing.T) {
	db := databaseAt(t, 44)
	migrateForTest(t, db)
	if got := queryInt(t, db, "PRAGMA user_version"); got != LatestVersion {
		t.Errorf("user_version after migration 45: got %d, want %d", got, LatestVersion)
	}
	// pragma_table_info walks the columns in the order of the DDL
	if got := strings.Join(names(t, db, "SELECT name FROM pragma_table_info('client_key') ORDER BY cid"), ","); got !=
		"id,label,key_hash,prefix,created_at,revoked_at" {
		t.Errorf("columns of client_key: got %s, want id,label,key_hash,prefix,created_at,revoked_at", got)
	}
	mustExec(t, db, "INSERT INTO client_key (label, key_hash, prefix, created_at) "+
		"VALUES ('agent', 'a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2', 'abcd1234', "+
		"'2026-12-14T09:00:00Z')")
	if _, err := db.Exec("INSERT INTO client_key (label, key_hash, prefix, created_at) " +
		"VALUES ('again', 'a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2', 'wxyz9876', " +
		"'2026-12-14T09:00:00Z')"); err == nil {
		t.Error("a second key with the same hash was accepted")
	}
	if got := queryInt(t, db, "SELECT count(*) FROM client_key WHERE revoked_at IS NULL"); got != 1 {
		t.Errorf("active keys: got %d, want 1", got)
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
	// The journal takes the caller beside the strict actor: NULL when nothing authenticated the call.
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
