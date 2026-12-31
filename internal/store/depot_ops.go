// Each named operation runs in its own BEGIN IMMEDIATE transaction: a failure leaves nothing behind.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

func (d *DB) historizeOnConn(ctx context.Context, c *sql.Conn, table string, lineID int64,
	field string, before, after any, by string, paroleID int64) error {
	if by == "" {
		by = "code"
	}
	_, err := c.ExecContext(ctx,
		"INSERT INTO historique (table_nom, ligne_id, champ, avant, apres, par, parole_id, le, appelant) "+
			"VALUES (?,?,?,?,?,?,?,?,?)",
		table, lineID, field, textOrNull(before), textOrNull(after), by, nullInt64(paroleID), d.nowISO(),
		nullString(d.caller))
	if err != nil {
		return fmt.Errorf("journal the %s.%s change: %w", table, field, err)
	}
	return nil
}

func textOrNull(v any) any {
	if v == nil {
		return nil
	}
	return valueText(v)
}

func (d *DB) Insert(ctx context.Context, table string, by string, paroleID int64, trace bool,
	values ...Field) (int64, error) {
	var id int64
	err := d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		var err error
		id, err = d.insertOnConn(ctx, c, table, by, paroleID, trace, values...)
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (d *DB) insertOnConn(ctx context.Context, c *sql.Conn, table, by string, paroleID int64, trace bool,
	values ...Field) (int64, error) {
	if err := checkIdentifier(table); err != nil {
		return 0, err
	}
	if len(values) == 0 {
		return 0, fmt.Errorf("insert into %s: nothing to write", table)
	}
	values = withCreatorKey(table, d.keyCaller.ID, values)
	names, args, err := fields(values)
	if err != nil {
		return 0, err
	}
	target, err := d.reachInsertTargetOnConn(ctx, c, table, values)
	if err != nil {
		return 0, err
	}
	if _, err := c.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		target, strings.Join(names, ","), placeHolders(len(names))), args...); err != nil {
		return 0, fmt.Errorf("insert into %s: %w", table, err)
	}
	var id int64
	if err := c.QueryRowContext(ctx, "SELECT last_insert_rowid()").Scan(&id); err != nil {
		return 0, fmt.Errorf("read the id of the inserted %s row: %w", table, err)
	}
	if table == "canal" {
		if err := d.reachAdmitConversationOnConn(ctx, c, id); err != nil {
			return 0, err
		}
	}
	if table == "message" {
		if err := syncInsertedMessageCJKOnConn(ctx, c, id, values); err != nil {
			return 0, err
		}
	}
	if trace {
		for _, f := range values {
			if err := d.historizeOnConn(ctx, c, table, id, f.Name, nil, f.Value, by, paroleID); err != nil {
				return 0, err
			}
		}
	}
	return id, nil
}

func (d *DB) Update(ctx context.Context, table string, lineID int64, by string, paroleID int64,
	changes ...Field) ([]string, error) {
	var changed []string
	err := d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		var err error
		changed, err = d.updateOnConn(ctx, c, table, lineID, by, paroleID, changes...)
		return err
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

func (d *DB) updateOnConn(ctx context.Context, c *sql.Conn, table string, lineID int64, by string, paroleID int64,
	changes ...Field) ([]string, error) {
	if err := checkIdentifier(table); err != nil {
		return nil, err
	}
	source := table
	if table == "canal" {
		source = d.storedChannels()
	}
	before, err := oneRow(ctx, c, fmt.Sprintf("SELECT * FROM %s WHERE id=?", source), lineID)
	if err != nil {
		return nil, err
	}
	if before == nil {
		return nil, fmt.Errorf("%w: %s #%d", ErrRowNotFound, table, lineID)
	}
	changed := []string{}
	changedFields := []Field{}
	for _, f := range changes {
		if err := checkIdentifier(f.Name); err != nil {
			return nil, err
		}
		if !sameValue(before[f.Name], f.Value) {
			changed = append(changed, f.Name)
			changedFields = append(changedFields, f)
		}
	}
	if len(changed) == 0 {
		return changed, nil
	}
	sets := make([]string, 0, len(changedFields))
	args := make([]any, 0, len(changedFields)+1)
	for _, f := range changedFields {
		sets = append(sets, f.Name+"=?")
		args = append(args, f.Value)
	}
	args = append(args, lineID)
	if _, err := c.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET %s WHERE id=?",
		d.writeTarget(table), strings.Join(sets, ",")), args...); err != nil {
		return nil, fmt.Errorf("update %s #%d: %w", table, lineID, err)
	}
	if table == "message" {
		if err := syncUpdatedMessageCJKOnConn(ctx, c, lineID, before, changedFields); err != nil {
			return nil, err
		}
	}
	for _, f := range changedFields {
		if err := d.historizeOnConn(ctx, c, table, lineID, f.Name,
			before[f.Name], f.Value, by, paroleID); err != nil {
			return nil, err
		}
	}
	return changed, nil
}

