// The SQLite depot (ported from `assistant/noyau/depot.py`): SQL only, the one write path, feeding the
// `historique` journal. No business rule lives here (they live in the pure core). Every timestamp is a
// UTC ISO string. This file owns the database, the transactions and the settings; the versioned rows,
// the state journals and the cursors live in depot_ops.go.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

// IdentifierPattern is what a table or column name may be here: word characters only. Names arrive from
// the caller of a write, never from the outside world, and they are bound into the statement text the
// way the Python implementation binds them — this check keeps the door shut anyway.
var identifierPattern = regexp.MustCompile(`^\w+$`)

var (
	// ErrNotVersioned refuses a version write on a table outside versionedTables: only the sixteen
	// tables the schema versions may carry a version chain.
	ErrNotVersioned = errors.New("table is not versioned")
	// ErrRowNotFound refuses an update of a row that is not there (KeyError in the Python depot).
	ErrRowNotFound = errors.New("row not found")
	// ErrUnknownStateTable refuses a state journal outside the three the schema defines.
	ErrUnknownStateTable = errors.New("unknown state journal table")
	// ErrBadIdentifier refuses a table or column name that is not a plain word.
	ErrBadIdentifier = errors.New("table or column name is not a plain word")
)

// versionedTables is depot.TABLES_VERSIONNEES: the sixteen tables whose rows are versioned
// (valide_du / valide_au / remplace_id).
var versionedTables = map[string]bool{
	"identite": true, "fait_personne": true, "relation": true, "confiance": true,
	"groupe_membre": true, "personne_sujet": true, "note": true, "canal_garde": true,
	"regle_urgence": true, "follow_rule": true, "depot": true, "style_titulaire": true,
	"depot_poste": true, "depot_agent": true, "sujet_depot": true, "reunion_decision": true,
}

