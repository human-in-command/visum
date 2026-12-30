//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type FollowSetResult struct {
	Rules    []FollowLine
	Replaced []int64
}

func (d *DB) ResolveFollowTarget(ctx context.Context, axis, value string) (core.FollowTarget, error) {
	target := core.FollowTarget{Axis: axis}
	switch axis {
	case "sender", "conversation", "topic", "account":
		err := d.readConn(ctx, func(c *sql.Conn) error {
			switch axis {
			case "sender":
				row, err := findGovernancePerson(ctx, c, &value)
				if err != nil {
					return err
				}
				target.PersonID = rowID(row)
			case "conversation":
				row, err := findGovernanceChannel(ctx, c, &value)
				if err != nil {
					return err
				}
				target.ConversationID = rowID(row)
			case "topic":
				row, err := findGovernanceTopic(ctx, c, &value)
				if err != nil {
					return err
				}
				target.TopicID = rowID(row)
			case "account":
				row, err := findFollowAccount(ctx, c, value)
				if err != nil {
					return err
				}
				target.AccountID = rowID(row)
			}
			return nil
		})
		return target, err
	default:
		v := value
		target.Target = &v
		return target, nil
	}
}

func findFollowAccount(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && isDigits(ref) {
		row, err := oneRow(ctx, c, "SELECT * FROM compte WHERE id=?", id)
		if err != nil {
			return nil, err
		}
		if row != nil {
			return row, nil
		}
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM compte WHERE slug=? OR identifiant=?", ref, ref)
	if err != nil {
		return nil, err
	}
	candidates := make([]governanceEntity, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, governanceEntity{
			ID:   mustInt(row, "id"),
			Name: entityName(row, "nom", "titre", "slug", "libelle"),
		})
	}
	picked, err := uniqueGovernanceEntity("compte", candidates, ref)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if mustInt(row, "id") == picked.ID {
			return row, nil
		}
	}
	return nil, fmt.Errorf("%w: account %q not found", ErrGovernanceEntityNotFound, ref)
}

func (d *DB) FollowSet(ctx context.Context, target core.FollowTarget, level string, priority *int64,
	keyID, paroleID int64, by, now string) (FollowSetResult, error) {
	return d.FollowSetMany(ctx, []core.FollowTarget{target}, level, priority, keyID, paroleID, by, now)
}

func (d *DB) FollowSetMany(ctx context.Context, targets []core.FollowTarget, level string, priority *int64,
	keyID, paroleID int64, by, now string) (FollowSetResult, error) {
	var out FollowSetResult
	err := d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		for _, target := range targets {
			rule, ok := core.FollowConditionRuleOf(followRuleOfTarget(target, level))
			if !ok {
				return fmt.Errorf("follow rule: the %s target says nothing", target.Axis)
			}
			rule.Priority = priority
			line, replaced, err := d.writeFollowRuleOn(ctx, c, target, rule, keyID, paroleID, by, now)
			if err != nil {
				return err
			}
			out.Rules = append(out.Rules, line)
			out.Replaced = append(out.Replaced, replaced...)
		}
		return nil
	})
	return out, err
}

// The rule is already validated.
func (d *DB) FollowSetRule(ctx context.Context, rule core.FollowConditionRule,
	keyID, paroleID int64, by, now string) (FollowSetResult, error) {
	canonical := rule.Canonical()
	return d.writeFollowRule(ctx, core.FollowRuleColumns(canonical), canonical, keyID, paroleID, by, now)
}

func followRuleOfTarget(target core.FollowTarget, level string) core.FollowRule {
	rule := core.FollowRule{
		Axis: target.Axis, PersonID: target.PersonID, ConversationID: target.ConversationID,
		TopicID: target.TopicID, AccountID: target.AccountID, Level: level,
	}
	if target.Target != nil {
		rule.Target = *target.Target
	}
	return rule
}

// A keyID of 0 means the common rules.
func (d *DB) writeFollowRule(ctx context.Context, columns core.FollowTarget, rule core.FollowConditionRule,
	keyID, paroleID int64, by, now string) (FollowSetResult, error) {
	var out FollowSetResult
	err := d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		line, replaced, err := d.writeFollowRuleOn(ctx, c, columns, rule, keyID, paroleID, by, now)
		if err != nil {
			return err
		}
		out = FollowSetResult{Rules: []FollowLine{line}, Replaced: replaced}
		return nil
	})
	return out, err
}

