// The idempotent upsert of the configured spaces and accounts into the database (ported from
// `synchroniser_base` in `assistant/connecteurs/__init__.py`). A collection pass names its account and space by
// row id, so the rows must exist before it runs. The upsert is silent, as in Python: no history line.

package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// SyncedAccount is the row ids of one configured account after the upsert.
type SyncedAccount struct {
	AccountID int64
	SpaceID   int64
}

// SpaceSyncResult maps each configured slug to its row id: spaces by space slug, accounts by account slug.
type SpaceSyncResult struct {
	Spaces   map[string]int64
	Accounts map[string]SyncedAccount
}

// SyncSpaceAccounts writes the spaces and accounts of the configuration in one transaction: a missing row is
// inserted, a known one takes the configured name, category, provider, send mode and activity (an unset identity
// keeps the stored one).
func (d *DB) SyncSpaceAccounts(ctx context.Context, sa core.SpaceAccounts) (SpaceSyncResult, error) {
	res := SpaceSyncResult{Spaces: map[string]int64{}, Accounts: map[string]SyncedAccount{}}
	err := d.outsideCut(ctx, func() error {
		return d.tx(ctx, func(c *sql.Conn) error {
			for _, space := range sa.Spaces {
				id, err := d.upsertSpaceOnConn(ctx, c, space)
				if err != nil {
					return err
				}
				res.Spaces[space.Slug] = id
			}
			for _, account := range sa.Accounts {
				spaceID, known := res.Spaces[account.Space]
				if !known {
					return fmt.Errorf("account %s names the unknown space %s", account.Slug, account.Space)
				}
				id, err := d.upsertAccountOnConn(ctx, c, account, spaceID)
				if err != nil {
					return err
				}
				res.Accounts[account.Slug] = SyncedAccount{AccountID: id, SpaceID: spaceID}
			}
			return nil
		})
	})
	if err != nil {
		return SpaceSyncResult{}, err
	}
	return res, nil
}

func (d *DB) upsertSpaceOnConn(ctx context.Context, c *sql.Conn, space core.Espace) (int64, error) {
	existing, err := oneRow(ctx, c, "SELECT id FROM espace WHERE slug=?", space.Slug)
	if err != nil {
		return 0, err
	}
	if existing == nil {
		return d.insertOnConn(ctx, c, "espace", "code", 0, false,
			Field{Name: "slug", Value: space.Slug}, Field{Name: "nom", Value: space.Name},
			Field{Name: "categorie", Value: space.Category}, Field{Name: "actif", Value: boolInt(space.Active)})
	}
	id := mustInt(existing, "id")
	if _, err := c.ExecContext(ctx, "UPDATE espace SET nom=?, categorie=?, actif=? WHERE id=?",
		space.Name, space.Category, boolInt(space.Active), id); err != nil {
		return 0, fmt.Errorf("update space %s: %w", space.Slug, err)
	}
	return id, nil
}

func (d *DB) upsertAccountOnConn(ctx context.Context, c *sql.Conn, account core.Compte, spaceID int64) (int64, error) {
	var identity any
	if account.Identity != "" {
		identity = account.Identity
	}
	existing, err := oneRow(ctx, c, "SELECT id FROM compte WHERE slug=?", account.Slug)
	if err != nil {
		return 0, err
	}
	if existing == nil {
		return d.insertOnConn(ctx, c, "compte", "code", 0, false,
			Field{Name: "slug", Value: account.Slug}, Field{Name: "espace_id", Value: spaceID},
			Field{Name: "provider", Value: account.Provider}, Field{Name: "identifiant", Value: identity},
			Field{Name: "envoi_mode", Value: account.SendMode}, Field{Name: "actif", Value: boolInt(account.Active)})
	}
	id := mustInt(existing, "id")
	if _, err := c.ExecContext(ctx, "UPDATE compte SET espace_id=?, provider=?, identifiant=COALESCE(?, identifiant), "+
		"envoi_mode=?, actif=? WHERE id=?", spaceID, account.Provider, identity, account.SendMode,
		boolInt(account.Active), id); err != nil {
		return 0, fmt.Errorf("update account %s: %w", account.Slug, err)
	}
	return id, nil
}