// VersionedTables lists the versioned tables, sorted, for tests and refusal messages.
func VersionedTables() []string {
	names := make([]string, 0, len(versionedTables))
	for name := range versionedTables {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// DB is the SQLite depot: one database, one connection wide, the migrations applied at open. It
// implements core.Store; the named operations are its concrete surface.
type DB struct {
	db   *sql.DB
	path string // the file holding the database, "" when it lives in memory
	now  func() time.Time
	// caller is what authenticated the call in protected mode (the tag of `core.AuditCaller`): every
	// journal line carries it in historique.appelant; empty stays NULL.
	caller string
	// originSpace is the space the elements this call writes are put in (element_origine_writes.go), 0 for none.
	originSpace int64
	wroteCommon bool // the call wrote a value every agent reads (#930)
	// keyCaller is the client key that authenticated the call (creator_key.go); keyTr words its refusals.
	keyCaller core.KeyCaller
	keyTr     *core.Translator
	// claimant is who the call is for a claim (consumption_claim.go).
	claimant claimant
	// reach is the resolved reach of the key that authenticated the call (#721): nil reads everything; set, every
	// taking of the connection cuts it to the reach first (reach_views.go).
	reach *core.Reach
	// reachMemory cuts the styles to the reach too, for the commands over that memory (reach_memory.go).
	reachMemory bool
	// callClaims are the approvals this call claimed for its write (#742, #794).
	callClaims   map[int64]bool
	reachWriting bool
	// wakeupView is whose wake-ups the call reads (wakeup_view.go), the main path by default.
	wakeupView WakeupView
	// unseenHolders are the holders, out of reach, of the addresses this call was given: their rules still hold.
	unseenHolders []int64
}

// SetCaller names what authenticated the calls this depot will journal (client key, socket peer): it
// lands in historique.appelant, never in historique.par, which stays the strict --as actor.
func (d *DB) SetCaller(caller string) { d.caller = caller }

// ensure the depot answers the store port of the pure core.
var _ core.Store = (*DB)(nil)

// clock returns the time source of the depot, the system clock unless the caller fixed it.
func (d *DB) clock() func() time.Time {
	if d.now != nil {
		return d.now
	}
	return time.Now
}

// nowISO is the current UTC time as the depot writes it (depot.maintenant).
func (d *DB) nowISO() string {
	return d.clock()().UTC().Format("2006-01-02T15:04:05Z")
}

// Open opens the database at path (created with owner-only permissions when missing, its folder 0700)
// and brings it to the latest migration (depot.ouvrir). The caller closes it with Close. An empty path
// opens an in-memory database, for tests.
func OpenDepot(ctx context.Context, path string) (*DB, error) {
	return openDepotBusy(ctx, path, defaultBusyMs)
}

// OpenDepotBusy is OpenDepot with a busy timeout of busyMs milliseconds on every statement: a check that must
// answer in seconds (`health --notify`) fails on a locked database instead of waiting the 30 s of the store.
func OpenDepotBusy(ctx context.Context, path string, busyMs int) (*DB, error) {
	return openDepotBusy(ctx, path, busyMs)
}

func openDepotBusy(ctx context.Context, path string, busyMs int) (*DB, error) {
	if path == "" || path == ":memory:" {
		db, err := OpenMemory()
		if err != nil {
			return nil, err
		}
		if err := Migrate(ctx, db); err != nil {
			_ = db.Close()
			return nil, err
		}
		return &DB{db: db}, nil
	}
	if err := refuseInstalled(ctx, path, busyMs); err != nil {
		return nil, err
	}
	if err := ensureDepotFolder(filepath.Dir(path)); err != nil {
		return nil, err
	}
	fresh := false
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		fresh = true
		file, cerr := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
		if cerr != nil {
			return nil, fmt.Errorf("create the database: %w", cerr)
		}
		_ = file.Close()
	}
	if fresh {
		if _, err := platform.Protect(path); err != nil {
			return nil, fmt.Errorf("protect the database: %w", err)
		}
	}
	db, err := Open(FileDSNBusy(path, busyMs))
	if err != nil {
		return nil, err
	}
	if err := Migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &DB{db: db, path: path}, nil
}

// ensureDepotFolder creates the folder of a database when it is missing, for the owner only. "" and "." need nothing.
func ensureDepotFolder(dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	missing := false
	if _, serr := os.Stat(dir); errors.Is(serr, os.ErrNotExist) {
		missing = true
	} else if serr != nil {
		return fmt.Errorf("read the database folder: %w", serr)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the database folder: %w", err)
	}
	// a folder that was already there keeps its rights: the depot tightens only what it made
	// (the Python depot only creates the folder of a missing database, and chmods the file)
	if missing {
		if _, err := platform.Protect(dir); err != nil {
			return fmt.Errorf("protect the database folder: %w", err)
		}
	}
	return nil
}

// Close releases the database.
func (d *DB) Close() error { return d.db.Close() }

// Path is the file holding the database, "" when it lives in memory.
func (d *DB) Path() string { return d.path }

// tx runs fn on the one connection inside BEGIN IMMEDIATE / COMMIT, rolling back when fn fails
// (depot.Transaction). The conn handed to fn is valid for the duration of the call only.
func (d *DB) tx(ctx context.Context, fn func(*sql.Conn) error) (err error) {
	d.db.SetMaxOpenConns(1)
	c, err := d.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("take the store connection: %w", err)
	}
	defer func() {
		if cerr := c.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("release the store connection: %w", cerr))
		}
	}()
	if err := d.ensureReachOnConn(ctx, c); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin a write transaction: %w", err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		cleanup := context.WithoutCancel(ctx)
		if _, rerr := c.ExecContext(cleanup, "ROLLBACK"); rerr != nil {
			err = errors.Join(err, fmt.Errorf("roll back: %w", rerr))
		}
	}()
	if err := fn(c); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	committed = true
	return nil
}

// readConn hands the one connection to a read-only query set: no transaction, nothing written.
func (d *DB) readConn(ctx context.Context, fn func(*sql.Conn) error) (err error) {
	d.db.SetMaxOpenConns(1)
	c, err := d.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("take the store connection: %w", err)
	}
	defer func() {
		if cerr := c.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("release the store connection: %w", cerr))
		}
	}()
	if err := d.ensureReachOnConn(ctx, c); err != nil {
		return err
	}
	return fn(c)
}

