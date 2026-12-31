// Every write journals its historique lines as the Python depot does, each command in one BEGIN IMMEDIATE
// transaction. The checks are the pure core's and the references are resolved before any write.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type OrderedRow []Field

func orderedRows(ctx context.Context, c *sql.Conn, query string, args ...any) (out []OrderedRow, err error) {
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
		row := make(OrderedRow, len(cols))
		for i, col := range cols {
			value := dest[i]
			if raw, ok := value.([]byte); ok {
				value = string(raw)
			}
			row[i] = Field{Name: col, Value: value}
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read %q: %w", firstLine(query), err)
	}
	return out, nil
}

// Nil when the row has no such column.
func (r OrderedRow) Get(name string) any {
	for _, f := range r {
		if f.Name == name {
			return f.Value
		}
	}
	return nil
}

type MandateRuleRecord struct {
	Columns  OrderedRow
	HasGroup bool
	Group    *string
	Members  []string
}

type MandateRecord struct {
	Columns      OrderedRow
	KeyLabel     *string // the label of the client key it names, nil for none
	ExpiresLocal *string
	Lines        []MandateRuleRecord
	States       []OrderedRow
}

var ErrMandateNotFound = errors.New("mandate not found")

type MandateStateConflictError struct {
	Current string
}

func (e *MandateStateConflictError) Error() string {
	return "mandate state is " + e.Current
}

func mandateStateOnConn(ctx context.Context, c *sql.Conn, id int64) (string, error) {
	row, err := oneRow(ctx, c, "SELECT etat FROM mandat WHERE id=?", id)
	if err != nil {
		return "", err
	}
	if row == nil {
		return "", ErrMandateNotFound
	}
	return rowString(row, "etat"), nil
}

func mandateRuleRecordsOnConn(ctx context.Context, c *sql.Conn, mandateID int64) ([]MandateRuleRecord, error) {
	rows, err := orderedRows(ctx, c, "SELECT * FROM regle_mode WHERE mandat_id=? ORDER BY id", mandateID)
	if err != nil {
		return nil, err
	}
	out := []MandateRuleRecord{}
	for _, row := range rows {
		record := MandateRuleRecord{Columns: row}
		if groupID, ok := row.Get("groupe_id").(int64); ok {
			record.HasGroup = true
			group, err := oneRow(ctx, c, "SELECT slug FROM groupe WHERE id=?", groupID)
			if err != nil {
				return nil, err
			}
			if group != nil {
				record.Group = textPtr(group, "slug")
			}
			if record.Members, err = groupMemberNames(ctx, c, groupID); err != nil {
				return nil, err
			}
		}
		out = append(out, record)
	}
	return out, nil
}

func (d *DB) MandateFull(ctx context.Context, id int64, loc *time.Location) (MandateRecord, error) {
	var record MandateRecord
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := orderedRows(ctx, c, "SELECT * FROM mandat WHERE id=?", id)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return ErrMandateNotFound
		}
		record.Columns = rows[0]
		if keyID, ok := rows[0].Get(creatorKeyColumn).(int64); ok {
			if record.KeyLabel, err = clientKeyLabelOnConn(ctx, c, keyID); err != nil {
				return err
			}
		}
		if expires, ok := rows[0].Get("expire_le").(string); ok && expires != "" {
			record.ExpiresLocal = localPtr(expires, loc)
		}
		if record.Lines, err = mandateRuleRecordsOnConn(ctx, c, id); err != nil {
			return err
		}
		record.States, err = orderedRows(ctx, c,
			"SELECT etat, le, par, raison, parole_id FROM mandat_etat WHERE mandat_id=? ORDER BY id", id)
		return err
	})
	if err != nil {
		return MandateRecord{}, err
	}
	if record.States == nil {
		record.States = []OrderedRow{}
	}
	return record, nil
}

func (d *DB) MandateState(ctx context.Context, id int64) (string, error) {
	state := ""
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		state, err = mandateStateOnConn(ctx, c, id)
		return err
	})
	return state, err
}

