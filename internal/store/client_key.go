// The client-key rows and their writes (#672): the `client_key` table of migration 45 holds the
// SHA-256 hash of each key the owner issues — never the key itself — and its role (#795, migration 60).
// Creation refuses a label an active key already carries (a revoked label may be reused), revocation closes the
// key without deleting anything, and every write journals an audit line, never the key nor its hash. Each write runs in its own BEGIN IMMEDIATE transaction.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ErrClientKeyDuplicateLabel refuses a new key whose label names an active one.
var ErrClientKeyDuplicateLabel = errors.New("an active client key already carries this label")

// ClientKeyRecord is one client key as the CLI reads it: the hash never leaves the store.
type ClientKeyRecord struct {
	ID        int64
	Label     string
	Prefix    string
	Role      string // one of core.ClientRoles; anything else is refused everything
	CreatedAt string // stored UTC ISO
	RevokedAt *string
	Caps      core.AutoSendCaps // its own automatic-send caps, 0 for none (#797)
	Suspended bool              // its automatic sends are suspended (#797)
	Shared    *CheckpointReturn // on a revocation, the shared checkpoint moved back (visum#912)
	Returned  int64             // on a revocation, the open wake-ups given back to the main path (#931)
}

// clientKeyColumns is what a read of a key takes, never its hash.
const clientKeyColumns = "id, label, prefix, role, created_at, revoked_at, auto_cap_hourly, auto_cap_daily, auto_suspended"

// clientKeyFromRow reads one row of the client_key table (never the hash column).
func clientKeyFromRow(row map[string]any) ClientKeyRecord {
	return ClientKeyRecord{
		ID:        mustInt(row, "id"),
		Label:     rowString(row, "label"),
		Prefix:    rowString(row, "prefix"),
		Role:      rowString(row, "role"),
		CreatedAt: rowString(row, "created_at"),
		RevokedAt: textPtr(row, "revoked_at"),
		Caps:      clientKeyCaps(row),
		Suspended: mustInt(row, "auto_suspended") != 0,
	}
}

// CreateClientKeyWithReach inserts one client key with its hash, its owner-chosen label, its role (#795) and, in the
// same transaction, its reach (#721): the spaces and accounts it may read, none leaving it unrestricted. A label an
// active key already carries is refused (`ErrClientKeyDuplicateLabel`, case-insensitive on the trimmed label);
// reusing the label of a revoked key is allowed. The journal line names the id, the label, the prefix and the role —
// never the key or its hash.
func (d *DB) CreateClientKeyWithReach(ctx context.Context, label, keyHash, prefix, role, actor, createdAtUTC string,
	spaceIDs, accountIDs []int64) (ClientKeyRecord, error) {
	if err := core.CheckRoleReach(role, len(spaceIDs)+len(accountIDs) > 0); err != nil {
		return ClientKeyRecord{}, err
	}
	var out ClientKeyRecord
	err := d.tx(ctx, func(c *sql.Conn) error {
		taken, err := oneRow(ctx, c,
			"SELECT id FROM client_key WHERE revoked_at IS NULL AND LOWER(TRIM(label)) = LOWER(?)", label)
		if err != nil {
			return err
		}
		if taken != nil {
			return ErrClientKeyDuplicateLabel
		}
		id, err := d.insertTracedOnConn(ctx, c, "client_key", actor, 0, false,
			Field{Name: "label", Value: label},
			Field{Name: "key_hash", Value: keyHash},
			Field{Name: "prefix", Value: prefix},
			Field{Name: "role", Value: role},
			Field{Name: "created_at", Value: createdAtUTC},
		)
		if err != nil {
			return err
		}
		if err := d.historizeOnConn(ctx, c, "client_key", id, "creation", nil,
			fmt.Sprintf("label=%q prefix=%s role=%s", label, prefix, role), actor, 0); err != nil {
			return err
		}
		out = ClientKeyRecord{ID: id, Label: label, Prefix: prefix, Role: role, CreatedAt: createdAtUTC}
		if len(spaceIDs) == 0 && len(accountIDs) == 0 {
			return nil
		}
		return replaceClientKeyReachOnConn(ctx, c, d, id, out, spaceIDs, accountIDs, actor)
	})
	if err != nil {
		return ClientKeyRecord{}, err
	}
	return out, nil
}

