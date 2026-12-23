// Migrate brings a database to LatestVersion the way depot.migrer does in Python, on the one connection of the store:
// a database is recognised first (new, 0.3.2, on the chain, unknown or newer, the last two refused intact), then each
// missing migrations run together in one BEGIN IMMEDIATE transaction, foreign keys off around it and checked before
// its COMMIT, `PRAGMA user_version` moved in the same transaction. The bridge columns are then given their generic names
// and the default settings seeded.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MigrateOptions are the facts of the installation a migration needs and the store cannot know by itself.
type MigrateOptions struct {
	// ExtraConnectors are the names of the connectors the configuration registers beyond the shipped ones: a link
	// system with one of these names is documented, never renamed (migration 31).
	ExtraConnectors []string
	// Now is the clock of the migration; nil reads the system clock.
	Now func() time.Time
}

// shippedConnectors are the connectors shipped with Visum (registre.INTEGRES): their names are link systems.
var shippedConnectors = []string{"demo", "gmail", "imap", "m365"}

// defaultSettings are depot.REGLAGES_DEFAUT, in their order: seeded when missing, never overwritten.
var defaultSettings = [][2]string{
	{"auto_suspendu", "0"},
	{"phase", "adoption"},
	{"mode_collecte", "reel"},
	{"reveil_message_entrant", "1"},
}

// bridgeRenames are the historical columns of the notification and control bridge, given their generic names
// (depot._normaliser_colonnes_pont): (table, suffix of the old column, generic name).
var bridgeRenames = [][3]string{
	{"reveil", "_ok", "notify_ok"},
	{"reveil", "_retour", "notify_detail"},
	{"parole", "_fil", "canal_fil"},
	{"parole", "_msg", "canal_msg"},
	{"proposition", "_fil", "canal_fil"},
	{"proposition", "_msg", "canal_msg"},
}

// Migrate brings the database to LatestVersion with the shipped connectors and the system clock.
func Migrate(ctx context.Context, db *sql.DB) error {
	return MigrateWith(ctx, db, MigrateOptions{})
}

// MigrateWith brings the database to LatestVersion. The store is one connection wide, as the Python implementation
// is: the pool is set to one connection. The journal mode, the busy timeout and the foreign keys come from the DSN
// (FileDSN), so they hold on every connection the pool makes; foreign keys are turned back on here once the chain
// ran, for a database opened without that DSN (in memory). A database the chain does not know (ErrUnknownSchema) or a newer one (ErrNewerSchema) is
// refused, its schema and version untouched; when a migration fails, adds foreign key violations or is interrupted,
// the whole upgrade is rolled back and the database stays as it was.
func MigrateWith(ctx context.Context, db *sql.DB, opts MigrateOptions) (err error) {
	if cerr := checkChain(chain); cerr != nil {
		return fmt.Errorf("the migration chain is broken, nothing was run: %w", cerr)
	}
	db.SetMaxOpenConns(1)
	c, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("take the store connection: %w", err)
	}
	defer func() {
		if cerr := c.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("release the store connection: %w", cerr))
		}
	}()
	defer func() {
		if _, ferr := c.ExecContext(context.WithoutCancel(ctx), "PRAGMA foreign_keys=ON"); ferr != nil {
			err = errors.Join(err, fmt.Errorf("turn foreign keys back on: %w", ferr))
		}
	}()

	version, err := userVersion(ctx, c)
	if err != nil {
		return err
	}
	var tables []string
	if err := eachRow(ctx, c, "SELECT name FROM sqlite_master WHERE type='table'", func(scan scanFunc) error {
		var name string
		err := scan(&name)
		tables = append(tables, name)
		return err
	}); err != nil {
		return err
	}
	action, start := recognize(version, tables)
	switch action {
	case actionUnknown:
		return fmt.Errorf("%w (version %d)", ErrUnknownSchema, version)
	case actionNewer:
		return fmt.Errorf("%w (version %d, this Visum knows up to %d)", ErrNewerSchema, version, LatestVersion)
	case actionRenumber032, actionChain:
	}

	env := newMigrationEnv(opts)
	run := upgrade{renumber: action == actionRenumber032, start: start}
	if run.renumber {
		version = start // the same schema under a new number
	}
	for _, step := range append([]migrationStep{{BaseVersion, execScript(BaseSQL)}}, chain...) {
		if step.version > version {
			run.steps = append(run.steps, step)
		}
	}
	if run.renumber || len(run.steps) > 0 {
		err := run.apply(ctx, c, env, false)
		if errors.Is(err, errViolationsFound) {
			// rare: run it again, step by step, to tell the violations already there from those a migration adds
			err = run.apply(ctx, c, env, true)
		}
		if err != nil {
			return err
		}
	}
	for _, r := range bridgeRenames {
		if err := renameColumnLike(ctx, c, r[0], r[2], func(col string) bool {
			return strings.HasSuffix(col, r[1])
		}); err != nil {
			return err
		}
	}
	for _, s := range defaultSettings {
		if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO reglage (cle, valeur, maj_le) VALUES (?,?,?)",
			s[0], s[1], env.now); err != nil {
			return fmt.Errorf("seed the setting %s: %w", s[0], err)
		}
	}
	return nil
}

