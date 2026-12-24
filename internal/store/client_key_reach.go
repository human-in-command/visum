// The reach of a client key (#721): its rows in `client_key_reach` (migration 57), their replacement by the owner,
// the rows the pure resolution reads, and the cut itself. When a key with a reach passes the gate, SetReach installs
// TEMP views on the depot's connection, one per table that carries a conversation, each named like the table it
// shadows: SQLite resolves an unqualified name to the `temp` schema before `main`, so every read of the call sees
// only what the reach holds, and a write to a shadowed table fails instead of reaching past it. Which conversation or
// event is in reach is decided by the pure core (core.ResolveReach); the store only writes the resolved ids into TEMP
// tables. Without a reach nothing is installed and every statement reads `main` as before.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// ClientKeyReachRow is one row of a key's reach as `client-key list` shows it: a space or an account, by id and slug.
type ClientKeyReachRow struct {
	SpaceID     *int64
	SpaceSlug   string
	AccountID   *int64
	AccountSlug string
}

// clientKeyReachEntriesOnConn answers the raw reach rows of one key, for the resolution: none means unrestricted.
func clientKeyReachEntriesOnConn(ctx context.Context, c *sql.Conn, keyID int64) ([]core.ReachEntry, error) {
	rows, err := rowMap(ctx, c, "SELECT espace_id, compte_id FROM main.client_key_reach "+
		"WHERE client_key_id=? ORDER BY id", keyID)
	if err != nil {
		return nil, fmt.Errorf("read the reach of the client key #%d: %w", keyID, err)
	}
	var out []core.ReachEntry
	for _, row := range rows {
		var e core.ReachEntry
		if v := intPtr(row, "espace_id"); v != nil {
			e.SpaceID = *v
		}
		if v := intPtr(row, "compte_id"); v != nil {
			e.AccountID = *v
		}
		out = append(out, e)
	}
	return out, nil
}

// ClientKeyReaches answers the reach of every key, keyed by key id, with the slugs the listing shows.
func (d *DB) ClientKeyReaches(ctx context.Context) (map[int64][]ClientKeyReachRow, error) {
	out := map[int64][]ClientKeyReachRow{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT r.client_key_id, r.espace_id, e.slug AS espace_slug, r.compte_id, "+
			"a.slug AS compte_slug FROM main.client_key_reach r LEFT JOIN main.espace e ON e.id=r.espace_id "+
			"LEFT JOIN main.compte a ON a.id=r.compte_id ORDER BY r.client_key_id, r.id")
		if err != nil {
			return err
		}
		for _, row := range rows {
			key := mustInt(row, "client_key_id")
			out[key] = append(out[key], ClientKeyReachRow{
				SpaceID: intPtr(row, "espace_id"), SpaceSlug: rowString(row, "espace_slug"),
				AccountID: intPtr(row, "compte_id"), AccountSlug: rowString(row, "compte_slug"),
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the reach of the client keys: %w", err)
	}
	return out, nil
}

// ReachAccounts answers every account with its space, slug and identifier: what a reach names, and what the
// resolution reads.
func (d *DB) ReachAccounts(ctx context.Context) ([]core.ReachAccount, error) {
	var out []core.ReachAccount
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return reachAccountsOnConn(ctx, c, &out)
	})
	if err != nil {
		return nil, fmt.Errorf("read the accounts: %w", err)
	}
	return out, nil
}

func reachAccountsOnConn(ctx context.Context, c *sql.Conn, out *[]core.ReachAccount) error {
	return eachRow(ctx, c, "SELECT id, espace_id, slug, COALESCE(identifiant, '') FROM main.compte ORDER BY id",
		func(scan scanFunc) error {
			var a core.ReachAccount
			if err := scan(&a.ID, &a.SpaceID, &a.Slug, &a.Identifier); err != nil {
				return err
			}
			*out = append(*out, a)
			return nil
		})
}

// ErrClientKeyRevoked refuses a change of reach on a revoked key.
var ErrClientKeyRevoked = errors.New("the client key is revoked")

// SetClientKeyReach replaces the whole reach of one key by the given spaces and accounts (none: unrestricted), in
// one transaction, and journals the new reach by ids. sql.ErrNoRows when the key does not exist,
// core.ErrAdminKeyReach for a reach on an `admin` key (#795).
func (d *DB) SetClientKeyReach(ctx context.Context, keyID int64, spaceIDs, accountIDs []int64, actor string) (ClientKeyRecord, error) {
	var out ClientKeyRecord
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		if out, err = activeClientKeyOnConn(ctx, c, keyID); err != nil {
			return err
		}
		if err := core.CheckRoleReach(out.Role, len(spaceIDs)+len(accountIDs) > 0); err != nil {
			return err
		}
		return replaceClientKeyReachOnConn(ctx, c, d, keyID, out, spaceIDs, accountIDs, actor)
	})
	if err != nil {
		return ClientKeyRecord{}, err
	}
	return out, nil
}

