//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

const followRulesQuery = `SELECT f.*, COALESCE(f.parole_id, (SELECT h.parole_id FROM historique h WHERE h.table_nom='follow_rule'
	AND h.ligne_id=f.id AND h.champ='origine' AND h.parole_id IS NOT NULL ORDER BY h.id DESC LIMIT 1)) AS approval_id,
	p.nom AS personne, c.titre AS canal, s.slug AS sujet, k.slug AS compte,
	ck.label AS cle, ck.revoked_at AS cle_revoquee FROM follow_rule f LEFT JOIN client_key ck ON ck.id=f.client_key_id
	LEFT JOIN personne p ON p.id=f.personne_id LEFT JOIN canal c ON c.id=f.canal_id
	LEFT JOIN sujet s ON s.id=f.sujet_id LEFT JOIN compte k ON k.id=f.compte_id`

type FollowLine struct {
	ID            int64   `json:"id"`
	Axis          string  `json:"axis"`
	Target        *string `json:"target"`
	Level         string  `json:"level"`
	ValidFrom     string  `json:"valid_from"`
	ApprovalID    *int64  `json:"approval_id"`
	ValidTo       *string `json:"valid_to,omitempty"`
	UrgencyRuleID *int64  `json:"urgency_rule_id,omitempty"`
	Priority      *int64  `json:"priority"`
	// ToConfirm marks a converted rule nobody has confirmed or claimed yet (visum#960).
	ToConfirm bool `json:"to_confirm,omitempty"`
	// Key is the label of the client key the rule belongs to, nil for a rule common to every agent (visum#961).
	Key  *string                  `json:"key,omitempty"`
	Rule core.FollowConditionRule `json:"-"`
}

type FollowListResult struct {
	Rules []FollowLine `json:"rules"`
	Total int          `json:"total"`
}

// "#<id>" alone when the named object is gone.
func followTargetOf(row map[string]any) *string {
	target := textPtr(row, "cible")
	for _, axis := range []struct{ idKey, nameKey string }{
		{"personne_id", "personne"}, {"canal_id", "canal"}, {"sujet_id", "sujet"}, {"compte_id", "compte"},
	} {
		if id, ok := mapInt(row, axis.idKey); ok {
			named := fmt.Sprintf("#%d", id)
			if name, ok := mapText(row, axis.nameKey); ok && name != "" {
				named = fmt.Sprintf("%s (#%d)", name, id)
			}
			target = &named
		}
	}
	return target
}

func followLineOf(row map[string]any) FollowLine {
	return FollowLine{
		ID: mustInt(row, "id"), Axis: rowString(row, "axe"), Target: followTargetOf(row),
		Level: rowString(row, "niveau"), ValidFrom: rowString(row, "valide_du"),
		ApprovalID: intPtr(row, "approval_id"), ValidTo: textPtr(row, "valide_au"),
		UrgencyRuleID: intPtr(row, "regle_urgence_id"), Priority: intPtr(row, "priorite"), Key: textPtr(row, "cle"),
		ToConfirm: rowString(row, "origine") == core.FollowOriginDefault && intPtr(row, "priorite") == nil,
	}
}

func (d *DB) FollowList(ctx context.Context, all bool) (FollowListResult, error) {
	result := FollowListResult{Rules: []FollowLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		where, args := " WHERE 1=1", []any{}
		if !all { // the rules of a revoked key no longer apply
			where = " WHERE f.valide_au IS NULL AND ck.revoked_at IS NULL"
		}
		if !d.keyCaller.Unrestricted() { // an agent key reads the common rules and its own
			where += " AND (f.client_key_id IS NULL OR f.client_key_id=?)"
			args = append(args, d.keyCaller.ID)
		}
		rows, err := rowMap(ctx, c, followRulesQuery+where+" ORDER BY f.id", args...)
		if err != nil {
			return err
		}
		lines, err := withFollowConditions(ctx, c, rows)
		if err != nil {
			return err
		}
		orderFollowLines(lines)
		result.Rules = append(result.Rules, lines...)
		result.Total = len(result.Rules)
		return nil
	})
	if err != nil {
		return FollowListResult{}, err
	}
	return result, nil
}