// An unchanged version returns the current id with created false. An empty at means now.
func (d *DB) Version(ctx context.Context, table string, key []Field, values []Field, at, by string,
	paroleID int64) (int64, bool, error) {
	if err := d.checkVersioned(table); err != nil {
		return 0, false, err
	}
	var id int64
	var created bool
	err := d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		var err error
		id, created, err = d.versionOnConn(ctx, c, table, key, values, at, by, paroleID)
		return err
	})
	if err != nil {
		return 0, false, err
	}
	return id, created, nil
}

func (d *DB) checkVersioned(table string) error {
	if !versionedTables[table] {
		return fmt.Errorf("%w: %s (versioned: %s)", ErrNotVersioned, table,
			strings.Join(VersionedTables(), ", "))
	}
	return nil
}

func (d *DB) versionOnConn(ctx context.Context, c *sql.Conn, table string, key []Field, values []Field, at, by string,
	paroleID int64) (int64, bool, error) {
	if err := d.checkVersioned(table); err != nil {
		return 0, false, err
	}
	if at == "" {
		at = d.nowISO()
	}
	if len(key) == 0 {
		return 0, false, fmt.Errorf("version %s: an empty key names nothing", table)
	}
	where, args, err := versionKeyWhere(key)
	if err != nil {
		return 0, false, err
	}
	current, err := oneRow(ctx, c, fmt.Sprintf(
		"SELECT * FROM %s WHERE %s AND valide_au IS NULL ORDER BY id DESC LIMIT 1",
		d.elementSource(table), strings.Join(where, " AND ")), args...)
	if err != nil {
		return 0, false, err
	}
	// Refused before the values are compared: "already written" would say what is written.
	if err := d.refuseHiddenVersionOnConn(ctx, c, table, current); err != nil {
		return 0, false, err
	}
	if current != nil && versionUnchanged(current, values) {
		currentID, err := asInt64(current["id"])
		if err != nil {
			return 0, false, err
		}
		return currentID, false, d.markOriginOnConn(ctx, c, table, currentID)
	}
	replaces, err := d.closeCurrentVersionOnConn(ctx, c, table, current, at)
	if err != nil {
		return 0, false, err
	}
	id, created, err := d.insertVersionOnConn(ctx, c, table, key, values, at, by, paroleID, current, replaces)
	if err != nil {
		return 0, false, err
	}
	if err := d.keepPlacementOnConn(ctx, c, table, replaces, id); err != nil {
		return 0, false, err
	}
	return id, created, d.markOriginOnConn(ctx, c, table, id)
}

func (d *DB) closeCurrentVersionOnConn(ctx context.Context, c *sql.Conn, table string,
	current map[string]any, at string) (any, error) {
	if current == nil {
		return nil, nil
	}
	if _, err := c.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET valide_au=? WHERE id=?", d.writeTarget(table)),
		at, current["id"]); err != nil {
		return nil, fmt.Errorf("close the current %s version: %w", table, err)
	}
	return current["id"], nil
}

func (d *DB) insertVersionOnConn(ctx context.Context, c *sql.Conn, table string, key, values []Field,
	at, by string, paroleID int64, current map[string]any, replaces any) (int64, bool, error) {
	all := append([]Field{}, key...)
	all = append(all, values...)
	all = append(all,
		Field{Name: "valide_du", Value: at},
		Field{Name: "remplace_id", Value: replaces},
	)
	names, insertArgs, err := fields(all)
	if err != nil {
		return 0, false, err
	}
	if paroleID != 0 {
		names, insertArgs, err = versionParoleColumn(ctx, c, table, names, insertArgs, paroleID)
		if err != nil {
			return 0, false, err
		}
	}
	target, err := d.reachInsertTargetOnConn(ctx, c, table, key)
	if err != nil {
		return 0, false, err
	}
	var id int64
	if _, err := c.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		target, strings.Join(names, ","), placeHolders(len(names))), insertArgs...); err != nil {
		return 0, false, fmt.Errorf("insert the new %s version: %w", table, err)
	}
	if err := c.QueryRowContext(ctx, "SELECT last_insert_rowid()").Scan(&id); err != nil {
		return 0, false, fmt.Errorf("read the id of the new %s version: %w", table, err)
	}
	if err := d.historizeVersionOnConn(ctx, c, table, id, values, by, paroleID, current); err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func versionParoleColumn(ctx context.Context, c *sql.Conn, table string, names []string, insertArgs []any,
	paroleID int64) ([]string, []any, error) {
	cols, err := tableColumns(ctx, c, table)
	if err != nil {
		return nil, nil, err
	}
	hasParole := false
	for _, name := range names {
		if name == "parole_id" {
			hasParole = true
		}
	}
	if !hasParole && containsString(cols, "parole_id") {
		names = append(names, "parole_id")
		insertArgs = append(insertArgs, paroleID)
	}
	return names, insertArgs, nil
}