// ListClientKeys answers every client key, revoked ones included, oldest first.
func (d *DB) ListClientKeys(ctx context.Context) ([]ClientKeyRecord, error) {
	var out []ClientKeyRecord
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT "+clientKeyColumns+" FROM client_key ORDER BY id ASC")
		if err != nil {
			return fmt.Errorf("read the client keys: %w", err)
		}
		for _, row := range rows {
			out = append(out, clientKeyFromRow(row))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RevokeClientKey closes one client key by its id: sql.ErrNoRows when the id matches no key. An
// active key takes the revocation instant and journals it (naming the id, label and prefix only);
// an already-revoked key keeps its original instant and writes nothing. changed says which. served says the call came
// through the socket, where the last `admin` key is not revoked (`core.ErrLastAdminKey`). The wake-up subscriptions of
// the key end with it, and its open wake-ups go back to the main path (visum#433).
func (d *DB) RevokeClientKey(ctx context.Context, id int64, served bool, actor,
	revokedAtUTC string) (ClientKeyRecord, bool, error) {
	var out ClientKeyRecord
	var changed bool
	err := d.tx(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT "+clientKeyColumns+" FROM client_key WHERE id=?", id)
		if err != nil {
			return err
		}
		if row == nil {
			return sql.ErrNoRows
		}
		out = clientKeyFromRow(row)
		if out.RevokedAt != nil {
			return nil
		}
		if err := checkLastAdminOnConn(ctx, c, out, served, ""); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "UPDATE client_key SET revoked_at=? WHERE id=?", revokedAtUTC, id); err != nil {
			return fmt.Errorf("revoke the client key #%d: %w", id, err)
		}
		if err := d.historizeOnConn(ctx, c, "client_key", id, "revocation", nil,
			fmt.Sprintf("label=%q prefix=%s", out.Label, out.Prefix), actor, 0); err != nil {
			return err
		}
		if out.Shared, err = d.dropWakeSubscriptionsOnConn(ctx, c, &out, actor); err != nil {
			return err
		}
		out.RevokedAt = &revokedAtUTC
		changed = true
		return nil
	})
	if err != nil {
		return ClientKeyRecord{}, false, err
	}
	return out, changed, nil
}

// checkLastAdminOnConn applies core.CheckLastAdmin to one active key, inside the transaction that changes it.
func checkLastAdminOnConn(ctx context.Context, c *sql.Conn, key ClientKeyRecord, served bool, next string) error {
	var others int
	if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM client_key WHERE revoked_at IS NULL AND role=? AND id<>?",
		core.RoleAdmin, key.ID).Scan(&others); err != nil {
		return fmt.Errorf("count the other admin keys: %w", err)
	}
	return core.CheckLastAdmin(served, key.Role, next, others)
}

// SetClientKeyRole changes the role of one active key (#795): sql.ErrNoRows when the id matches no key,
// ErrClientKeyRevoked for a revoked one, core.ErrAdminKeyReach for `admin` on a key with a reach, core.ErrLastAdminKey
// when the call is served and would demote the last `admin` key. The journal line carries the caller. changed says
// whether the role moved.
func (d *DB) SetClientKeyRole(ctx context.Context, id int64, role string, served bool,
	actor string) (ClientKeyRecord, bool, error) {
	var out ClientKeyRecord
	var changed bool
	err := d.tx(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT "+clientKeyColumns+" FROM client_key WHERE id=?", id)
		if err != nil {
			return err
		}
		if row == nil {
			return sql.ErrNoRows
		}
		out = clientKeyFromRow(row)
		if out.RevokedAt != nil {
			return ErrClientKeyRevoked
		}
		if out.Role == role {
			return nil
		}
		reach, err := oneRow(ctx, c, "SELECT id FROM client_key_reach WHERE client_key_id=? LIMIT 1", id)
		if err != nil {
			return err
		}
		if err := core.CheckRoleReach(role, reach != nil); err != nil {
			return err
		}
		if err := checkLastAdminOnConn(ctx, c, out, served, role); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "UPDATE client_key SET role=? WHERE id=?", role, id); err != nil {
			return fmt.Errorf("change the role of the client key #%d: %w", id, err)
		}
		if err := d.historizeOnConn(ctx, c, "client_key", id, "role", out.Role, role, actor, 0); err != nil {
			return err
		}
		out.Role = role
		changed = true
		return nil
	})
	if err != nil {
		return ClientKeyRecord{}, false, err
	}
	return out, changed, nil
}

// CountActiveClientKeys answers how many client keys are still active (revocation pending on none).
func (d *DB) CountActiveClientKeys(ctx context.Context) (int, error) {
	var count int
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM client_key WHERE revoked_at IS NULL").Scan(&count)
	})
	if err != nil {
		return 0, fmt.Errorf("count the active client keys: %w", err)
	}
	return count, nil
}

// LookupClientKeyByHash answers the record of the key whose hash the caller computed from a
// presented key, with that stored hash so the verification can run in constant time. found is
// false when no row carries the hash; the record never holds the key itself.
func (d *DB) LookupClientKeyByHash(ctx context.Context, keyHash string) (ClientKeyRecord, string, bool, error) {
	var rec ClientKeyRecord
	var storedHash string
	var revokedAt sql.NullString
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx,
			"SELECT id, label, key_hash, prefix, role, created_at, revoked_at FROM client_key WHERE key_hash = ?",
			keyHash).Scan(&rec.ID, &rec.Label, &storedHash, &rec.Prefix, &rec.Role, &rec.CreatedAt, &revokedAt)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ClientKeyRecord{}, "", false, nil
	}
	if err != nil {
		return ClientKeyRecord{}, "", false, fmt.Errorf("read the client key by hash: %w", err)
	}
	if revokedAt.Valid {
		value := revokedAt.String
		rec.RevokedAt = &value
	}
	return rec, storedHash, true, nil
}
