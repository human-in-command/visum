// Writing follow-up rules (ported from `cible_depuis_args`, `poser` and `retirer` of
// `assistant/services_suivi.py`): resolving axis targets, closing any active rule on the same
// target when setting a new one, and closing an active rule on removal.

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

// FollowSetResult is the answer of `FollowSet`: the newly created rule, and the ids of any
// active rules on the same target that it closed and replaced.
type FollowSetResult struct {
	Rule     FollowLine
	Replaced []int64
}

// ResolveFollowTarget resolves an axis target value into a `core.FollowTarget`: entity axes
// (`sender`, `conversation`, `topic`, `account`) resolve against the database, refusing an unknown
// or ambiguous reference with `*GovernanceEntityError`; non-entity axes store the normalized text.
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

// findFollowAccount resolves an account reference (`_trouver_compte`): numeric id, else exact
// slug or identifier.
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

// FollowSet closes any active rule on the same target, writes the new rule, traces every column in
// `historique`, and returns the shown rule together with the replaced rule ids.
func (d *DB) FollowSet(ctx context.Context, target core.FollowTarget, level string,
	paroleID int64, by, now string) (FollowSetResult, error) {
	var out FollowSetResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		replaced, err := d.closeMatchingFollowRules(ctx, c, target, paroleID, by, now)
		if err != nil {
			return err
		}
		var replacedID any
		if len(replaced) > 0 {
			replacedID = replaced[len(replaced)-1]
		}
		values := []Field{
			{Name: "axe", Value: target.Axis},
			{Name: "cible", Value: optionalText(target.Target)},
			{Name: "personne_id", Value: optionalInt64Ptr(target.PersonID)},
			{Name: "canal_id", Value: optionalInt64Ptr(target.ConversationID)},
			{Name: "sujet_id", Value: optionalInt64Ptr(target.TopicID)},
			{Name: "compte_id", Value: optionalInt64Ptr(target.AccountID)},
			{Name: "niveau", Value: level},
			{Name: "parole_id", Value: nullInt64(paroleID)},
			{Name: "valide_du", Value: now},
			{Name: "remplace_id", Value: replacedID},
		}
		newID, err := d.insertTracedFollowRule(ctx, c, values, paroleID, by)
		if err != nil {
			return err
		}
		row, err := oneRow(ctx, c, followRulesQuery+" WHERE f.id=?", newID)
		if err != nil {
			return err
		}
		out = FollowSetResult{Rule: followLineOf(row), Replaced: replaced}
		return nil
	})
	return out, err
}

func (d *DB) closeMatchingFollowRules(ctx context.Context, c *sql.Conn, target core.FollowTarget,
	paroleID int64, by, now string) ([]int64, error) {
	active, err := rowMap(ctx, c,
		"SELECT * FROM follow_rule WHERE valide_au IS NULL AND axe=? ORDER BY id", target.Axis)
	if err != nil {
		return nil, err
	}
	var replaced []int64
	for _, row := range active {
		if !sameFollowTarget(row, target) {
			continue
		}
		rid := mustInt(row, "id")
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

// FollowRuleStatus reads whether a follow_rule row exists and its `valide_au` timestamp (if any).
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

// FollowRemove closes an active follow_rule row, journals `valide_au`, and returns the closed rule.
func (d *DB) FollowRemove(ctx context.Context, id int64, paroleID int64, by, now string) (FollowLine, error) {
	var out FollowLine
	err := d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE follow_rule SET valide_au=? WHERE id=?", now, id); err != nil {
			return fmt.Errorf("close follow_rule #%d: %w", id, err)
		}
		if err := d.historizeOnConn(ctx, c, "follow_rule", id, "valide_au", nil, now, by, paroleID); err != nil {
			return err
		}
		row, err := oneRow(ctx, c, followRulesQuery+" WHERE f.id=?", id)
		if err != nil {
			return err
		}
		out = followLineOf(row)
		return nil
	})
	return out, err
}

func sameFollowTarget(row map[string]any, target core.FollowTarget) bool {
	return equalStrPtr(textPtr(row, "cible"), target.Target) &&
		equalInt64Ptr(intPtr(row, "personne_id"), target.PersonID) &&
		equalInt64Ptr(intPtr(row, "canal_id"), target.ConversationID) &&
		equalInt64Ptr(intPtr(row, "sujet_id"), target.TopicID) &&
		equalInt64Ptr(intPtr(row, "compte_id"), target.AccountID)
}

func equalStrPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func equalInt64Ptr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func optionalInt64Ptr(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}