// replaceClientKeyReachOnConn writes the reach rows of a key on the transaction connection, then journals them.
func replaceClientKeyReachOnConn(ctx context.Context, c *sql.Conn, d *DB, keyID int64, rec ClientKeyRecord,
	spaceIDs, accountIDs []int64, actor string) error {
	if _, err := c.ExecContext(ctx, "DELETE FROM main.client_key_reach WHERE client_key_id=?", keyID); err != nil {
		return fmt.Errorf("clear the reach of the client key #%d: %w", keyID, err)
	}
	for _, id := range spaceIDs {
		if _, err := c.ExecContext(ctx,
			"INSERT INTO main.client_key_reach (client_key_id, espace_id) VALUES (?, ?)", keyID, id); err != nil {
			return fmt.Errorf("record a space in the reach of the client key #%d: %w", keyID, err)
		}
	}
	for _, id := range accountIDs {
		if _, err := c.ExecContext(ctx,
			"INSERT INTO main.client_key_reach (client_key_id, compte_id) VALUES (?, ?)", keyID, id); err != nil {
			return fmt.Errorf("record an account in the reach of the client key #%d: %w", keyID, err)
		}
	}
	// its wake-ups without a message were counted over the reach it had: they go back to the main path
	if _, err := c.ExecContext(ctx, "UPDATE main.reveil SET client_key_id=NULL WHERE client_key_id=? AND motif=? "+
		"AND NOT EXISTS (SELECT 1 FROM main.reveil_message rm WHERE rm.reveil_id=reveil.id)",
		keyID, core.WakeupCheckpoint); err != nil {
		return fmt.Errorf("return the checkpoint wake-ups of the client key #%d: %w", keyID, err)
	}
	return d.historizeOnConn(ctx, c, "client_key", keyID, "reach", nil,
		fmt.Sprintf("label=%q prefix=%s spaces=%s accounts=%s", rec.Label, rec.Prefix,
			idList(spaceIDs), idList(accountIDs)), actor, 0)
}

// idList is ids as `[1,2]`: a line of the journal, or the JSON list a statement takes.
func idList(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprint(id)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// ResolveClientKeyReach reads a key's reach and resolves it against the accounts, conversations and events of the
// database: nil when the key has no reach row, which is no restriction.
func (d *DB) ResolveClientKeyReach(ctx context.Context, keyID int64) (*core.Reach, error) {
	var out *core.Reach
	err := d.readConn(ctx, func(c *sql.Conn) (err error) {
		out, err = resolveClientKeyReachOnConn(ctx, c, keyID, true)
		return err
	})
	return out, err
}

// resolveClientKeyReachOnConn is ResolveClientKeyReach on a connection already taken. The events are read only when
// withEvents asks for them: the wake-ups go by conversation.
func resolveClientKeyReachOnConn(ctx context.Context, c *sql.Conn, keyID int64, withEvents bool) (*core.Reach, error) {
	entries, err := clientKeyReachEntriesOnConn(ctx, c, keyID)
	if err != nil || len(entries) == 0 {
		return nil, err
	}
	var accounts []core.ReachAccount
	var channels []core.ReachChannel
	var events []core.ReachEvent
	err = reachAccountsOnConn(ctx, c, &accounts)
	if err == nil {
		err = eachRow(ctx, c, "SELECT id, compte_id, espace_id FROM main.canal", func(scan scanFunc) error {
			var ch core.ReachChannel
			var account, space sql.NullInt64
			if err := scan(&ch.ID, &account, &space); err != nil {
				return err
			}
			ch.AccountID, ch.SpaceID = nullableID(account), nullableID(space)
			channels = append(channels, ch)
			return nil
		})
	}
	if err == nil && withEvents {
		err = eachRow(ctx, c, "SELECT id, canal_id, compte_id, espace_id FROM main.evenement", func(scan scanFunc) error {
			var ev core.ReachEvent
			var channel, account, space sql.NullInt64
			if err := scan(&ev.ID, &channel, &account, &space); err != nil {
				return err
			}
			ev.ChannelID, ev.AccountID, ev.SpaceID = nullableID(channel), nullableID(account), nullableID(space)
			events = append(events, ev)
			return nil
		})
	}
	if err != nil {
		return nil, fmt.Errorf("resolve the reach of the client key #%d: %w", keyID, err)
	}
	reach := core.ResolveReach(entries, accounts, channels, events)
	reach.KeyID = keyID
	return reach, nil
}

// nullableID is the value of a nullable integer, nil when NULL.
func nullableID(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}