func (d *DB) insertTracedOnConn(ctx context.Context, c *sql.Conn, table, by string, paroleID int64, trace bool,
	values ...Field) (int64, error) {
	if err := checkIdentifier(table); err != nil {
		return 0, err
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
	if trace {
		for _, f := range values {
			if err := d.historizeOnConn(ctx, c, table, id, f.Name, nil, f.Value, by, paroleID); err != nil {
				return 0, err
			}
		}
	}
	return id, d.markOriginOnConn(ctx, c, table, id)
}

func (d *DB) updateTracedOnConn(ctx context.Context, c *sql.Conn, table string, lineID int64, by string,
	paroleID int64, changes ...Field) ([]Field, error) {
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
	changed := []Field{}
	for _, f := range changes {
		if err := checkIdentifier(f.Name); err != nil {
			return nil, err
		}
		if !sameValue(before[f.Name], f.Value) {
			changed = append(changed, f)
		}
	}
	if len(changed) == 0 {
		return nil, nil
	}
	sets := make([]string, 0, len(changed))
	args := make([]any, 0, len(changed)+1)
	for _, f := range changed {
		sets = append(sets, f.Name+"=?")
		args = append(args, f.Value)
	}
	if _, err := c.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET %s WHERE id=?", d.writeTarget(table), strings.Join(sets, ",")),
		append(args, lineID)...); err != nil {
		return nil, fmt.Errorf("update %s #%d: %w", table, lineID, err)
	}
	for _, f := range changed {
		if err := d.historizeOnConn(ctx, c, table, lineID, f.Name, before[f.Name], f.Value, by, paroleID); err != nil {
			return nil, err
		}
	}
	return changed, nil
}

// An ID of 0 is no approval. The reference is set only for one of the owner's notes chat, and is journaled.
type MandateApproval struct {
	ID         int64
	NotesLabel *string
}

// Answers the automatic lines opened outside the notes chat; 0, nothing written, for any other approval.
func (d *DB) traceNotesApprovalOnConn(ctx context.Context, c *sql.Conn, mandateID int64, by string,
	approval MandateApproval) (int64, error) {
	if approval.ID == 0 || approval.NotesLabel == nil {
		return 0, nil
	}
	if err := d.historizeOnConn(ctx, c, "mandat", mandateID, "parole_notes", nil, *approval.NotesLabel, by,
		approval.ID); err != nil {
		return 0, err
	}
	var outside int64
	err := c.QueryRowContext(ctx, `SELECT COUNT(*) AS n FROM regle_mode r WHERE r.mandat_id=? AND r.envoi='auto'
        AND COALESCE(r.canal_type,'')<>'notes'
        AND (r.canal_id IS NULL OR r.canal_id NOT IN (SELECT id FROM canal WHERE type='notes'))`, mandateID).Scan(&outside)
	if err != nil {
		return 0, fmt.Errorf("count the automatic lines outside the notes chat: %w", err)
	}
	return outside, nil
}

func (d *DB) activateOnConn(ctx context.Context, c *sql.Conn, mandateID int64, by string,
	approval MandateApproval, now, reason string) (int64, error) {
	outside, err := d.traceNotesApprovalOnConn(ctx, c, mandateID, by, approval)
	if err != nil {
		return 0, err
	}
	if err := d.AddStateOnConn(ctx, c, "mandat_etat", mandateID, core.MandateStateActive, by, reason,
		approval.ID, now); err != nil {
		return 0, err
	}
	_, err = d.updateTracedOnConn(ctx, c, "mandat", mandateID, by, approval.ID,
		Field{Name: "parole_id", Value: approval.ID}, Field{Name: "actif_du", Value: now})
	return outside, err
}

type MandateLineRow struct {
	ChannelID   *int64
	ChannelType *string
	PersonID    *int64
	GroupID     *int64
	TopicID     *int64
	Send        string
	Mark        string
	MarkedText  *string
}

// An Approval ID of 0 leaves the mandate proposed.
type MandateCreateInput struct {
	Title            string
	Text             *string
	Origin           string
	Supervision      string
	ExpiresAt        *string
	Justification    *string
	Ticket           *string
	Commitment       bool
	KeyID            *int64 // the client key the mandate serves (#797), nil for none
	Lines            []MandateLineRow
	By               string
	Approval         MandateApproval
	Now              string
	ActivationReason string
}

