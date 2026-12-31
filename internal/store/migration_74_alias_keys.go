//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

func init() { registerMigration(74, migrate74AliasKeys) }

func migrate74AliasKeys(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	rows, err := rowMap(ctx, c, "SELECT id, personne_id, alias, alias_normalise FROM personne_alias ORDER BY id")
	if err != nil {
		return err
	}
	for _, row := range rows {
		key := core.NormalizeName(rowString(row, "alias"))
		if key == rowString(row, "alias_normalise") {
			continue
		}
		if _, err := c.ExecContext(ctx, "UPDATE OR IGNORE personne_alias SET alias_normalise=? WHERE id=?",
			key, mustInt(row, "id")); err != nil {
			return err
		}
	}
	return nil
}