func (d *DB) historizeVersionOnConn(ctx context.Context, c *sql.Conn, table string, id int64,
	values []Field, by string, paroleID int64, current map[string]any) error {
	for _, f := range values {
		var before any
		if current != nil {
			before = current[f.Name]
		}
		if err := d.historizeOnConn(ctx, c, table, id, f.Name, before, f.Value, by, paroleID); err != nil {
			return err
		}
	}
	return nil
}

// An empty at means now.
func (d *DB) CloseVersion(ctx context.Context, table string, lineID int64, at string) error {
	if err := checkIdentifier(table); err != nil {
		return err
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		return d.CloseVersionOnConn(ctx, c, table, lineID, at)
	})
}

func (d *DB) CloseVersionOnConn(ctx context.Context, c *sql.Conn, table string, lineID int64, at string) error {
	if err := checkIdentifier(table); err != nil {
		return err
	}
	if at == "" {
		at = d.nowISO()
	}
	if err := d.requireInReachOnConn(ctx, c, table, lineID); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx,
		fmt.Sprintf("UPDATE %s SET valide_au=? WHERE id=? AND valide_au IS NULL", d.writeTarget(table)),
		at, lineID); err != nil {
		return fmt.Errorf("close the %s version #%d: %w", table, lineID, err)
	}
	return nil
}

var stateJournals = map[string]struct{ key, column, object string }{
	"dossier_etat":   {"dossier_id", "etat", "dossier"},
	"message_statut": {"message_id", "statut", "message"},
	"mandat_etat":    {"mandat_id", "etat", "mandat"},
}

func (d *DB) AddState(ctx context.Context, stateTable string, objectID int64, state, by, reason string,
	paroleID int64, at string) error {
	j, ok := stateJournals[stateTable]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownStateTable, stateTable)
	}
	if at == "" {
		at = d.nowISO()
	}
	if by == "" {
		by = "assistant"
	}
	return d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, fmt.Sprintf(
			"INSERT INTO %s (%s, %s, le, par, raison, parole_id) VALUES (?,?,?,?,?,?)",
			stateTable, j.key, j.column),
			objectID, state, at, by, nullString(reason), nullInt64(paroleID)); err != nil {
			return fmt.Errorf("journal the %s of %s #%d: %w", state, j.object, objectID, err)
		}
		if _, err := c.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET %s=? WHERE id=?", d.writeTarget(j.object), j.column),
			state, objectID); err != nil {
			return fmt.Errorf("refresh the %s of %s #%d: %w", j.column, j.object, objectID, err)
		}
		return nil
	})
}

// Only the write path calls it: reads compute an expired state without writing.
func (d *DB) ExpireDueMandates(ctx context.Context, now string) ([]int64, error) {
	var due []int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		var eerr error
		due, eerr = d.expireDueMandatesOnConn(ctx, c, now)
		return eerr
	})
	if err != nil {
		return nil, err
	}
	return due, nil
}

func (d *DB) expireDueMandatesOnConn(ctx context.Context, c *sql.Conn, now string) ([]int64, error) {
	due := []int64{}
	rows, err := rowMap(ctx, c,
		"SELECT id FROM mandat WHERE etat='actif' AND expire_le IS NOT NULL AND expire_le<=?", now)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		id, err := asInt64(row["id"])
		if err != nil {
			return nil, err
		}
		due = append(due, id)
	}
	for _, id := range due {
		if err := d.AddStateOnConn(ctx, c, "mandat_etat", id, "expire", "code",
			"date de fin atteinte", 0, now); err != nil { //nolint:misspell // stored reason, byte for byte as Python writes it
			return nil, err
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i] < due[j] })
	return due, nil
}

