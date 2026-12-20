// Writing rules (ported from `cmd_ajouter`, `cmd_confirmer` and `cmd_retirer` of `assistant/services_rule.py`):
// adding (with optional all-or-nothing replacement), removing, and confirming a rule the agent inferred. One
// transaction per command, every change journaled in `historique`.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// RulesForWrite reads every rule oldest first (`charger`), for write pre-checks and target matching.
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

// RuleForWrite reads one rule the way the writes see it (`_trouver` over `charger`): refused with
// `ErrRuleNotFound` when the id is not there. Removed rules are returned; the caller decides.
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

// ruleStatedAtOnConn reads when the approval was said (`_dite_le`), falling back to now.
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

// RuleRemove marks a rule removed (nothing is deleted) and journals the reason under `retiree`.
func (d *DB) RuleRemove(ctx context.Context, id int64, reason string, paroleID int64, by, now string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE rule SET retiree_le=? WHERE id=?", now, id); err != nil {
			return fmt.Errorf("remove rule #%d: %w", id, err)
		}
		return d.historizeOnConn(ctx, c, "rule", id, "retiree", nil, core.RuleRemovalReason(reason), by, paroleID)
	})
}

// RuleConfirm turns an inferred rule into one the owner stated: its source, its approval and the date the owner
// said it change, its words and targets stay. It answers the rule as `rule list` shows it.
func (d *DB) RuleConfirm(ctx context.Context, id, paroleID int64, by, now string, loc *time.Location,
	tr *core.Translator) (RuleLine, error) {
	var out RuleLine
	err := d.tx(ctx, func(c *sql.Conn) error {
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

// RuleAddInput is what `rule add` writes in a single transaction.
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

// RuleAddResult is the created rule as `affichage` renders it.
type RuleAddResult struct {
	Rule RuleLine
}

// RuleAdd creates a rule, writes its targets, and retires any replaced rules in one all-or-nothing
// transaction, journaling every new and updated field in `historique`.
func (d *DB) RuleAdd(ctx context.Context, in RuleAddInput) (RuleAddResult, error) {
	var out RuleAddResult
	moments, err := pythonJSONStrings(in.Moments)
	if err != nil {
		return out, err
	}
	err = d.tx(ctx, func(c *sql.Conn) error {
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