// Tx runs fn against the store the way the pure core reads its port: on error the work is rolled back,
// otherwise it is committed. The StoreOps handed to fn lives for the duration of the call only.
func (d *DB) Tx(ctx context.Context, fn func(core.StoreOps) error) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return fn(&connOps{conn: c})
	})
}

// TxConn runs fn on one transaction connection: on error the work is rolled back, otherwise committed.
// The connection handed to fn lives for the duration of the call only.
func (d *DB) TxConn(ctx context.Context, fn func(*sql.Conn) error) error {
	return d.tx(ctx, fn)
}

// connOps is the smallest statement port over the transaction connection.
type connOps struct {
	conn *sql.Conn
}

// ensure the statement port answers over the transaction connection.
var _ core.StoreOps = (*connOps)(nil)

// Exec runs one statement and answers the number of rows it touched.
func (o *connOps) Exec(ctx context.Context, query string, args ...any) (int64, error) {
	res, err := o.conn.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", firstLine(query), err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("%s: count the rows: %w", firstLine(query), err)
	}
	return n, nil
}

// QueryInt64 reads one integer scalar.
func (o *connOps) QueryInt64(ctx context.Context, query string, args ...any) (int64, error) {
	var n int64
	if err := o.conn.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("%s: %w", firstLine(query), err)
	}
	return n, nil
}

// QueryString reads one text scalar.
func (o *connOps) QueryString(ctx context.Context, query string, args ...any) (string, error) {
	var s string
	if err := o.conn.QueryRowContext(ctx, query, args...).Scan(&s); err != nil {
		return "", fmt.Errorf("%s: %w", firstLine(query), err)
	}
	return s, nil
}

// checkIdentifier refuses a table or column name that is not a plain word.
func checkIdentifier(name string) error {
	if !identifierPattern.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrBadIdentifier, name)
	}
	return nil
}

// valueText renders a stored or written value the way the history journal stores it: nothing for a
// NULL, the string of the value otherwise (str() in the Python depot).
func valueText(v any) string {
	if v == nil {
		return ""
	}
	switch value := v.(type) {
	case string:
		return value
	case []byte:
		return string(value)
	default:
		return fmt.Sprintf("%v", value)
	}
}

// nullInt64 binds id, or NULL when it is 0: the depot writes a missing reference as NULL.
func nullInt64(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// sameValue says whether a stored value and a written value are the same one: a NULL and an empty
// text are different things, the way str(None) and str("") differ in the Python depot.
func sameValue(a, b any) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return valueText(a) == valueText(b)
}

// asInt64 reads an integer the database answered, refusing anything else: a column expected to hold
// an id holds one, and a surprise is an error, never a crash.
func asInt64(v any) (int64, error) {
	n, ok := v.(int64)
	if !ok {
		return 0, fmt.Errorf("expected an integer, got %T", v)
	}
	return n, nil
}

// nullString binds s, or NULL when it is empty: an absent reason, label or previous value is a NULL,
// never an empty text.
func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Field is one column and its value, of an insert or an update: the names stay in their given order.
type Field struct {
	Name  string
	Value any
}

// fields builds the ordered column list and bound values of a write, refusing a name that is not a
// plain word.
func fields(values []Field) ([]string, []any, error) {
	names := make([]string, 0, len(values))
	args := make([]any, 0, len(values))
	for _, f := range values {
		if err := checkIdentifier(f.Name); err != nil {
			return nil, nil, err
		}
		names = append(names, f.Name)
		args = append(args, f.Value)
	}
	return names, args, nil
}

// placeHolders is "?,?,..." for n bound values.
func placeHolders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// rowMap reads whole rows of a query as maps keyed by column name, the way a Python sqlite3.Row turns
// into a dict. Read-only: it is called on reads only.
func rowMap(ctx context.Context, c *sql.Conn, query string, args ...any) (out []map[string]any, err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", firstLine(query), err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close %q: %w", firstLine(query), cerr))
		}
	}()
	cols, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", firstLine(query), err)
	}
	for rows.Next() {
		dest := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range dest {
			ptrs[i] = &dest[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, fmt.Errorf("read %q: %w", firstLine(query), err)
		}
		m := make(map[string]any, len(cols))
		for i, col := range cols {
			m[col] = dest[i]
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read %q: %w", firstLine(query), err)
	}
	return out, err
}

// Setting reads one value of the reglage table, false when it is not there (depot.reglage).
func (d *DB) Setting(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx, "SELECT valeur FROM reglage WHERE cle=?", key).Scan(&value)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read the setting %s: %w", key, err)
	}
	return value, true, nil
}

