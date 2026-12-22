// Migration 50 (#833): an approval unchanged is a right verdict. The verdicts stored as "wrong too cautious" are judged
// again, once, by the same rule as a new decision, and each change is recorded in historique. The CHECK constraint keeps
// the old value: a released table is not rebuilt.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

func init() { registerMigration(50, migrate50RejudgeVerdicts) }

// verdictTooCautiousRetired is the stored verdict no rule gives any more.
const verdictTooCautiousRetired = "a_tort_prudent"

// migrate50RejudgeVerdicts re-judges the retired verdicts. A second run finds none.
func migrate50RejudgeVerdicts(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	type answered struct {
		id               int64
		judgment, answer string
	}
	var rows []answered
	err := eachRow(ctx, c, "SELECT r.id, COALESCE(p.jugement_auto, ''), r.reponse FROM reponse_titulaire r "+
		"JOIN proposition p ON p.id=r.proposition_id WHERE r.verdict='"+verdictTooCautiousRetired+"' ORDER BY r.id",
		func(scan scanFunc) error {
			var a answered
			if err := scan(&a.id, &a.judgment, &a.answer); err != nil {
				return err
			}
			rows = append(rows, a)
			return nil
		})
	if err != nil {
		return err
	}
	for _, a := range rows {
		verdict := core.RegisterVerdict(a.judgment, a.answer)
		if _, err := c.ExecContext(ctx, "UPDATE reponse_titulaire SET verdict=? WHERE id=?", verdict, a.id); err != nil {
			return fmt.Errorf("judge owner answer %d again: %w", a.id, err)
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO historique (table_nom, ligne_id, champ, avant, apres, par, le) "+
			"VALUES ('reponse_titulaire', ?, 'verdict', ?, ?, 'code', ?)",
			a.id, verdictTooCautiousRetired, verdict, env.now); err != nil {
			return fmt.Errorf("record the new verdict of owner answer %d: %w", a.id, err)
		}
	}
	return nil
}