// newMigrationEnv fixes the time of the migration and the link systems the connectors answer to.
func newMigrationEnv(opts MigrateOptions) *migrationEnv {
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	env := &migrationEnv{now: now().UTC().Format("2006-01-02T15:04:05Z"), linkSystems: map[string]bool{}}
	for _, name := range append(append([]string(nil), shippedConnectors...), opts.ExtraConnectors...) {
		env.linkSystems[name] = true
	}
	return env
}

// upgrade is what one database is missing: its steps, and for a 0.3.2 one the number it first takes.
type upgrade struct {
	steps    []migrationStep
	renumber bool
	start    int64
}

// errViolationsFound stops a quick upgrade whose final check reports rows: only a careful one can tell whose they are.
var errViolationsFound = errors.New("foreign key violations found after the upgrade")

// apply runs every step in one transaction, so that a failure or an interruption leaves the database as it was.
// Foreign keys are turned off outside the transaction (a pragma without effect inside one), so a migration may make
// a parent table again without breaking its children. Quick, the whole base is checked once, before COMMIT, and any
// row reported stops it. Careful, it is checked before the steps and after each one, and only a step that adds
// violations is refused (the ones already there are not its business). Two processes upgrading together: one does
// it, the other waits on BEGIN IMMEDIATE, then finds the steps done.
func (u upgrade) apply(ctx context.Context, c *sql.Conn, env *migrationEnv, careful bool) (err error) {
	if err := execAll(ctx, c, "PRAGMA foreign_keys=OFF", "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("upgrade the database: %w", err)
	}
	committed := false
	defer func() {
		cleanup := context.WithoutCancel(ctx)
		if !committed {
			// SQLite has already rolled back after some failures, a full disk among them: nothing left to undo then
			if _, rerr := c.ExecContext(cleanup, "ROLLBACK"); rerr != nil && !noTransaction(rerr) {
				err = errors.Join(err, fmt.Errorf("roll the upgrade back: %w", rerr))
			}
		}
		if _, ferr := c.ExecContext(cleanup, "PRAGMA foreign_keys=ON"); ferr != nil {
			err = errors.Join(err, fmt.Errorf("turn foreign keys back on: %w", ferr))
		}
	}()
	current, err := userVersion(ctx, c)
	if err != nil {
		return err
	}
	if u.renumber && current == Version032 {
		if err := execAll(ctx, c, fmt.Sprintf("PRAGMA user_version=%d", u.start)); err != nil {
			return err
		}
		current = u.start
	}
	pending := []migrationStep{}
	for _, step := range u.steps {
		if step.version > current {
			pending = append(pending, step)
		}
	}
	if len(pending) > 0 {
		if err := applySteps(ctx, c, pending, env, careful); err != nil {
			return err
		}
	}
	if err := execAll(ctx, c, "COMMIT"); err != nil {
		return fmt.Errorf("upgrade the database: %w", err)
	}
	committed = true
	return nil
}

