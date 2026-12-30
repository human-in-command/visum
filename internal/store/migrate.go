// A newer or unknown database is refused intact. The missing migrations run together in one BEGIN IMMEDIATE
// transaction, foreign keys off and checked before COMMIT, `PRAGMA user_version` moved in that same transaction.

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

type MigrateOptions struct {
	// A link system named after a configured connector is documented, never renamed (migration 31).
	ExtraConnectors []string
	// nil reads the system clock.
	Now func() time.Time
}

// Their names are link systems, which migration 31 never renames.
var shippedConnectors = []string{"demo", "gmail", "imap", "m365"}

// Seeded when missing, never overwritten.
var defaultSettings = [][2]string{
	{"auto_suspendu", "0"},
	{"phase", "adoption"},
	{"mode_collecte", "reel"},
	{"reveil_message_entrant", "1"},
}

var bridgeRenames = [][3]string{
	{"reveil", "_ok", "notify_ok"},
	{"reveil", "_retour", "notify_detail"},
	{"parole", "_fil", "canal_fil"},
	{"parole", "_msg", "canal_msg"},
	{"proposition", "_fil", "canal_fil"},
	{"proposition", "_msg", "canal_msg"},
}

func Migrate(ctx context.Context, db *sql.DB) error {
	return MigrateWith(ctx, db, MigrateOptions{})
}

// A database the chain does not know, or a newer one, is refused untouched; a failed, violating or interrupted
// upgrade is rolled back whole. The pool is one connection wide, as in Python. Foreign keys are turned back on
// here for a database opened without FileDSN (in memory).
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
	return seedDefaultSettings(ctx, c, env.now)
}

func seedDefaultSettings(ctx context.Context, c *sql.Conn, now string) error {
	keys := make([]any, len(defaultSettings))
	for i, s := range defaultSettings {
		keys[i] = s[0]
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
	rows, err := rowMap(ctx, c, "SELECT cle FROM reglage WHERE cle IN ("+marks+")", keys...)
	if err != nil {
		return fmt.Errorf("read the seeded settings: %w", err)
	}
	present := map[string]bool{}
	for _, row := range rows {
		present[rowString(row, "cle")] = true
	}
	for _, s := range defaultSettings {
		if present[s[0]] {
			continue
		}
		if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO reglage (cle, valeur, maj_le) VALUES (?,?,?)",
			s[0], s[1], now); err != nil {
			return fmt.Errorf("seed the setting %s: %w", s[0], err)
		}
	}
	return nil
}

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

type upgrade struct {
	steps    []migrationStep
	renumber bool
	start    int64
}

// errViolationsFound stops a quick upgrade whose final check reports rows: only a careful one can tell whose they are.
var errViolationsFound = errors.New("foreign key violations found after the upgrade")

// Foreign keys go off outside the transaction (the pragma has no effect inside), so a parent table can be remade.
// Careful refuses only a step that adds violations, not the ones already there; quick refuses any.
// Of two processes upgrading together, one waits on BEGIN IMMEDIATE, then finds the steps done.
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

func applyStep(ctx context.Context, c *sql.Conn, step migrationStep, env *migrationEnv) error {
	return upgrade{steps: []migrationStep{step}}.apply(ctx, c, env, true)
}

func noTransaction(err error) bool {
	return strings.Contains(err.Error(), "no transaction is active")
}

func userVersion(ctx context.Context, c *sql.Conn) (int64, error) {
	var version int64
	if err := c.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("read the schema version: %w", err)
	}
	return version, nil
}

func foreignKeyViolations(ctx context.Context, c *sql.Conn) (int, error) {
	n := 0
	err := eachRow(ctx, c, "PRAGMA foreign_key_check", func(scanFunc) error {
		n++
		return nil
	})
	return n, err
}

type scanFunc func(dest ...any) error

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

func execAll(ctx context.Context, c *sql.Conn, statements ...string) error {
	for _, s := range statements {
		if _, err := c.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("exec %q: %w", firstLine(s), err)
		}
	}
	return nil
}

func firstLine(statement string) string {
	for _, line := range strings.Split(statement, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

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