// SettingRows answers every row of the reglage table whose key starts with prefix, as a map
// (the rows `services_reglages.poses` reads for the setting prefix).
func (d *DB) SettingRows(ctx context.Context, prefix string) (out map[string]string, err error) {
	out = map[string]string{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c,
			"SELECT cle, valeur FROM reglage WHERE substr(cle, 1, ?)=?", len(prefix), prefix)
		if qerr != nil {
			return qerr
		}
		for _, entry := range rows {
			key, failure := rowText(entry["cle"])
			if failure != nil {
				return failure
			}
			value, failure := rowText(entry["valeur"])
			if failure != nil {
				return failure
			}
			out[key] = value
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the settings with prefix %s: %w", prefix, err)
	}
	return out, nil
}

// rowText reads a stored text value, refusing anything else.
func rowText(v any) (string, error) {
	switch value := v.(type) {
	case string:
		return value, nil
	case []byte:
		return string(value), nil
	case nil:
		return "", fmt.Errorf("read a setting row: a NULL is not a text")
	default:
		return "", fmt.Errorf("read a setting row: expected text, got %T", v)
	}
}

// SetSetting writes one setting and leaves the previous value in the history journal
// (depot.poser_reglage). An empty paroleID writes NULL.
func (d *DB) SetSetting(ctx context.Context, key, value, by string, paroleID int64) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return d.setSettingOnConn(ctx, c, key, value, by, paroleID)
	})
}

func (d *DB) setSettingOnConn(ctx context.Context, c *sql.Conn, key, value, by string, paroleID int64) error {
	before, err := settingOnConn(ctx, c, key)
	if err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx,
		"INSERT INTO reglage (cle, valeur, maj_le, parole_id) VALUES (?,?,?,?) "+
			"ON CONFLICT(cle) DO UPDATE SET valeur=excluded.valeur, maj_le=excluded.maj_le, "+
			"parole_id=excluded.parole_id",
		key, value, d.nowISO(), nullInt64(paroleID)); err != nil {
		return fmt.Errorf("write the setting %s: %w", key, err)
	}
	return d.historizeOnConn(ctx, c, "reglage", 0, key, before, value, by, paroleID)
}

// DeleteSetting drops one setting, reporting whether it was there, and leaves the previous value in
// the history journal (depot.retirer_reglage).
func (d *DB) DeleteSetting(ctx context.Context, key, by string) (bool, error) {
	return d.DeleteSettingWithApproval(ctx, key, by, 0)
}

// DeleteSettingWithApproval drops one setting with an optional approval reference recorded in the
// history journal.
func (d *DB) DeleteSettingWithApproval(ctx context.Context, key, by string, paroleID int64) (bool, error) {
	removed := false
	err := d.tx(ctx, func(c *sql.Conn) error {
		before, err := settingOnConn(ctx, c, key)
		if err != nil {
			return err
		}
		if before == nil {
			return nil
		}
		if _, err := c.ExecContext(ctx, "DELETE FROM reglage WHERE cle=?", key); err != nil {
			return fmt.Errorf("drop the setting %s: %w", key, err)
		}
		removed = true
		return d.historizeOnConn(ctx, c, "reglage", 0, key, before, nil, by, paroleID)
	})
	return removed, err
}

// settingOnConn reads one setting value on an open connection, nil when it is not there.
func settingOnConn(ctx context.Context, c *sql.Conn, key string) (any, error) {
	var value any
	err := c.QueryRowContext(ctx, "SELECT valeur FROM reglage WHERE cle=?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the setting %s: %w", key, err)
	}
	return value, nil
}
