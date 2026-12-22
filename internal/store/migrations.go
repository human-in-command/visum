// The numbered migrations above BaseSQL, in the order of assistant/noyau/schema.py, and the ones that only change the
// shape of the schema. Each one is idempotent and runs inside the transaction Migrate opens for it. A released
// migration is never edited: a change of schema is migration LatestVersion + 1, in its own migration_NN_<what>.go
// file that registers itself (migration_registry.go), added in both implementations.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// migrationEnv is what a migration may need besides its connection: the time it runs at (UTC, ISO 8601, as
// depot.maintenant writes it) and the link systems a connector of this installation answers to.
type migrationEnv struct {
	now         string
	linkSystems map[string]bool
}

// migration applies one step of the chain on the connection Migrate holds, inside its transaction.
type migration func(ctx context.Context, c *sql.Conn, env *migrationEnv) error

// migrationStep is one numbered migration of the chain.
type migrationStep struct {
	version int64
	apply   migration
}

// releasedSteps are the migrations released before the registry (migration_registry.go): never edited, in order.
// A migration added from now on lives in its own migration_NN_<what>.go file and registers itself from init.
var releasedSteps = []migrationStep{
	{24, execScript(sqlMigration24)},
	{25, migrate25RoutingTables},
	{26, migrate26LegacyCursors},
	{27, addColumn("proposition", "tone_check",
		"ALTER TABLE proposition ADD COLUMN tone_check TEXT CHECK (tone_check IS NULL OR json_valid(tone_check))")},
	{28, addColumn("message", "source_class",
		"ALTER TABLE message ADD COLUMN source_class TEXT "+
			"CHECK (source_class IS NULL OR source_class IN ('primary','other'))")},
	{29, addColumn("message", "meeting_response",
		"ALTER TABLE message ADD COLUMN meeting_response TEXT "+
			"CHECK (meeting_response IS NULL OR meeting_response IN ('accepted','declined','tentative','unknown'))")},
	{30, migrate30FollowRules},
	{31, migrate31LinkSystems},
	{32, migrate32EndKeywordRules},
	{33, migrate33ProjectColumn},
	{34, migrate34IdentityAccounts},
	{35, addColumn("message", "regle_suivi_id",
		"ALTER TABLE message ADD COLUMN regle_suivi_id INTEGER REFERENCES follow_rule(id)")},
	{36, createOnce("wake_pace", sqlWakePace)},
	{37, migrate37Rules},
	{38, createOnce("rule_shown", sqlRuleShown,
		"CREATE INDEX rule_shown_rule ON rule_shown (rule_id)",
		"CREATE INDEX rule_shown_proposition ON rule_shown (proposition_id)")},
	{39, migrate39SignalFamilyRule},
	{40, createOnce("embedding_passage", sqlEmbeddingPassage,
		"CREATE UNIQUE INDEX embedding_passage_u ON embedding_passage (objet_table, objet_id, modele, rang)",
		sqlEmbeddingObject)},
	{41, migrate41OrganiserCancellation},
	{42, createOnce("qualification_differee", sqlDeferredQualification,
		"CREATE INDEX qualification_differee_active ON qualification_differee (levee_le, envoi_id)",
		"CREATE INDEX qualification_differee_pers ON qualification_differee (personne_id, identifiant)")},
	{43, addColumn("message", "edited_at",
		"ALTER TABLE message ADD COLUMN edited_at TEXT")},
	{44, addColumn("personne", "scelle_le",
		"ALTER TABLE personne ADD COLUMN scelle_le TEXT")},
	{45, createOnce("client_key", sqlClientKey)},
	{46, createOnce("piece_fichier", sqlPieceFile,
		"CREATE INDEX piece_fichier_piece ON piece_fichier (piece_id)")},
	{47, addColumn("historique", "appelant",
		"ALTER TABLE historique ADD COLUMN appelant TEXT")},
	{48, createOnce("parole_usage", sqlApprovalUse)},
	{49, createOnce("collection_gap", sqlCollectionGap)},
}

// routingRenames are schema.RENOMMAGES_ROUTAGE: (table, prefix of the old column, generic name).
var routingRenames = [][3]string{
	{"depot_poste", "coche_", "coche_annuaire"},
	{"depot_poste", "nom_", "nom_annuaire"},
	{"depot_agent", "adresse_", "adresse"},
	{"depot_agent", "fil_", "fil"},
}

// execScript runs a SQL script, statement after statement.
func execScript(script string) migration {
	return func(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
		return execAll(ctx, c, script)
	}
}

// addColumn adds one column when the table does not hold it yet.
func addColumn(table, column, statement string) migration {
	return func(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
		cols, err := tableColumns(ctx, c, table)
		if err != nil {
			return err
		}
		if contains(cols, column) {
			return nil
		}
		return execAll(ctx, c, statement)
	}
}

