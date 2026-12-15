// Reading wake-up paces (ported from `vue`, `actifs` and `_affichage` of
// `assistant/services_rythme.py`): `wakeup pace list`, the paces in force. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// PaceLine is one pace in force as shown (`_affichage` of `services_rythme.py`).
type PaceLine struct {
	ID           int64   `json:"id"`
	Axis         string  `json:"axis"`
	Target       *string `json:"target"`
	EveryMinutes int     `json:"every_minutes"`
	Reason       string  `json:"reason"`
	EndsAt       *string `json:"ends_at"`
}

// PaceListResult is the answer of `wakeup pace list`.
type PaceListResult struct {
	Paces []PaceLine `json:"paces"`
	Total int        `json:"total"`
}

// paceTargetOf is the `_affichage` target of a pace: the stored target, replaced by the named
// channel, topic or account when the pace carries that id.
func paceTargetOf(row map[string]any) *string {
	target := textPtr(row, "cible")
	for _, axis := range []struct{ idKey, nameKey string }{
		{"canal_id", "canal"}, {"sujet_id", "sujet"}, {"compte_id", "compte"},
	} {
		if id, ok := mapInt(row, axis.idKey); ok {
			name := ""
			if value, ok := mapText(row, axis.nameKey); ok {
				name = value
			}
			named := fmt.Sprintf("%s (#%d)", name, id)
			target = &named
		}
	}
	return target
}

// PaceList is `wakeup pace list` (cmd_lister of `services_rythme.py`): the paces in force at nowISO.
func (d *DB) PaceList(ctx context.Context, nowISO string, loc *time.Location) (PaceListResult, error) {
	result := PaceListResult{Paces: []PaceLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT w.*, c.titre AS canal, s.slug AS sujet, k.slug AS compte FROM wake_pace w "+
				"LEFT JOIN canal c ON c.id=w.canal_id LEFT JOIN sujet s ON s.id=w.sujet_id LEFT JOIN compte k ON k.id=w.compte_id "+
				"WHERE w.arrete_le IS NULL AND w.fin_le>? ORDER BY w.id", nowISO)
		if err != nil {
			return err
		}
		for _, row := range rows {
			result.Paces = append(result.Paces, PaceLine{
				ID: mustInt(row, "id"), Axis: rowString(row, "axe"), Target: paceTargetOf(row),
				EveryMinutes: int(mustInt(row, "minutes")), Reason: rowString(row, "raison"),
				EndsAt: localPtr(rowString(row, "fin_le"), loc),
			})
		}
		result.Total = len(result.Paces)
		return nil
	})
	if err != nil {
		return PaceListResult{}, err
	}
	return result, nil
}