func optionalText(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func optionalInt(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func (d *DB) MandateCreate(ctx context.Context, in MandateCreateInput) (int64, int64, error) {
	var id, outside int64
	commitment := int64(0)
	if in.Commitment {
		commitment = 1
	}
	err := d.txKeeping(ctx, in.Approval.ID, func(c *sql.Conn) error {
		var err error
		if in.KeyID != nil {
			if _, err = activeClientKeyOnConn(ctx, c, *in.KeyID); err != nil {
				return err
			}
		}
		id, err = d.insertTracedOnConn(ctx, c, "mandat", in.By, in.Approval.ID, true,
			Field{Name: "titre", Value: in.Title}, Field{Name: "texte", Value: optionalText(in.Text)},
			Field{Name: "origine", Value: in.Origin}, Field{Name: "etat", Value: core.MandateStateProposed},
			Field{Name: "supervision", Value: in.Supervision}, Field{Name: "expire_le", Value: optionalText(in.ExpiresAt)},
			Field{Name: "justification", Value: optionalText(in.Justification)},
			Field{Name: "ticket", Value: optionalText(in.Ticket)}, Field{Name: "engagement", Value: commitment},
			Field{Name: creatorKeyColumn, Value: optionalInt(in.KeyID)})
		if err != nil {
			return err
		}
		if err := d.AddStateOnConn(ctx, c, "mandat_etat", id, core.MandateStateProposed, in.By, "", 0,
			in.Now); err != nil {
			return err
		}
		for _, line := range in.Lines {
			if _, err := d.insertTracedOnConn(ctx, c, "regle_mode", in.By, in.Approval.ID, true,
				Field{Name: "canal_id", Value: optionalInt(line.ChannelID)},
				Field{Name: "canal_type", Value: optionalText(line.ChannelType)},
				Field{Name: "personne_id", Value: optionalInt(line.PersonID)},
				Field{Name: "groupe_id", Value: optionalInt(line.GroupID)},
				Field{Name: "sujet_id", Value: optionalInt(line.TopicID)},
				Field{Name: "envoi", Value: line.Send}, Field{Name: "marque", Value: line.Mark},
				Field{Name: "texte_marque", Value: optionalText(line.MarkedText)},
				Field{Name: "defaut_systeme", Value: int64(0)}, Field{Name: "mandat_id", Value: id}); err != nil {
				return err
			}
		}
		if in.Approval.ID != 0 {
			outside, err = d.activateOnConn(ctx, c, id, in.By, in.Approval, in.Now, in.ActivationReason)
		}
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	return id, outside, nil
}

func (d *DB) MandateDecide(ctx context.Context, id int64, allowedFrom []string, state, reason, by string,
	approval MandateApproval, now string) (int64, error) {
	var outside int64
	err := d.txKeeping(ctx, approval.ID, func(c *sql.Conn) error {
		current, err := mandateStateOnConn(ctx, c, id)
		if err != nil {
			return err
		}
		if len(allowedFrom) > 0 && !slices.Contains(allowedFrom, current) {
			return &MandateStateConflictError{Current: current}
		}
		if state == core.MandateStateActive {
			outside, err = d.activateOnConn(ctx, c, id, by, approval, now, reason)
			return err
		}
		if outside, err = d.traceNotesApprovalOnConn(ctx, c, id, by, approval); err != nil {
			return err
		}
		return d.AddStateOnConn(ctx, c, "mandat_etat", id, state, by, reason, approval.ID, now)
	})
	return outside, err
}

func (d *DB) MandateReview(ctx context.Context, id int64, reason, by string, approval MandateApproval,
	now string) (int64, error) {
	var outside int64
	err := d.txKeeping(ctx, approval.ID, func(c *sql.Conn) error {
		current, err := mandateStateOnConn(ctx, c, id)
		if err != nil {
			return err
		}
		if current != core.MandateStateActive {
			return &MandateStateConflictError{Current: current}
		}
		if outside, err = d.traceNotesApprovalOnConn(ctx, c, id, by, approval); err != nil {
			return err
		}
		return d.AddStateOnConn(ctx, c, "mandat_etat", id, core.MandateStateActive, by, reason, approval.ID, now)
	})
	return outside, err
}

const sqlAutoLinesWithoutTopic = `SELECT r.* FROM regle_mode r LEFT JOIN canal c ON c.id=r.canal_id WHERE r.mandat_id=?
        AND r.envoi='auto' AND r.sujet_id IS NULL AND COALESCE(c.type, r.canal_type, '') NOT IN ('notes','agenda')
        ORDER BY r.id`

func topicModelsOnConn(ctx context.Context, c *sql.Conn, id int64) ([]OrderedRow, error) {
	models, err := orderedRows(ctx, c, sqlAutoLinesWithoutTopic, id)
	if err != nil || len(models) > 0 {
		return models, err
	}
	return orderedRows(ctx, c,
		"SELECT * FROM regle_mode WHERE mandat_id=? AND envoi='auto' AND sujet_id IS NOT NULL ORDER BY id", id)
}

func (d *DB) MandateAutoLines(ctx context.Context, id int64) ([]core.AutoLine, error) {
	var lines []core.AutoLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT COALESCE(c.type, r.canal_type) AS canal_type, r.sujet_id FROM regle_mode r "+
			"LEFT JOIN canal c ON c.id=r.canal_id WHERE r.mandat_id=? AND r.envoi='auto' ORDER BY r.id", id)
		for _, row := range rows {
			lines = append(lines, core.AutoLine{ChannelType: textPtr(row, "canal_type"), TopicID: intPtr(row, "sujet_id")})
		}
		return err
	})
	return lines, err
}

func (d *DB) MandateTopicModels(ctx context.Context, id int64) (int, error) {
	n := 0
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := topicModelsOnConn(ctx, c, id)
		n = len(rows)
		return err
	})
	return n, err
}