// createOnce runs the statements when the table does not exist yet, and nothing when it does.
func createOnce(table string, statements ...string) migration {
	return func(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
		cols, err := tableColumns(ctx, c, table)
		if err != nil || len(cols) > 0 {
			return err
		}
		return execAll(ctx, c, statements...)
	}
}

// migrate25RoutingTables gives the routing columns of an older database their generic name, then creates the routing
// tables a database lacks.
func migrate25RoutingTables(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	for _, r := range routingRenames {
		if err := renameColumnLike(ctx, c, r[0], r[2], func(col string) bool {
			return strings.HasPrefix(col, r[1])
		}); err != nil {
			return err
		}
	}
	return execAll(ctx, c, sqlRouting)
}

// renameColumnLike renames to target the first column of table that matches, when the table exists and does not
// hold target yet.
func renameColumnLike(ctx context.Context, c *sql.Conn, table, target string, matches func(string) bool) error {
	cols, err := tableColumns(ctx, c, table)
	if err != nil || len(cols) == 0 || contains(cols, target) {
		return err
	}
	for _, col := range cols {
		if matches(col) && col != target {
			return execAll(ctx, c, fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s", table, col, target))
		}
	}
	return nil
}

// migrate33ProjectColumn renames the tracker-project column of sujet to projet_tracker, values kept.
func migrate33ProjectColumn(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	cols, err := tableColumns(ctx, c, "sujet")
	if err != nil {
		return err
	}
	if old := projectColumnToRename(cols); old != "" {
		return execAll(ctx, c, fmt.Sprintf(`ALTER TABLE sujet RENAME COLUMN "%s" TO projet_tracker`, old))
	}
	return nil
}

// tableSQL is the CREATE text SQLite keeps for a table.
func tableSQL(ctx context.Context, c *sql.Conn, table string) (string, error) {
	var text string
	err := c.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='"+table+"'").Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("table %s does not exist", table)
	}
	if err != nil {
		return "", fmt.Errorf("read the schema of %s: %w", table, err)
	}
	return text, nil
}

// remakeTable makes a table again from a new CREATE text, its rows kept: SQLite cannot change a CHECK. The indexes go
// with the old table and are made again.
func remakeTable(ctx context.Context, c *sql.Conn, table, newSQL string, indexes ...string) error {
	statements := append([]string{
		fmt.Sprintf("ALTER TABLE %s RENAME TO %s_avant", table, table),
		newSQL,
		fmt.Sprintf("INSERT INTO %s SELECT * FROM %s_avant", table, table),
		fmt.Sprintf("DROP TABLE %s_avant", table),
	}, indexes...)
	return execAll(ctx, c, statements...)
}

// migrate39SignalFamilyRule gives the learning signals a seventh family, rule.
func migrate39SignalFamilyRule(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	old, err := tableSQL(ctx, c, "signal_apprentissage")
	if err != nil || strings.Contains(old, "'rule'") {
		return err
	}
	return remakeTable(ctx, c, "signal_apprentissage", strings.ReplaceAll(old, "'mandat')", "'mandat','rule')"),
		"CREATE INDEX signal_apprentissage_etat ON signal_apprentissage (etat, jusqu_a)")
}

// migrate41OrganiserCancellation lets a meeting be called off by its organiser, a note of the agent only.
func migrate41OrganiserCancellation(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	old, err := tableSQL(ctx, c, "reunion_decision")
	if err != nil || strings.Contains(old, "'annulee_organisateur'") {
		return err
	}
	updated := strings.ReplaceAll(old, "'provisoire')", "'provisoire','annulee_organisateur')")
	updated = strings.ReplaceAll(updated, "CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL)",
		"CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL),\n"+
			"  CHECK (decision <> 'annulee_organisateur' OR source = 'assistant')")
	return remakeTable(ctx, c, "reunion_decision", updated,
		"CREATE INDEX reunion_decision_cle ON reunion_decision (cle, valide_au)",
		"CREATE INDEX reunion_decision_evt ON reunion_decision (evenement_id)")
}

// readOnlyTriggers refuses every write to a table kept for history.
func readOnlyTriggers(ctx context.Context, c *sql.Conn, table, reason string) error {
	for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
		if err := execAll(ctx, c, fmt.Sprintf("CREATE TRIGGER %s_lecture_seule_%s BEFORE %s ON %s BEGIN "+
			"SELECT RAISE(ABORT, '%s'); END", table, strings.ToLower(operation), operation, table, reason)); err != nil {
			return err
		}
	}
	return nil
}

// contains reports whether names holds name.
func contains(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}