func (d *DB) AddStateOnConn(ctx context.Context, c *sql.Conn, stateTable string, objectID int64,
	state, by, reason string, paroleID int64, at string) error {
	j, ok := stateJournals[stateTable]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownStateTable, stateTable)
	}
	if err := d.requireInReachOnConn(ctx, c, j.object, objectID); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, fmt.Sprintf(
		"INSERT INTO %s (%s, %s, le, par, raison, parole_id) VALUES (?,?,?,?,?,?)",
		d.writeTarget(stateTable), j.key, j.column),
		objectID, state, at, by, nullString(reason), nullInt64(paroleID)); err != nil {
		return fmt.Errorf("journal the %s of %s #%d: %w", state, j.object, objectID, err)
	}
	if _, err := c.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET %s=? WHERE id=?", d.writeTarget(j.object), j.column),
		state, objectID); err != nil {
		return fmt.Errorf("refresh the %s of %s #%d: %w", j.column, j.object, objectID, err)
	}
	return nil
}

// Due mandates count as expired, but nothing is written.
func (d *DB) MatrixAt(ctx context.Context, now string) ([]map[string]any, error) {
	var rows []map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		rows, err = d.modeLinesOnConn(ctx, c, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// A technical state with no history line. An account id of 0 is the shared cursor of the system.
func (d *DB) SetCursor(ctx context.Context, system, key, value string, accountID int64) error {
	now := d.nowISO()
	return d.tx(ctx, func(c *sql.Conn) error {
		return setCursorOnConn(ctx, c, system, key, value, accountID, now)
	})
}

func setCursorOnConn(ctx context.Context, c *sql.Conn, system, key, value string, accountID int64, nowISO string) error {
	if _, err := c.ExecContext(ctx,
		"INSERT INTO curseur (systeme, compte_id, cle, valeur, maj_le) VALUES (?,?,?,?,?) "+
			"ON CONFLICT(systeme, compte_id, cle) DO UPDATE SET valeur=excluded.valeur, "+
			"maj_le=excluded.maj_le",
		system, accountID, key, value, nowISO); err != nil {
		return fmt.Errorf("write the %s cursor %s: %w", system, key, err)
	}
	return nil
}

// Falls back to the shared cursor (account 0). Found is false when neither exists.
func (d *DB) GetCursor(ctx context.Context, system, key string, accountID int64) (string, bool, error) {
	var value string
	found := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		err := c.QueryRowContext(ctx,
			"SELECT valeur FROM curseur WHERE systeme=? AND compte_id=? AND cle=?",
			system, accountID, key).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) && accountID != 0 {
			err = c.QueryRowContext(ctx,
				"SELECT valeur FROM curseur WHERE systeme=? AND compte_id=0 AND cle=?",
				system, key).Scan(&value)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the %s cursor %s: %w", system, key, err)
		}
		found = true
		return nil
	})
	return value, found, err
}

// A label of "" writes NULL.
func (d *DB) Link(ctx context.Context, objectTable string, objectID int64, system, kind, value,
	label string) (int64, error) {
	var id int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		id, err = linkOnConn(ctx, c, objectTable, objectID, system, kind, value, label)
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

func linkOnConn(ctx context.Context, c *sql.Conn, objectTable string, objectID int64, system, kind, value,
	label string) (int64, error) {
	var id int64
	err := c.QueryRowContext(ctx,
		"SELECT id FROM lien WHERE objet_table=? AND objet_id=? AND systeme=? AND type=? AND valeur=?",
		objectTable, objectID, system, kind, value).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("read the %s link: %w", system, err)
	}
	if _, err := c.ExecContext(ctx,
		"INSERT INTO lien (objet_table, objet_id, systeme, type, valeur, libelle) VALUES (?,?,?,?,?,?)",
		objectTable, objectID, system, kind, value, nullString(label)); err != nil {
		return 0, fmt.Errorf("write the %s link: %w", system, err)
	}
	if err := c.QueryRowContext(ctx, "SELECT last_insert_rowid()").Scan(&id); err != nil {
		return 0, fmt.Errorf("read the id of the %s link: %w", system, err)
	}
	return id, nil
}

func (d *DB) Unlink(ctx context.Context, linkID int64, by, before string, paroleID int64) error {
	return d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "DELETE FROM lien WHERE id=?", linkID); err != nil {
			return fmt.Errorf("drop the link #%d: %w", linkID, err)
		}
		return d.historizeOnConn(ctx, c, "lien", linkID, "lien", nullString(before), nil, by, paroleID)
	})
}

// Nil, with no error, when there is no row.
func oneRow(ctx context.Context, c *sql.Conn, query string, args ...any) (map[string]any, error) {
	rows, err := rowMap(ctx, c, query, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}
