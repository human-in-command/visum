//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func (d *DB) RulesForWrite(ctx context.Context) ([]core.StoredRule, error) {
	var out []core.StoredRule
	err := d.readConn(ctx, func(c *sql.Conn) error {
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		out = storedRulesOf(loaded)
		return nil
	})
	return out, err
}

// Removed rules are returned; the caller decides.
func (d *DB) RuleForWrite(ctx context.Context, id int64) (core.StoredRule, error) {
	var out core.StoredRule
	err := d.readConn(ctx, func(c *sql.Conn) error {
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		entry, ok := loadedRulesByID(loaded)[id]
		if !ok {
			return fmt.Errorf("%w: #%d", ErrRuleNotFound, id)
		}
		out = entry.rule
		return nil
	})
	return out, err
}

// Falls back to now when the approval has no stored instant.
func ruleStatedAtOnConn(ctx context.Context, c *sql.Conn, paroleID int64, now string) (string, error) {
	row, err := oneRow(ctx, c, "SELECT dite_le FROM parole WHERE id=?", paroleID)
	if err != nil {
		return "", err
	}
	if at := textPtr(row, "dite_le"); row != nil && at != nil && *at != "" {
		return *at, nil
	}
	return now, nil
}

// Nothing is deleted: the rule is marked removed.
func (d *DB) RuleRemove(ctx context.Context, id int64, reason string, paroleID int64, by, now string) error {
	return d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE rule SET retiree_le=? WHERE id=?", now, id); err != nil {
			return fmt.Errorf("remove rule #%d: %w", id, err)
		}
		return d.historizeOnConn(ctx, c, "rule", id, "retiree", nil, core.RuleRemovalReason(reason), by, paroleID)
	})
}

// Only the source, the approval and the date said change; words and targets stay.
func (d *DB) RuleConfirm(ctx context.Context, id, paroleID int64, by, now string, loc *time.Location,
	tr *core.Translator) (RuleLine, error) {
	var out RuleLine
	err := d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		stated, err := ruleStatedAtOnConn(ctx, c, paroleID, now)
		if err != nil {
			return err
		}
		if _, err := d.updateTracedOnConn(ctx, c, "rule", id, by, paroleID,
			Field{Name: "source", Value: core.RuleSourceOwnerStated},
			Field{Name: "parole_id", Value: paroleID},
			Field{Name: "dite_le", Value: stated}); err != nil {
			return err
		}
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		entry, ok := loadedRulesByID(loaded)[id]
		if !ok {
			return fmt.Errorf("%w: #%d", ErrRuleNotFound, id)
		}
		out = ruleLineOf(entry, loc, tr, nil)
		return nil
	})
	return out, err
}

type RuleAddInput struct {
	Text       string
	Quote      *string
	Moments    []string
	Axes       []core.RuleAxis
	ParoleID   int64
	EndsAt     string
	Rank       *int64
	Ticket     *string
	ReplaceIDs []int64
	By         string
	Now        string
	Loc        *time.Location
	Tr         *core.Translator
}

type RuleAddResult struct {
	Rule RuleLine
}

// Adding and retiring the replaced rules is all or nothing.
func (d *DB) RuleAdd(ctx context.Context, in RuleAddInput) (RuleAddResult, error) {
	var out RuleAddResult
	moments, err := pythonJSONStrings(in.Moments)
	if err != nil {
		return out, err
	}
	err = d.txKeeping(ctx, in.ParoleID, func(c *sql.Conn) error {
		fields, err := d.ruleAddFieldsOnConn(ctx, c, in, moments)
		if err != nil {
			return err
		}
		rid, err := d.insertTracedOnConn(ctx, c, "rule", in.By, in.ParoleID, true, fields...)
		if err != nil {
			return err
		}
		if err := insertRuleTargets(ctx, c, rid, in.Axes); err != nil {
			return err
		}
		if err := d.retireReplacedRulesOnConn(ctx, c, rid, in); err != nil {
			return err
		}
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		entry, ok := loadedRulesByID(loaded)[rid]
		if !ok {
			return fmt.Errorf("%w: #%d", ErrRuleNotFound, rid)
		}
		out = RuleAddResult{Rule: ruleLineOf(entry, in.Loc, in.Tr, nil)}
		return nil
	})
	return out, err
}

func (d *DB) ruleAddFieldsOnConn(ctx context.Context, c *sql.Conn, in RuleAddInput, moments string) ([]Field, error) {
	source := core.RuleSourceInferred
	var statedAt *string
	if in.ParoleID != 0 {
		source = core.RuleSourceOwnerStated
		at, err := ruleStatedAtOnConn(ctx, c, in.ParoleID, in.Now)
		if err != nil {
			return nil, err
		}
		statedAt = &at
	}
	var endsAt *string
	if in.EndsAt != "" {
		endsAt = &in.EndsAt
	}
	return []Field{
		{Name: "texte", Value: in.Text},
		{Name: "citation", Value: optionalText(in.Quote)},
		{Name: "moments", Value: moments},
		{Name: "source", Value: source},
		{Name: "parole_id", Value: nullInt64(in.ParoleID)},
		{Name: "dite_le", Value: optionalText(statedAt)},
		{Name: "fin_le", Value: optionalText(endsAt)},
		{Name: "rang", Value: optionalInt(in.Rank)},
		{Name: "ticket", Value: optionalText(in.Ticket)},
	}, nil
}

func (d *DB) retireReplacedRulesOnConn(ctx context.Context, c *sql.Conn, rid int64, in RuleAddInput) error {
	for _, oldID := range in.ReplaceIDs {
		row, err := oneRow(ctx, c, "SELECT id, retiree_le FROM rule WHERE id=?", oldID)
		if err != nil {
			return err
		}
		if row == nil {
			return core.RuleNotFound(oldID, in.Tr)
		}
		if err := core.CheckRuleInPlace(core.StoredRule{ID: oldID, WithdrawnAt: rowString(row, "retiree_le")}, in.Tr); err != nil {
			return err
		}
		if _, err := d.updateTracedOnConn(ctx, c, "rule", oldID, in.By, in.ParoleID,
			Field{Name: "retiree_le", Value: in.Now},
			Field{Name: "remplacee_par_id", Value: rid}); err != nil {
			return err
		}
	}
	return nil
}