func (d *DB) writeFollowRuleOn(ctx context.Context, c *sql.Conn, columns core.FollowTarget,
	rule core.FollowConditionRule, keyID, paroleID int64, by, now string) (FollowLine, []int64, error) {
	replaced, err := d.closeSameFollowRules(ctx, c, rule.TargetKey(), keyID, paroleID, by, now)
	if err != nil {
		return FollowLine{}, nil, err
	}
	var replacedID any
	if len(replaced) > 0 {
		replacedID = replaced[len(replaced)-1]
	}
	values := []Field{
		{Name: "axe", Value: columns.Axis},
		{Name: "cible", Value: optionalText(columns.Target)},
		{Name: "personne_id", Value: optionalInt64Ptr(columns.PersonID)},
		{Name: "canal_id", Value: optionalInt64Ptr(columns.ConversationID)},
		{Name: "sujet_id", Value: optionalInt64Ptr(columns.TopicID)},
		{Name: "compte_id", Value: optionalInt64Ptr(columns.AccountID)},
		{Name: "niveau", Value: rule.Level},
		{Name: "parole_id", Value: nullInt64(paroleID)},
		{Name: "valide_du", Value: now},
		{Name: "remplace_id", Value: replacedID},
	}
	if rule.Priority != nil {
		values = append(values, Field{Name: "priorite", Value: *rule.Priority})
	}
	if keyID != 0 {
		values = append(values, Field{Name: "client_key_id", Value: keyID})
	}
	newID, err := d.insertTracedFollowRule(ctx, c, values, paroleID, by)
	if err != nil {
		return FollowLine{}, nil, err
	}
	if err := insertFollowConditions(ctx, c, newID, core.FollowConditionRows(rule)); err != nil {
		return FollowLine{}, nil, err
	}
	line, err := followLineByID(ctx, c, newID)
	return line, replaced, err
}

func (d *DB) closeSameFollowRules(ctx context.Context, c *sql.Conn, key string,
	keyID, paroleID int64, by, now string) ([]int64, error) {
	active, err := loadKeyFollowRules(ctx, c, keyID)
	if err != nil {
		return nil, err
	}
	var replaced []int64
	for _, rule := range active {
		if same, ok := core.FollowTargetKey(rule); !ok || same != key {
			continue
		}
		rid := *rule.ID
		replaced = append(replaced, rid)
		if _, err := c.ExecContext(ctx, "UPDATE follow_rule SET valide_au=? WHERE id=?", now, rid); err != nil {
			return nil, fmt.Errorf("close follow_rule #%d: %w", rid, err)
		}
		if err := d.historizeOnConn(ctx, c, "follow_rule", rid, "valide_au", nil, now, by, paroleID); err != nil {
			return nil, err
		}
	}
	return replaced, nil
}

func (d *DB) insertTracedFollowRule(ctx context.Context, c *sql.Conn, values []Field,
	paroleID int64, by string) (int64, error) {
	names, args, err := fields(values)
	if err != nil {
		return 0, err
	}
	if _, err := c.ExecContext(ctx, fmt.Sprintf("INSERT INTO follow_rule (%s) VALUES (%s)",
		strings.Join(names, ","), placeHolders(len(names))), args...); err != nil {
		return 0, fmt.Errorf("insert into follow_rule: %w", err)
	}
	var newID int64
	if err := c.QueryRowContext(ctx, "SELECT last_insert_rowid()").Scan(&newID); err != nil {
		return 0, fmt.Errorf("read the id of the inserted follow_rule row: %w", err)
	}
	for _, f := range values {
		if err := d.historizeOnConn(ctx, c, "follow_rule", newID, f.Name, nil, f.Value, by, paroleID); err != nil {
			return 0, err
		}
	}
	return newID, nil
}

func (d *DB) FollowRuleStatus(ctx context.Context, id int64) (bool, *string, error) {
	var found bool
	var validTo *string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT valide_au FROM follow_rule WHERE id=?", id)
		if err != nil {
			return err
		}
		if row != nil {
			found = true
			validTo = textPtr(row, "valide_au")
		}
		return nil
	})
	return found, validTo, err
}

func (d *DB) FollowRemove(ctx context.Context, id int64, paroleID int64, by, now string) (FollowLine, error) {
	var out FollowLine
	err := d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE follow_rule SET valide_au=? WHERE id=?", now, id); err != nil {
			return fmt.Errorf("close follow_rule #%d: %w", id, err)
		}
		if err := d.historizeOnConn(ctx, c, "follow_rule", id, "valide_au", nil, now, by, paroleID); err != nil {
			return err
		}
		var err error
		out, err = followLineByID(ctx, c, id)
		return err
	})
	return out, err
}

func optionalInt64Ptr(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}
