// Writing rules (ported from `cmd_confirmer` and `cmd_retirer` of `assistant/services_rule.py`): removing a
// rule and confirming one the agent inferred. One transaction per command, every change journaled in
// `historique`.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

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
		stated := now
		row, err := oneRow(ctx, c, "SELECT dite_le FROM parole WHERE id=?", paroleID)
		if err != nil {
			return err
		}
		if at := textPtr(row, "dite_le"); row != nil && at != nil && *at != "" {
			stated = *at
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