// applySteps runs the steps inside the open transaction, moving `PRAGMA user_version` with each.
func applySteps(ctx context.Context, c *sql.Conn, steps []migrationStep, env *migrationEnv, careful bool) error {
	at, done := watchMigration(len(steps))
	defer done()
	before := 0
	var err error
	if careful {
		if before, err = foreignKeyViolations(ctx, c); err != nil {
			return err
		}
	}
	for i, step := range steps {
		at(i + 1)
		if err := step.apply(ctx, c, env); err != nil {
			return fmt.Errorf("migration %d: %w", step.version, err)
		}
		if careful {
			after, err := foreignKeyViolations(ctx, c)
			if err != nil {
				return err
			}
			if after > before {
				return fmt.Errorf("migration %d: %w: %d more", step.version, ErrForeignKeyViolations, after-before)
			}
			before = after
		}
		if err := execAll(ctx, c, fmt.Sprintf("PRAGMA user_version=%d", step.version)); err != nil {
			return fmt.Errorf("migration %d: %w", step.version, err)
		}
	}
	if careful {
		return nil
	}
	at(len(steps) + 1)
	found, err := foreignKeyViolations(ctx, c)
	if err != nil {
		return err
	}
	if found > 0 {
		return errViolationsFound
	}
	return nil
}

// applyStep runs one migration as an upgrade of its own.
func applyStep(ctx context.Context, c *sql.Conn, step migrationStep, env *migrationEnv) error {
	return upgrade{steps: []migrationStep{step}}.apply(ctx, c, env, true)
}

// noTransaction reports SQLite's answer to a ROLLBACK when no transaction is open.
func noTransaction(err error) bool {
	return strings.Contains(err.Error(), "no transaction is active")
}

// userVersion reads `PRAGMA user_version`.
func userVersion(ctx context.Context, c *sql.Conn) (int64, error) {
	var version int64
	if err := c.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("read the schema version: %w", err)
	}
	return version, nil
}

// foreignKeyViolations counts the rows `PRAGMA foreign_key_check` reports.
func foreignKeyViolations(ctx context.Context, c *sql.Conn) (int, error) {
	n := 0
	err := eachRow(ctx, c, "PRAGMA foreign_key_check", func(scanFunc) error {
		n++
		return nil
	})
	return n, err
}

// scanFunc scans the current row into dest.
type scanFunc func(dest ...any) error

// eachRow runs a query and hands every row to fn, the rows closed before it returns.
func eachRow(ctx context.Context, c *sql.Conn, query string, fn func(scanFunc) error) (err error) {
	rows, err := c.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("query %q: %w", query, err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close %q: %w", query, cerr))
		}
	}()
	for rows.Next() {
		if err := fn(rows.Scan); err != nil {
			return fmt.Errorf("read %q: %w", query, err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read %q: %w", query, err)
	}
	return nil
}

// execAll runs the statements in order; a statement may be a script of several.
func execAll(ctx context.Context, c *sql.Conn, statements ...string) error {
	for _, s := range statements {
		if _, err := c.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("exec %q: %w", firstLine(s), err)
		}
	}
	return nil
}

// firstLine is the first non-blank line of a statement, to name it in an error.
func firstLine(statement string) string {
	for _, line := range strings.Split(statement, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// tableColumns returns the column names of a table, none when it does not exist.
func tableColumns(ctx context.Context, c *sql.Conn, table string) ([]string, error) {
	var cols []string
	err := eachRow(ctx, c, fmt.Sprintf("PRAGMA table_info(%s)", table), func(scan scanFunc) error {
		var cid, notNull, pk int64
		var name string
		var kind, dflt any
		err := scan(&cid, &name, &kind, &notNull, &dflt, &pk)
		cols = append(cols, name)
		return err
	})
	return cols, err
}
