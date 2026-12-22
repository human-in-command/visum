// Migration 53 (#846; 50 and 51 are taken by #833 and #834): an active account row named after a chat pass
// ("m365:teams") is folded into the real account of its space and connector, then deactivated; the pairing is
// core.PassLabelAccountFolds. No row is deleted. What cannot move stays on the deactivated row: a channel or a cursor
// the real account already holds, the events of such a channel, and an automatic send rule, which moving would widen
// to every channel of the real account. The secrets, stored under the account slug, stay too.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

func init() { registerMigration(53, migrate53PassLabelAccounts) }

// accountMoves re-points every column naming an account row from the folded row (?2) to the real one (?1). The channels
// move first: the events follow those that moved.
var accountMoves = []string{
	"UPDATE OR IGNORE canal SET compte_id=?1 WHERE compte_id=?2",
	"UPDATE evenement SET compte_id=?1 WHERE compte_id=?2 AND " +
		"(canal_id IS NULL OR canal_id NOT IN (SELECT id FROM canal WHERE compte_id=?2))",
	"UPDATE OR IGNORE curseur SET compte_id=?1 WHERE compte_id=?2",
	"UPDATE passe SET compte_id=?1 WHERE compte_id=?2",
	"UPDATE identite SET compte_id=?1 WHERE compte_id=?2",
	"UPDATE preflight SET compte_id=?1 WHERE compte_id=?2",
	"UPDATE envoi SET compte_id=?1 WHERE compte_id=?2",
	"UPDATE regle_mode SET compte_id=?1 WHERE compte_id=?2 AND envoi<>'auto'",
	"UPDATE follow_rule SET compte_id=?1 WHERE compte_id=?2",
	"UPDATE wake_pace SET compte_id=?1 WHERE compte_id=?2",
	"UPDATE rule_target SET compte_id=?1 WHERE compte_id=?2",
	"UPDATE collection_gap SET account_id=?1 WHERE account_id=?2",
}

// migrate53PassLabelAccounts folds and deactivates the account rows named after a chat pass.
func migrate53PassLabelAccounts(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	var accounts []core.AccountRow
	if err := eachRow(ctx, c, "SELECT id, espace_id, provider, actif FROM compte ORDER BY id", func(scan scanFunc) error {
		var row core.AccountRow
		err := scan(&row.ID, &row.SpaceID, &row.Provider, &row.Active)
		accounts = append(accounts, row)
		return err
	}); err != nil {
		return err
	}
	for _, fold := range core.PassLabelAccountFolds(accounts) {
		if fold.Into != 0 {
			for _, move := range accountMoves {
				if _, err := c.ExecContext(ctx, move, fold.Into, fold.From); err != nil {
					return fmt.Errorf("fold account %d into %d: %w", fold.From, fold.Into, err)
				}
			}
		}
		if _, err := c.ExecContext(ctx, "UPDATE compte SET actif=0 WHERE id=?", fold.From); err != nil {
			return fmt.Errorf("deactivate account %d: %w", fold.From, err)
		}
	}
	return nil
}
