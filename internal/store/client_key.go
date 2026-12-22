// The client-key rows and their writes (#672): the `client_key` table of migration 45 holds the
// SHA-256 hash of each key the owner issues — never the key itself. Creation refuses a label an
// active key already carries (a revoked label may be reused), revocation closes the key without
// deleting anything, and every write journals an audit line that names the id, the label and the
// prefix only. Each write runs in its own BEGIN IMMEDIATE transaction.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrClientKeyDuplicateLabel refuses a new key whose label names an active one.
var ErrClientKeyDuplicateLabel = errors.New("an active client key already carries this label")

// ClientKeyRecord is one client key as the CLI reads it: the hash never leaves the store.
type ClientKeyRecord struct {
	ID        int64
	Label     string
	Prefix    string
	CreatedAt string // stored UTC ISO
	RevokedAt *string
}

// clientKeyFromRow reads one row of the client_key table (never the hash column).
func clientKeyFromRow(row map[string]any) ClientKeyRecord {
	return ClientKeyRecord{
		ID:        mustInt(row, "id"),
		Label:     rowString(row, "label"),
		Prefix:    rowString(row, "prefix"),
		CreatedAt: rowString(row, "created_at"),
		RevokedAt: textPtr(row, "revoked_at"),
	}
}

// CreateClientKey inserts one client key with its hash and its owner-chosen label. A label an
// active key already carries is refused (`ErrClientKeyDuplicateLabel`, case-insensitive on the
// trimmed label); reusing the label of a revoked key is allowed. The journal line names the id,
// the label and the prefix — never the key or its hash.
func (d *DB) CreateClientKey(ctx context.Context, label, keyHash, prefix, actor, createdAtUTC string) (ClientKeyRecord, error) {
	return d.CreateClientKeyWithReach(ctx, label, keyHash, prefix, actor, createdAtUTC, nil, nil)
}

// CreateClientKeyWithReach is CreateClientKey with the key's reach (#721) written in the same transaction: the spaces
// and accounts it may read. No space and no account leave the key unrestricted, exactly as CreateClientKey.
func (d *DB) CreateClientKeyWithReach(ctx context.Context, label, keyHash, prefix, actor, createdAtUTC string,
	spaceIDs, accountIDs []int64) (ClientKeyRecord, error) {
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
			Field{Name: "created_at", Value: createdAtUTC},
		)
		if err != nil {
			return err
		}
		if err := d.historizeOnConn(ctx, c, "client_key", id, "creation", nil,
			fmt.Sprintf("label=%q prefix=%s", label, prefix), actor, 0); err != nil {
			return err
		}
		out = ClientKeyRecord{ID: id, Label: label, Prefix: prefix, CreatedAt: createdAtUTC}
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
		rows, err := c.QueryContext(ctx,
			"SELECT id, label, prefix, created_at, revoked_at FROM client_key ORDER BY id ASC")
		if err != nil {
			return fmt.Errorf("read the client keys: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var rec ClientKeyRecord
			if err := rows.Scan(&rec.ID, &rec.Label, &rec.Prefix, &rec.CreatedAt, &rec.RevokedAt); err != nil {
				return fmt.Errorf("read one client key: %w", err)
			}
			out = append(out, rec)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RevokeClientKey closes one client key by its id: sql.ErrNoRows when the id matches no key. An
// active key takes the revocation instant and journals it (naming the id, label and prefix only);
// an already-revoked key keeps its original instant and writes nothing. changed says which.
func (d *DB) RevokeClientKey(ctx context.Context, id int64, actor, revokedAtUTC string) (ClientKeyRecord, bool, error) {
	var out ClientKeyRecord
	var changed bool
	err := d.tx(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT id, label, prefix, created_at, revoked_at FROM client_key WHERE id=?", id)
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
		if _, err := c.ExecContext(ctx, "UPDATE client_key SET revoked_at=? WHERE id=?", revokedAtUTC, id); err != nil {
			return fmt.Errorf("revoke the client key #%d: %w", id, err)
		}
		if err := d.historizeOnConn(ctx, c, "client_key", id, "revocation", nil,
			fmt.Sprintf("label=%q prefix=%s", out.Label, out.Prefix), actor, 0); err != nil {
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
			"SELECT id, label, key_hash, prefix, created_at, revoked_at FROM client_key WHERE key_hash = ?",
			keyHash).Scan(&rec.ID, &rec.Label, &storedHash, &rec.Prefix, &rec.CreatedAt, &revokedAt)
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