func lineScopeKey(row OrderedRow) string {
	parts := []string{}
	for _, name := range []string{"canal_id", "canal_type", "personne_id", "groupe_id", "compte_id", "espace_id", "outil"} {
		value := row.Get(name)
		if value == nil {
			parts = append(parts, "\x00")
			continue
		}
		parts = append(parts, fmt.Sprintf("%T:%v", value, value))
	}
	return strings.Join(parts, "\x1f")
}

func (d *DB) addTopicModelOnConn(ctx context.Context, c *sql.Conn, by string, approval MandateApproval,
	model OrderedRow, topicID int64, seen map[string]bool) error {
	key := lineScopeKey(model) + "|" + fmt.Sprintf("%v", topicID)
	if seen[key] {
		return nil
	}
	seen[key] = true
	copied := []Field{}
	for _, f := range model {
		switch f.Name {
		case "id", "cree_le":
			continue
		case "sujet_id":
			copied = append(copied, Field{Name: f.Name, Value: topicID})
		default:
			copied = append(copied, f)
		}
	}
	if _, err := d.insertTracedOnConn(ctx, c, "regle_mode", by, approval.ID, true, copied...); err != nil {
		return err
	}
	return nil
}

func (d *DB) MandateAddTopics(ctx context.Context, id int64, topicIDs []int64, by string,
	approval MandateApproval) (int64, error) {
	var outside int64
	err := d.txKeeping(ctx, approval.ID, func(c *sql.Conn) error {
		current, err := mandateStateOnConn(ctx, c, id)
		if err != nil {
			return err
		}
		if current != core.MandateStateActive && current != core.MandateStateProposed {
			return &MandateStateConflictError{Current: current}
		}
		if outside, err = d.traceNotesApprovalOnConn(ctx, c, id, by, approval); err != nil {
			return err
		}
		lines, err := orderedRows(ctx, c, "SELECT * FROM regle_mode WHERE mandat_id=? ORDER BY id", id)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, line := range lines {
			seen[lineScopeKey(line)+"|"+fmt.Sprintf("%v", line.Get("sujet_id"))] = true
		}
		models, err := topicModelsOnConn(ctx, c, id)
		if err != nil {
			return err
		}
		for _, model := range models {
			for _, topicID := range topicIDs {
				if err := d.addTopicModelOnConn(ctx, c, by, approval, model, topicID, seen); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return outside, err
}
